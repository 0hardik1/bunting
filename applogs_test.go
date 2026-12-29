package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func TestParseAppLine(t *testing.T) {
	for _, c := range []struct{ line, level, msg string }{
		{`{"level":"error","msg":"cannot save order","err":"dial tcp 10.0.0.1:5432: connect: connection refused"}`, "error", "cannot save order: dial tcp 10.0.0.1:5432: connect: connection refused"},
		{`{"level":50,"msg":"boom"}`, "error", "boom"},
		{`{"level":30,"msg":"all good"}`, "", "all good"},
		{`{"severity":"CRITICAL","message":"stop"}`, "fatal", "stop"},
		{`{"log":{"level":"error"},"message":"ecs"}`, "error", "ecs"},
		{`{"level":"error","error":{"message":"inner"}}`, "error", "inner"},
		{`E1223 10:00:00.123456       1 controller.go:12] sync failed`, "error", "sync failed"},
		{`I1223 10:00:00.123456       1 controller.go:12] error count is 0`, "", "error count is 0"},
		{`time="2026-12-23T10:00:00Z" level=error msg="no route" err="timed out"`, "error", "no route: timed out"},
		{`time="2026-12-23T10:00:00Z" level=info msg="error rate 0"`, "", "error rate 0"},
		{`2026-12-23 10:00:00,123 ERROR com.acme.Shop - no stock`, "error", "com.acme.Shop - no stock"},
		{`2026-12-23T10:00:00Z INFO started, error=none`, "", "started, error=none"},
		{"\x1b[31mERROR\x1b[0m red text", "error", "red text"},
		{`panic: runtime error: index out of range [5] with length 3`, "fatal", "panic: runtime error: index out of range [5] with length 3"},
		{`java.lang.IllegalStateException: closed`, "error", "java.lang.IllegalStateException: closed"},
		{`TypeError: Cannot read properties of undefined`, "error", "TypeError: Cannot read properties of undefined"},
		{`failed to open the file`, "error", "failed to open the file"},
		{`0 errors found`, "", "0 errors found"},
		{`listening on :8080`, "", "listening on :8080"},
	} {
		got := parseAppLine(c.line)
		if got.level != c.level || got.msg != c.msg {
			t.Errorf("%s\n got %q %q\nwant %q %q", c.line, got.level, got.msg, c.level, c.msg)
		}
	}
	for line, want := range map[string]appLine{
		`10.0.0.1 - - [23/Dec/2026:10:00:00 +0000] "GET /api/orders/123?token=abc HTTP/1.1" 502 12 "-"`: {status: 502, path: "GET /api/orders/#"},
		`{"level":"error","method":"POST","path":"/pay?card=1","status":500,"msg":"request"}`:           {status: 500, path: "POST /pay"},
		`{"httpRequest":{"requestMethod":"GET","requestUrl":"https://a.example/x/9","status":503}}`:     {status: 503, path: "GET /x/#"},
		`{"level":"info","status":"ok","path":"/x","msg":"no access log"}`:                              {msg: "no access log"},
	} {
		if got := parseAppLine(line); got != want {
			t.Errorf("%s: %+v, want %+v", line, got, want)
		}
	}
}

func TestLogPattern(t *testing.T) {
	same := [][2]string{
		{"order 123 failed after 4.5s", "order 98 failed after 12s"},
		{"dial tcp 10.0.0.1:5432: refused", "dial tcp 10.0.12.9:5432: refused"},
		{"user 0b7e1c9a-1111-4222-8333-444455556666 not found", "user a1b2c3d4-9999-4222-8333-444455556667 not found"},
		{"pod api-7f9c5d6b8-x2x9k is gone", "pod api-5d8f7c9b4-q8w7z is gone"},
		{"mail to a@example.com failed", "mail to bob.b@example.org failed"},
		{"at 2026-12-23T10:00:00Z  no answer", "at 2026-12-24T11:30:12.5Z no answer"},
	}
	for _, c := range same {
		if a, b := logPattern(c[0]), logPattern(c[1]); a != b {
			t.Errorf("%q and %q must be equal", a, b)
		}
	}
	if logPattern("cannot read orders") == logPattern("cannot read customers") {
		t.Error("different errors must stay different")
	}
}

