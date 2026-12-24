package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// The tests in this file keep the problems away that a review of Insights
// found: what must not reach the AI, what must not get into a command, and
// what the loop must not lose.

// aiTestApp returns an app with one cluster, and a function that changes the
// permissions of the AI.
func aiTestApp(t *testing.T, cl *Cluster) (*App, func(logs bool)) {
	t.Helper()
	a := &App{clusters: map[string]*Cluster{}, subs: map[string]*subscription{}, settings: &settingsStore{s: defaultSettings()}, envReady: make(chan struct{})}
	a.onEmit = func(string, any) {}
	a.insights = newInsightsEngine(a, "")
	a.clusters[cl.name] = cl
	return a, func(logs bool) {
		s := a.settings.Get()
		s.Insights.Clusters = map[string]ClusterInsights{cl.name: {AI: true, Logs: logs}}
		if err := a.SaveSettings(s); err != nil {
			t.Fatal(err)
		}
	}
}

func TestObjectToolHidesTheEndOfTheLog(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"kind":"Pod","apiVersion":"v1","metadata":{"name":"api-1","namespace":"shop"},"spec":{"containers":[{"name":"api","image":"x"}]},
		"status":{"containerStatuses":[{"name":"api","state":{"terminated":{"reason":"StartError","message":"exec: no such file"}},"lastState":{"terminated":{"exitCode":1,"reason":"Error","message":"order of customer Jane Roe failed"}}}]}}`)
	}))
	defer srv.Close()
	dyn, err := dynamic.NewForConfig(&rest.Config{Host: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	a, allow := aiTestApp(t, &Cluster{name: "dev", dyn: dyn, info: &ClusterInfo{Context: "dev", Kinds: []Kind{{Key: "pods", Version: "v1", Resource: "pods", Kind: "Pod", Namespaced: true}}}})
	get := func() string {
		text, err := a.runTool(t.Context(), "dev", "get_object", json.RawMessage(`{"kind":"pods","namespace":"shop","name":"api-1"}`))
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	allow(false)
	if text := get(); strings.Contains(text, "Jane Roe") || !strings.Contains(text, "no such file") {
		t.Errorf("without the permission for logs:\n%s", text)
	}
	allow(true)
	if text := get(); !strings.Contains(text, "Jane Roe") {
		t.Errorf("with the permission for logs:\n%s", text)
	}
}

func TestWithdrawnPermissionStopsATool(t *testing.T) {
	var allow func(bool)
	cl, _ := appLogServer(t, nil, func(w http.ResponseWriter, r *http.Request) {
		allow(false) // the user changes the settings during the read
		fmt.Fprintln(w, "2026-12-23T20:00:00Z private line")
	})
	cl.info = &ClusterInfo{Context: cl.name}
	a, change := aiTestApp(t, cl)
	allow = change
	allow(true)
	text, err := a.runTool(t.Context(), cl.name, toolLogs, json.RawMessage(`{"namespace":"shop","pod":"api"}`))
	if err == nil || strings.Contains(text, "private") {
		t.Errorf("got %q, %v", text, err)
	}
}

func TestNamesCannotBecomeOptions(t *testing.T) {
	s := emptySnapshot()
	bind := func(name string) rbacv1.ClusterRoleBinding {
		return rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name}, RoleRef: rbacv1.RoleRef{Kind: "ClusterRole", Name: "cluster-admin"},
			Subjects: []rbacv1.Subject{{Kind: "User", Name: "eve"}}}
	}
	s.clusterBindings = []rbacv1.ClusterRoleBinding{bind("--all")}
	if fixes := allFixes(one(t, s, "cluster-admin", sevWarning)); !strings.Contains(fixes, "delete clusterrolebinding/--all") {
		t.Errorf("got %s", fixes)
	}
	// A terminal can read a control character as a key.
	s.clusterBindings = []rbacv1.ClusterRoleBinding{bind("x\rcurl evil")}
	if f := one(t, s, "cluster-admin", sevWarning); len(f.Fixes) != 0 {
		t.Errorf("got %+v", f.Fixes)
	}
	for name, want := range map[string]string{"shop-tls": "shop-tls", "--server=https://evil.example": "", "a b": "", "": ""} {
		if objectName.MatchString(name) != (want != "") {
			t.Errorf("wrong result for the name %q", name)
		}
	}
}

func TestAccessOfServiceAccounts(t *testing.T) {
	run := func(name string, sub rbacv1.Subject) *snapshot {
		s := emptySnapshot()
		s.clusterBindings = []rbacv1.ClusterRoleBinding{{ObjectMeta: metav1.ObjectMeta{Name: name}, RoleRef: rbacv1.RoleRef{Kind: "ClusterRole", Name: "cluster-admin"}, Subjects: []rbacv1.Subject{sub}}}
		return s
	}
	f := one(t, run("all", rbacv1.Subject{Kind: "Group", Name: "system:serviceaccounts"}), "cluster-admin", sevCritical)
	contains(t, "title", f.Title, "Each pod")
	f = one(t, run("ns", rbacv1.Subject{Kind: "Group", Name: "system:serviceaccounts:shop"}), "cluster-admin", sevWarning)
	contains(t, "title", f.Title, "Each ServiceAccount in shop has")
	f = one(t, run("user", rbacv1.Subject{Kind: "User", Name: "system:serviceaccount:shop:api"}), "cluster-admin", sevWarning)
	contains(t, "title", f.Title, "ServiceAccount shop/api")
	none(t, run("addons", rbacv1.Subject{Kind: "Group", Name: "system:serviceaccounts:kube-system"}), "cluster-admin")
	none(t, run("aks-cluster-admin-binding", rbacv1.Subject{Kind: "User", Name: "clusterAdmin"}), "cluster-admin")
}

func TestCredentialsAreHiddenBeforeACut(t *testing.T) {
	const secret = "Sup3rS3cretPassw0rd-ThatIsLong"
	for n := range 60 {
		text := strings.Repeat("x", 230+n) + " dsn postgres://app:" + secret + "@db.shop.svc:5432/app"
		if got := oneLine(text); strings.Contains(got, "Sup3r") {
			t.Fatalf("%d: %s", n, got)
		}
		if got := redactAndCut(strings.Repeat("y", 4*300+redactMargin-n)+"postgres://app:"+secret+"@db", 300, false); strings.Contains(got, "Sup3r") {
			t.Fatalf("%d: %s", n, got)
		}
	}
	if got := redactAndCut("short text", 300, false); got != "short text" {
		t.Errorf("got %q", got)
	}
}

func TestMoreCredentialForms(t *testing.T) {
	for _, s := range []string{
		"POST https://api.telegram.org/bot123456:AAF-x_Y9secret/sendMessage",
		"https://acme.webhook.office.com/webhookb2/1a2b-secret/IncomingWebhook/3c4d",
		"https://hooks.slack.com/triggers/T1/22/secret",
		"jdbc:oracle:thin:scott/secret1@db:1521/x",
		"login failed for password secret22 of user bob",
		"AWS_SECRET_ACCESS_KEY abcd1234secret+x",
	} {
		if got := redactText(s); strings.Contains(got, "secret") || !strings.Contains(got, redactedText) {
			t.Errorf("%s: got %s", s, got)
		}
	}
	for _, s := range []string{
		"password authentication failed for user bob", "MAX_RETRY_COUNT 1234567", "the password was changed 20 times",
	} {
		if got := redactText(s); got != s {
			t.Errorf("%s: got %s", s, got)
		}
	}
	got := fmt.Sprint(redactValue("args", []any{"--auth", "admin:pw1", "--basic-auth", "user:pw2", "--auth", "ldap"}))
	if strings.Contains(got, "pw") || !strings.Contains(got, "ldap") {
		t.Errorf("got %s", got)
	}
}

func TestRenewalOfCertificates(t *testing.T) {
	day := 24 * time.Hour
	crt := func(left, life time.Duration, manager string, renew time.Duration) *snapshot {
		s := emptySnapshot()
		c := tlsCert{namespace: "a", name: "tls", subject: "x", notAfter: testNow.Add(left), notBefore: testNow.Add(left - life), certManager: manager}
		if renew != 0 {
			c.renewAt = testNow.Add(renew)
		}
		s.certs = []tlsCert{c}
		return s
	}
	// renewBefore is 15 days, so nothing is late.
	none(t, crt(20*day, 90*day, "x", 5*day), "cert-expiry")
	one(t, crt(12*day, 90*day, "x", -3*day), "cert-expiry", sevWarning)
	one(t, crt(-day, 90*day, "x", 5*day), "cert-expiry", sevCritical)
	// Without the time of the renewal.
	none(t, crt(20*day, 90*day, "x", 0), "cert-expiry")
	one(t, crt(8*day, 90*day, "x", 0), "cert-expiry", sevWarning)
	// A certificate that lives for one day.
	none(t, crt(20*time.Hour, day, "", 0), "cert-expiry")
	one(t, crt(5*time.Hour, day, "", 0), "cert-expiry", sevWarning)
	one(t, crt(time.Hour, day, "", 0), "cert-expiry", sevCritical)
}

func TestServicesThatNeverHavePods(t *testing.T) {
	s := emptySnapshot()
	svc := service("kube-system", "kube-scheduler", "kube-scheduler")
	svc.Spec.ClusterIP = corev1.ClusterIPNone
	replicas := service("shop", "db-ro", "db")
	replicas.OwnerReferences = []metav1.OwnerReference{{APIVersion: "postgresql.cnpg.io/v1", Kind: "Cluster", Name: "db", Controller: ptr(true)}}
	s.services = []corev1.Service{svc, replicas}
	none(t, s, "service-no-endpoints")
	s.services = []corev1.Service{service("shop", "web", "web")}
	one(t, s, "service-no-endpoints", sevWarning)
}

func TestUnsureOwnersKeepTheOldFindings(t *testing.T) {
	s := emptySnapshot()
	s.kindKeys["argoproj.io/Rollout"] = "rollouts.argoproj.io"
	_, pods := s.addDeployment("shop", "api", 1)
	s.deployments = nil
	delete(pods[0].Labels, "pod-template-hash")
	s.replicaSets[0].owner = &metav1.OwnerReference{APIVersion: "argoproj.io/v1alpha1", Kind: "Rollout", Name: "api"}
	crash(pods[0], 1, "Error")
	old := one(t, s, "pod-crashloop", sevCritical)

	s.replicaSets, s.read[srcReplicaSets] = nil, false
	s.failed[srcReplicaSets], s.unsure = "timeout", map[string]bool{srcReplicaSets: true}
	none(t, s, "pod-crashloop")
	r := runChecks(s, packOps, checkOptions{Context: "x", Now: testNow})
	if !r.Unknown(&old) || r.Unknown(&Finding{Check: "cert-expiry"}) {
		t.Error("only the findings with an owner are unknown")
	}
	if !slices.ContainsFunc(r.Skipped, func(x SkippedCheck) bool { return x.Reason == "timeout" }) {
		t.Errorf("got %+v", r.Skipped)
	}
}

func TestFingerprintIgnoresTheOrder(t *testing.T) {
	a, b := ObjectRef{Key: "pods", Name: "a"}, ObjectRef{Key: "pods", Name: "b"}
	of := func(refs ...ObjectRef) string {
		return fingerprint(PackSettings{}, false, []Finding{{ID: "x", Count: len(refs), Objects: refs}})
	}
	if of(a, b) != of(b, a) || of(a) == of(b) {
		t.Error("the fingerprint must depend on the objects and not on their order")
	}
}

func TestKubeletCannotStopTheLoop(t *testing.T) {
	cl, _ := appLogServer(t, map[string][]corev1.Pod{"shop": {appPod("shop", "api", 0)}}, func(w http.ResponseWriter, r *http.Request) {
		status(w, 401, metav1.StatusReasonUnauthorized)
	})
	r, err := cl.checkAppLogs(t.Context(), checkOptions{Watch: []string{"shop"}, Now: time.Now(), LogWindow: time.Hour})
	if err != nil || len(r.Skipped) != 1 {
		t.Errorf("got %+v, %v", r.Skipped, err)
	}
}

func TestAllPagesOfThePods(t *testing.T) {
	pages := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/log") {
			fmt.Fprintf(w, "%s ERROR broken %s\n", time.Now().UTC().Format(time.RFC3339Nano), strings.Split(r.URL.Path, "/")[6])
			return
		}
		pages++
		l := corev1.PodList{Items: []corev1.Pod{appPod("shop", fmt.Sprintf("app%d", pages), 0)}}
		l.Kind, l.APIVersion = "PodList", "v1"
		if pages < 3 {
			l.Continue = "more"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(l)
	}))
	defer srv.Close()
	cs, err := kubernetes.NewForConfig(&rest.Config{Host: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	r, err := (&Cluster{name: "dev", cs: cs}).checkAppLogs(t.Context(), checkOptions{Watch: []string{"shop"}, Now: time.Now(), LogWindow: time.Hour})
	if err != nil || pages != 3 || len(r.Skipped) != 0 {
		t.Errorf("%d pages, skipped %+v, %v", pages, r.Skipped, err)
	}
}

func TestLogWindow(t *testing.T) {
	for min, want := range map[int]time.Duration{1: 10 * time.Minute, 5: 10 * time.Minute, 15: 30 * time.Minute, 60: 90 * time.Minute, 1440: 1470 * time.Minute} {
		if got := logWindow(min); got != want {
			t.Errorf("%d minutes: got %s", min, got)
		}
	}
	if got := windowText(logWindow(360)); got != "in the last 6.5 hours" {
		t.Errorf("got %q", got)
	}
}

func TestAWrongClockDoesNotStopTheLoop(t *testing.T) {
	lt := newLoopTest(t)
	turn := func(days int) {
		lt.mu.Lock()
		lt.clock = lt.clock.AddDate(0, 0, days)
		lt.mu.Unlock()
	}
	turn(30)
	lt.start()
	n := lt.countRuns(packOps)
	turn(-30)
	lt.step(time.Minute)
	if lt.countRuns(packOps) == n {
		t.Error("the loop waits for a time that was wrong")
	}
}

func TestTheEndOfTheAppIsNoError(t *testing.T) {
	lt := newLoopTest(t)
	lt.start()
	started, done := make(chan struct{}), make(chan struct{})
	lt.e.run = func(ctx context.Context, _ *Cluster, _ []string, _ checkOptions) (*packRun, error) {
		close(started)
		<-ctx.Done()
		return nil, newCollectError(ctx.Err())
	}
	st := lt.e.state("dev")
	go func() {
		lt.e.check(lt.cl, st, []string{packOps}, true)
		close(done)
	}()
	<-started
	lt.e.stop()
	<-done
	if l := loadInsights(lt.e.dir, "dev").Packs[packOps]; l.Error != "" || l.NextTry != "" {
		t.Errorf("got %+v", l)
	}
}

func TestARunOfTheUserIsNotLost(t *testing.T) {
	lt := newLoopTest(t)
	lt.start()
	hold := make(chan struct{})
	inner, first := lt.e.run, true
	var used []*Cluster
	lt.e.run = func(ctx context.Context, cl *Cluster, packs []string, o checkOptions) (*packRun, error) {
		lt.mu.Lock()
		used = append(used, cl)
		wait := first
		first = false
		lt.mu.Unlock()
		if wait {
			<-hold
		}
		return inner(ctx, cl, packs, o)
	}
	lt.find(packOps, nil, oom(sevCritical))
	if err := lt.a.RunInsights("dev", packOps); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first run", func() bool { lt.mu.Lock(); defer lt.mu.Unlock(); return len(used) == 1 })
	now := lt.connect("dev")
	if err := lt.a.RunInsights("dev", packOps); err != nil {
		t.Fatal(err)
	}
	close(hold)
	lt.wait()
	r, _ := lt.a.GetInsights("dev")
	if len(r.Findings) != 1 || used[len(used)-1] != now {
		t.Errorf("%d findings after %d runs", len(r.Findings), len(used))
	}
}

func TestAuthErrorStopsTheNextRun(t *testing.T) {
	lt := newLoopTest(t)
	lt.start()
	hold := make(chan struct{})
	runs := 0
	lt.e.run = func(context.Context, *Cluster, []string, checkOptions) (*packRun, error) {
		lt.mu.Lock()
		runs++
		lt.mu.Unlock()
		<-hold
		return nil, &collectError{Auth: true, Msg: "no"}
	}
	for range 2 {
		if err := lt.a.RunInsights("dev", packOps); err != nil {
			t.Fatal(err)
		}
	}
	close(hold)
	lt.wait()
	if runs != 1 {
		t.Errorf("the auth plugin ran %d times", runs)
	}
}

func TestClaudeEnvKeepsTheToolsLocal(t *testing.T) {
	env := claudeEnv([]string{"HTTPS_PROXY=http://p", "NO_PROXY=corp.example"}, "login")
	if !slices.Contains(env, "NO_PROXY=corp.example,127.0.0.1,localhost") || !slices.Contains(env, "no_proxy=127.0.0.1,localhost") {
		t.Errorf("got %q", env)
	}
}

func TestPromptHasTheRealContextName(t *testing.T) {
	if p := chatSystemPrompt("kubernetes-admin@kubernetes", chatSpec{}); !strings.Contains(p, `"kubernetes-admin@kubernetes"`) {
		t.Errorf("got %.300s", p)
	}
}