func TestLinesOfTheKubeletAreIgnored(t *testing.T) {
	g := scanLines()
	sc := logScan{g: g, pod: "p"}
	sc.line("unable to retrieve container logs for containerd://b71715b4b28e")
	sc.line("failed to watch the file")
	if len(g.patterns) != 0 {
		t.Errorf("no app wrote these lines: %v", g.patterns)
	}
}

func scanLines(lines ...string) *logGroup {
	g := &logGroup{ref: ObjectRef{Key: "deployments.apps", Kind: "Deployment", Namespace: "shop", Name: "api"}, container: "api", only: true,
		pods: []*corev1.Pod{{}}, all: 1, patterns: map[string]*logErrors{}, paths: map[string]int{}}
	sc := logScan{g: g, pod: "p1"}
	for i, l := range lines {
		sc.line(fmt.Sprintf("2026-12-23T10:00:%02d.000000000Z %s", i%60, l))
	}
	return g
}

func TestStackTracesAreOneError(t *testing.T) {
	for name, lines := range map[string][]string{
		"go":     {"panic: boom", "", "goroutine 1 [running]:", "main.main()", "\t/app/main.go:10 +0x1", "exit status 2"},
		"python": {"Traceback (most recent call last):", `  File "/app/x.py", line 3, in <module>`, "    run()", "ValueError: bad input"},
		"java":   {"java.lang.IllegalStateException: closed", "\tat com.acme.Shop.run(Shop.java:10)", "Caused by: java.io.IOException: no", "\t... 12 more"},
		"node":   {"TypeError: x is not a function", "    at Object.<anonymous> (/app/a.js:1:1)", "    at node:internal/main:1:1"},
	} {
		g := scanLines(append(lines, lines...)...)
		if len(g.patterns) != 1 {
			t.Errorf("%s: %d errors, want 1: %v", name, len(g.patterns), g.patterns)
			continue
		}
		for _, p := range g.patterns {
			if p.count != 2 || len(p.stack) > 3 {
				t.Errorf("%s: count %d, stack %q", name, p.count, p.stack)
			}
		}
	}
}

func TestLogFindings(t *testing.T) {
	opts := checkOptions{Context: "dev", Now: time.Date(2026, 12, 23, 10, 5, 0, 0, time.UTC), LogWindow: 10 * time.Minute}
	var lines []string
	for i := range 12 {
		lines = append(lines, fmt.Sprintf(`level=error msg="cannot save order %d" err="dial tcp 10.0.0.%d:5432: connect: connection refused password=hunter2"`, i, i))
	}
	lines = append(lines, "ERROR something rare")
	fs := scanLines(lines...).findings(opts)
	if len(fs) != 2 {
		t.Fatalf("%d findings, want 2: %+v", len(fs), fs)
	}
	f := fs[0]
	if f.Severity != sevWarning || f.Title != "api logs an error: connection refused" || !strings.Contains(f.Detail, "12 times in the last 10 minutes") {
		t.Errorf("finding: %+v", f)
	}
	if b, _ := json.Marshal(fs); strings.Contains(string(b), "hunter2") {
		t.Errorf("a finding has a credential: %s", b)
	}
	if fs[1].Severity != sevInfo {
		t.Errorf("an error that came once is only a note: %+v", fs[1])
	}
	// The ID does not depend on the numbers in the text.
	again := scanLines(`level=error msg="cannot save order 777" err="dial tcp 10.9.9.9:5432: connect: connection refused password=x"`).findings(opts)
	if again[0].ID != f.ID {
		t.Error("the same error must have the same ID")
	}

	// A crash is critical only if the container really stopped.
	g := scanLines("panic: boom")
	if fs = g.findings(opts); fs[0].Severity != sevWarning || fs[0].Check != checkAppCrash {
		t.Errorf("a panic with no stop: %+v", fs[0])
	}
	g.pods[0].Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "api", RestartCount: 1,
		LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 2, FinishedAt: metav1.NewTime(opts.Now.Add(-time.Minute))}}}}
	if fs = g.findings(opts); fs[0].Severity != sevCritical || fs[0].Title != "api crashes: panic: boom" {
		t.Errorf("a panic with a stop: %+v", fs[0])
	}

	// Many different errors: the first ones and one note.
	lines = nil
	for i := range 20 {
		lines = append(lines, "ERROR kind "+strings.Repeat(string(rune('a'+i)), 4))
	}
	if fs = scanLines(lines...).findings(opts); len(fs) != logMaxPatterns+1 || !strings.Contains(fs[logMaxPatterns].Detail, "14 more types") {
		t.Errorf("many errors: %d findings, last %+v", len(fs), fs[len(fs)-1])
	}
}

func TestLogHTTPFinding(t *testing.T) {
	opts := checkOptions{Now: time.Now(), LogWindow: 10 * time.Minute}
	line := func(status int) string { return fmt.Sprintf(`1.2.3.4 "GET /a/%d HTTP/1.1" %d 5`, status, status) }
	var lines []string
	for range 96 {
		lines = append(lines, line(200))
	}
	for range 4 {
		lines = append(lines, line(500))
	}
	if fs := scanLines(lines...).findings(opts); len(fs) != 0 {
		t.Errorf("4 errors are not enough: %+v", fs)
	}
	lines = append(lines, line(503))
	fs := scanLines(lines...).findings(opts)
	if len(fs) != 1 || fs[0].Severity != sevWarning || fs[0].Check != checkAppHTTP {
		t.Fatalf("5 errors: %+v", fs)
	}
	for range 40 {
		lines = append(lines, line(502))
	}
	if fs = scanLines(lines...).findings(opts); fs[0].Severity != sevCritical || !strings.HasPrefix(fs[0].Evidence[0], "GET /a/#: 502, 40 times") {
		t.Errorf("many errors: %+v", fs[0])
	}
}

// appLogServer is an API server with pods and logs.
func appLogServer(t *testing.T, pods map[string][]corev1.Pod, log func(w http.ResponseWriter, r *http.Request)) (*Cluster, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var reads []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if parts[len(parts)-1] == "log" {
			mu.Lock()
			reads = append(reads, parts[3]+"/"+parts[5]+"?"+r.URL.RawQuery)
			mu.Unlock()
			log(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(corev1.PodList{TypeMeta: metav1.TypeMeta{Kind: "PodList", APIVersion: "v1"}, Items: pods[parts[3]]})
	}))
	t.Cleanup(srv.Close)
	cs, err := kubernetes.NewForConfig(&rest.Config{Host: srv.URL, QPS: 1000, Burst: 1000})
	if err != nil {
		t.Fatal(err)
	}
	return &Cluster{name: "dev", cs: cs}, func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(reads) }
}

func appPod(ns, app string, n int) corev1.Pod {
	yes := true
	return corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: fmt.Sprintf("%s-6b8f-%d", app, n), Labels: map[string]string{"pod-template-hash": "6b8f"},
			OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: app + "-6b8f", Controller: &yes}}},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}},
		Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Name: "app", Ready: true,
			State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}},
	}
}

func status(w http.ResponseWriter, code int, reason metav1.StatusReason) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(metav1.Status{TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}, Status: "Failure", Code: int32(code), Reason: reason, Message: "no"})
}

func TestCheckAppLogs(t *testing.T) {
	now := time.Now()
	pods := map[string][]corev1.Pod{}
	for i := range 5 {
		pods["shop"] = append(pods["shop"], appPod("shop", "api", i))
	}
	crashed := appPod("shop", "pay", 0)
	crashed.Status.ContainerStatuses[0].RestartCount = 3
	crashed.Status.ContainerStatuses[0].LastTerminationState.Terminated = &corev1.ContainerStateTerminated{ExitCode: 2, FinishedAt: metav1.NewTime(now.Add(-time.Minute))}
	waiting := appPod("shop", "new", 0)
	waiting.Status.ContainerStatuses[0].State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}}
	pods["shop"] = append(pods["shop"], crashed, waiting)
	pods["bank"] = []corev1.Pod{appPod("bank", "ledger", 0)}
	pods["other"] = []corev1.Pod{appPod("other", "x", 0)}

	cl, reads := appLogServer(t, pods, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/bank/"):
			status(w, 403, metav1.StatusReasonForbidden)
		case r.URL.Query().Get("previous") == "true":
			fmt.Fprintln(w, rfc3339(now)+" panic: boom")
		case strings.Contains(r.URL.Path, "/api-"):
			fmt.Fprintln(w, rfc3339(now)+" ERROR no such host")
		}
	})
	opts := checkOptions{Context: "dev", Now: now, Watch: []string{"shop", "bank"}, LogWindow: 10 * time.Minute}
	res, err := cl.checkAppLogs(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Findings) != 2 {
		t.Fatalf("findings: %+v", res.Findings)
	}
	api, pay := res.Findings[0], res.Findings[1]
	if api.Objects[0].Key != "deployments.apps" || api.Objects[0].Name != "api" || !strings.Contains(api.Detail, "3 times") {
		t.Errorf("api: %+v", api)
	}
	if pay.Severity != sevCritical || !strings.Contains(pay.Fixes[0].Text, "--previous") {
		t.Errorf("pay: %+v", pay)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Check != "app-logs/bank" || len(res.Done) != 3 {
		t.Errorf("skipped %+v, done %v", res.Skipped, res.Done)
	}
	if !res.Unknown(&Finding{Namespace: "bank"}) || res.Unknown(&Finding{Namespace: "shop"}) {
		t.Error("only the findings of bank are unknown")
	}
	got := reads()
	if len(got) != logPodsPerWorkload+2+1 {
		t.Errorf("%d reads: %v", len(got), got)
	}
	for _, r := range got {
		if strings.HasPrefix(r, "other/") || strings.Contains(r, "/new-") {
			t.Errorf("this log must not be read: %s", r)
		}
		if !strings.Contains(r, "sinceSeconds=600") || !strings.Contains(r, "limitBytes=") || !strings.Contains(r, "tailLines=") {
			t.Errorf("a read with no limit: %s", r)
		}
	}
}

func TestCheckAppLogsLimitsAndAuth(t *testing.T) {
	pods := map[string][]corev1.Pod{}
	for i := range logMaxReads + 20 {
		pods["big"] = append(pods["big"], appPod("big", fmt.Sprintf("app%c%c", 'a'+i/26, 'a'+i%26), 0))
	}
	cl, reads := appLogServer(t, pods, func(http.ResponseWriter, *http.Request) {})
	opts := checkOptions{Now: time.Now(), Watch: []string{"big"}, LogWindow: 10 * time.Minute}
	res, err := cl.checkAppLogs(context.Background(), opts)
	if err != nil || len(reads()) != logMaxReads || len(res.Skipped) != 1 {
		t.Errorf("limit: %d reads, %+v, %v", len(reads()), res.Skipped, err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status(w, 401, metav1.StatusReasonUnauthorized)
	}))
	defer srv.Close()
	if cl.cs, err = kubernetes.NewForConfig(&rest.Config{Host: srv.URL}); err != nil {
		t.Fatal(err)
	}
	_, err = cl.checkAppLogs(context.Background(), opts)
	if ce, ok := err.(*collectError); !ok || !ce.Auth {
		t.Errorf("rejected credentials: %v", err)
	}
}

// Set BUNTING_IT_WATCH to the namespaces, separated by commas.
func TestIntegrationAppLogs(t *testing.T) {
	a, name := itContext(t)
	if _, err := a.Connect(name, false); err != nil {
		t.Fatal(err)
	}
	cl, err := a.cluster(name)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	res, err := cl.checkAppLogs(context.Background(), checkOptions{Context: name, Now: time.Now(), LogWindow: logWindow(5), Watch: strings.Split(os.Getenv("BUNTING_IT_WATCH"), ",")})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d findings in %v, skipped %+v", len(res.Findings), time.Since(start), res.Skipped)
	for _, f := range res.Findings {
		t.Logf("[%s] %s\n  %s\n  %s\n  %s", f.Severity, f.Title, f.Detail, strings.Join(f.Evidence, "\n  "), f.Fixes[0].Text)
	}
}
