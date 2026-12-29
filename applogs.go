package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The checks of the Apps pack. They read the logs of the apps in the
// namespaces that the user selected, and find crashes in the code, errors
// that come again and again, and requests that fail. They are plain Go code:
// no AI. The samples of the log lines go into the findings, so credentials
// are hidden before that (see redactText).

// The limits of one run. A busy app can write much more than this.
const (
	logPodsPerWorkload = 3
	logMaxReads        = 100
	logReaders         = 6
	logTailLines       = 2000
	logPreviousLines   = 200
	logReadBytes       = 1 << 20
	logMaxLine         = 16 << 10
	logReadTimeout     = 20 * time.Second
	// One container gives at most this number of findings about errors.
	logMaxPatterns = 6
	// The limits of the window of time that one run reads.
	logMinWindow = 10 * time.Minute
	logMaxPods   = 5000 // of one namespace
)

const (
	checkAppCrash  = "app-crash"
	checkAppErrors = "app-errors"
	checkAppHTTP   = "app-http"
)

// logWindow gives the time that one run reads. It is longer than the
// interval, so that no line is lost between two runs.
func logWindow(intervalMin int) time.Duration {
	i := time.Duration(intervalMin) * time.Minute
	return max(min(2*i, i+30*time.Minute), logMinWindow)
}

// windowText writes the window for a sentence.
func windowText(d time.Duration) string {
	if d <= 90*time.Minute {
		return fmt.Sprintf("in the last %d minutes", int(d.Minutes()))
	}
	return "in the last " + shortNumber(d.Hours()) + " hours"
}

// ---- one line ----

type appLine struct {
	level string // "fatal", "error" or ""
	msg   string
	// For an access log line.
	status int
	path   string
}

var (
	reANSI       = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	reKlog       = regexp.MustCompile(`^([IWEF])\d{4} \d{2}:\d{2}:\d{2}\.\d+\s+\d+\s+[^\]\s]+\]\s?(.*)$`)
	reLineTime   = regexp.MustCompile(`^\[?(?:\d{4}[-/]\d\d[-/]\d\d[T ])?\d\d:\d\d:\d\d(?:[.,]\d+)?(?:Z|[+-]\d\d:?\d\d)?\]?\s+`)
	reLogfmtLvl  = regexp.MustCompile(`(?:^|\s)(?:level|lvl|severity)="?([A-Za-z]+)"?(?:\s|$)`)
	reLogfmtMsg  = regexp.MustCompile(`(?:^|\s)(?:msg|message)=("(?:[^"\\]|\\.)*"|\S+)`)
	reLogfmtErr  = regexp.MustCompile(`(?:^|\s)(?:error|err|exception)=("(?:[^"\\]|\\.)*"|\S+)`)
	reAccess     = regexp.MustCompile(`"(GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS) ([^\s"]+)[^"]*" (\d{3})(?:\s|$)`)
	reLevelWord  = regexp.MustCompile(`(?i)(?:^|[\s\[(|:])(FATAL|PANIC|CRITICAL|CRIT|ERROR|ERR|WARNING|WARN|INFO|NOTICE|DEBUG|TRACE)(?:$|[\s\]):|,])`)
	reErrorClass = regexp.MustCompile(`^(?:[A-Za-z_][\w$]*[.:])*[A-Z]\w*(?:Error|Exception)\b`)
	reFatalStart = regexp.MustCompile(`^(?:panic: |fatal error: |Exception in thread |Unhandled exception|Uncaught |uncaughtException|Segmentation fault|FATAL ERROR: )`)
	reErrorHint  = regexp.MustCompile(`(?i)\b(?:failed to|unable to|could not|unhandled promise rejection)\b`)
	// The lines of a stack trace belong to the error before them.
	reStackLine = regexp.MustCompile(`^(?:\s|goroutine \d+ \[|Caused by: |created by |\.{3} \d+ more|exit status \d+$|\[signal |[\w./*()\[\]{}-]+\.[\w.*()\[\]{}-]+\(.*\)$)`)
)

// logLevel gives "fatal", "error", "other" or "" (no level).
func logLevel(v any) string {
	switch x := v.(type) {
	case float64: // pino
		switch {
		case x >= 60:
			return "fatal"
		case x >= 50:
			return "error"
		}
		return "other"
	case string:
		s := strings.ToLower(x)
		switch {
		case s == "":
			return ""
		case s == "f" || s == "ftl" || s == "pnc" || s == "emerg" || s == "alert" || s == "dpanic" ||
			strings.HasPrefix(s, "fatal") || strings.HasPrefix(s, "panic") || strings.HasPrefix(s, "crit"):
			return "fatal"
		case s == "e" || strings.HasPrefix(s, "err"):
			return "error"
		}
		return "other"
	}
	return ""
}

func firstField(obj map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := obj[k]; ok && v != nil && v != "" {
			return v
		}
	}
	return nil
}

func fieldText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case map[string]any: // {"error": {"message": "..."}}
		if s, ok := firstField(x, "message", "msg", "error", "type").(string); ok {
			return s
		}
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// joinError adds the text of the error to the message, if it is not there.
func joinError(msg, err string) string {
	switch {
	case err == "" || strings.Contains(msg, err):
		return msg
	case msg == "":
		return err
	}
	return msg + ": " + err
}

// parseAppLine reads the level and the message of a line, without the
// timestamp of the kubelet.
func parseAppLine(s string) appLine {
	if strings.IndexByte(s, 0x1b) >= 0 {
		s = reANSI.ReplaceAllString(s, "")
	}
	t := strings.TrimSpace(s)
	if strings.HasPrefix(t, "{") && strings.HasSuffix(t, "}") {
		var obj map[string]any
		if json.Unmarshal([]byte(t), &obj) == nil {
			return parseJSONLine(obj)
		}
	}
	if m := reKlog.FindStringSubmatch(t); m != nil {
		return leveled(logLevel(m[1]), m[2])
	}
	if m := reAccess.FindStringSubmatch(t); m != nil {
		status := 0
		_, _ = fmt.Sscanf(m[3], "%d", &status)
		return appLine{status: status, path: m[1] + " " + cleanPath(m[2])}
	}
	if m := reLogfmtLvl.FindStringSubmatch(t); m != nil {
		msg, e := "", ""
		if x := reLogfmtMsg.FindStringSubmatch(t); x != nil {
			msg = unquoteLog(x[1])
		}
		if x := reLogfmtErr.FindStringSubmatch(t); x != nil {
			e = unquoteLog(x[1])
		}
		if msg = joinError(msg, e); msg == "" {
			msg = t
		}
		return leveled(logLevel(m[1]), msg)
	}
	t = reLineTime.ReplaceAllString(t, "")
	if reFatalStart.MatchString(t) {
		return appLine{level: "fatal", msg: t}
	}
	if m := reLevelWord.FindStringSubmatchIndex(t[:min(len(t), 64)]); m != nil {
		level := logLevel(t[m[2]:m[3]])
		// "ERROR: text" and "[main] ERROR text" have the level at the start.
		if rest := strings.TrimLeft(t[m[3]:], " \t]):|,-"); m[2] < 24 && rest != "" {
			t = rest
		}
		return leveled(level, t)
	}
	if reErrorClass.MatchString(t) || reErrorHint.MatchString(t[:min(len(t), 120)]) {
		return appLine{level: "error", msg: t}
	}
	return appLine{msg: t}
}

func leveled(level, msg string) appLine {
	if level == "other" {
		level = ""
	}
	return appLine{level: level, msg: strings.TrimSpace(msg)}
}

func parseJSONLine(obj map[string]any) appLine {
	level := logLevel(firstField(obj, "level", "lvl", "severity", "loglevel", "log.level", "levelname", "@l", "log_level", "Level"))
	if l, ok := obj["log"].(map[string]any); ok && level == "" {
		level = logLevel(l["level"])
	}
	// An access log line has the status and the path of the request.
	src := obj
	if r, ok := obj["httpRequest"].(map[string]any); ok {
		src = r
	}
	if n, ok := firstField(src, "status", "status_code", "statusCode", "response_code", "http_status").(float64); ok && n >= 100 && n < 600 {
		path, _ := firstField(src, "path", "uri", "url", "request_uri", "requestUrl", "requestPath").(string)
		if path != "" {
			method, _ := firstField(src, "method", "http_method", "requestMethod").(string)
			return appLine{status: int(n), path: strings.TrimSpace(method + " " + cleanPath(path))}
		}
	}
	msg := fieldText(firstField(obj, "msg", "message", "@m", "Message", "event", "text", "@mt"))
	if level == "fatal" || level == "error" {
		msg = joinError(msg, fieldText(firstField(obj, "error", "err", "exception", "exc_info")))
	}
	return leveled(level, msg)
}

func unquoteLog(s string) string {
	if len(s) >= 2 && s[0] == '"' {
		var out string
		if json.Unmarshal([]byte(s), &out) == nil {
			return out
		}
		return strings.Trim(s, `"`)
	}
	return s
}

// cleanPath removes the query, which can have personal data, and the IDs.
func cleanPath(p string) string {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	if i := strings.Index(p, "://"); i >= 0 {
		if j := strings.IndexByte(p[i+3:], '/'); j >= 0 {
			p = p[i+3+j:]
		}
	}
	return cutText(logPattern(p), 100)
}

func cutText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n])) + "…"
	}
	return s
}

// ---- patterns ----

var (
	reIsoTime = regexp.MustCompile(`\d{4}-\d\d-\d\d[T ]\d\d:\d\d:\d\d(?:[.,]\d+)?(?:Z|[+-]\d\d:?\d\d)?`)
	reEmail   = regexp.MustCompile(`[\w.+-]+@[\w-]+\.[\w.-]+`)
	reLogWord = regexp.MustCompile(`[A-Za-z0-9_-]{6,}`)
	reDigits  = regexp.MustCompile(`\d+(?:[.:]\d+)*`)
	reSpaces  = regexp.MustCompile(`\s+`)
)

// logPattern replaces the parts of a message that change (numbers, IDs,
// addresses), so that equal errors have equal texts.
func logPattern(s string) string {
	s = reIsoTime.ReplaceAllString(s, "#")
	s = reEmail.ReplaceAllString(s, "#")
	s = reLogWord.ReplaceAllStringFunc(s, func(w string) string {
		digits := 0
		for i := 0; i < len(w); i++ {
			if w[i] >= '0' && w[i] <= '9' {
				digits++
			}
		}
		// A part of a UUID, a hash, the name of a pod.
		if digits >= 2 {
			return "#"
		}
		return w
	})
	s = reDigits.ReplaceAllString(s, "#")
	return strings.TrimSpace(reSpaces.ReplaceAllString(s, " "))
}

// errorClass explains a frequent type of error.
type errorClass struct {
	words []string // lower case
	short string   // for the title
	about string
}

var errorClasses = []errorClass{
	{[]string{"connection refused", "econnrefused"}, "connection refused",
		"The app found the address, but no process accepts connections there. The service behind it is probably down, or the port is wrong."},
	{[]string{"no such host", "enotfound", "eai_again", "name or service not known", "could not resolve host", "temporary failure in name resolution", "unknownhostexception", "getaddrinfo"}, "host not found",
		"The DNS name does not exist, or the cluster DNS does not answer. Check the name and the namespace of the service."},
	{[]string{"x509:", "certificate has expired", "certificate verify failed", "self signed certificate", "self-signed certificate", "unable to verify the first certificate", "sslhandshakeexception"}, "certificate problem",
		"The app does not trust the certificate of the other side, or the certificate is not valid any more."},
	{[]string{"password authentication failed", "access denied for user", "authentication failed", "invalid credentials", "invalid api key", "401 unauthorized", "invalid_client", "expiredtoken"}, "sign-in refused",
		"The other side refused the credentials of the app. A password or a token was probably changed or is not valid any more."},
	{[]string{"is forbidden: user \"system:serviceaccount", "accessdenied", "is not authorized to perform", "permission denied", "403 forbidden"}, "access denied",
		"The app has no permission for this action. Check the rights of its service account or of its user."},
	{[]string{"no space left on device", "enospc", "disk quota exceeded"}, "disk full",
		"A volume or the disk of the node has no free space."},
	{[]string{"read-only file system", "erofs"}, "read-only file system",
		"The app writes to a file system that is read-only."},
	{[]string{"outofmemoryerror", "heap out of memory", "cannot allocate memory", "out of memory", "memoryerror"}, "out of memory",
		"The app has not enough memory. Compare its memory limit with the settings of its runtime, for example the heap size."},
	{[]string{"too many connections", "remaining connection slots", "connection pool", "too many open files", "emfile"}, "a limit is reached",
		"The app or its database has no free connections or files. Look for connections that the app does not close."},
	{[]string{"too many requests", "rate limit", "throttl", "429 "}, "too many requests",
		"Another service slows the app down, because the app sends too many requests."},
	{[]string{"i/o timeout", "context deadline exceeded", "etimedout", "timed out", "timeout exceeded", "timeoutexception", "read timeout", "connect timeout"}, "timeout",
		"Another service did not answer in time. It is slow, overloaded, or a network policy blocks the connection."},
	{[]string{"connection reset", "econnreset", "broken pipe", "unexpected eof", "socket hang up"}, "connection lost",
		"The other side closed the connection. This is usual for a short time when the other side restarts."},
	{[]string{"no such table", "unknown column", "undefined column", "relation \""}, "database schema",
		"The database does not have what the code needs. A migration probably did not run."},
	{[]string{"no such file or directory", "enoent", "missing required", "environment variable"}, "missing file or setting",
		"The app needs a file or a setting that is not there."},
}

func classifyError(msg string) *errorClass {
	l := strings.ToLower(msg)
	for i := range errorClasses {
		for _, w := range errorClasses[i].words {
			if strings.Contains(l, w) {
				return &errorClasses[i]
			}
		}
	}
	return nil
}

// ---- the logs of one container of a workload ----

// logGroup is one container of a workload, in some of its pods.
type logGroup struct {
	ref       ObjectRef
	container string
	// only: the pods have one container, so its name is no news.
	only bool
	pods []*corev1.Pod
	// all is the number of pods of the workload. pods can have fewer.
	all int

	mu       sync.Mutex
	patterns map[string]*logErrors
	// raw finds the entry of patterns for a text that still has its
	// credentials. Thus they are hidden once for each type of error, and
	// not for each line.
	raw      map[string]*logErrors
	requests int
	failed   int
	paths    map[string]int
	read     int // the number of logs that were read
	cut      bool
	lastErr  error
}

// logErrors is a set of equal errors.
type logErrors struct {
	fatal       bool
	sample      string
	stack       []string
	class       *errorClass
	count       int
	pods        map[string]bool
	first, last time.Time
}

// logScan reads the lines of one log in their order.
type logScan struct {
	g    *logGroup
	pod  string
	last *logErrors // the error that the next stack lines belong to
	// The header of a Python traceback was read. The message comes after it.
	traceback bool
}

func (sc *logScan) line(raw string) {
	ns, ok := logTime(raw)
	if !ok {
		// The kubelet writes its own problems into the answer, for example
		// "unable to retrieve container logs". They have no timestamp.
		return
	}
	at := time.Unix(0, ns)
	_, raw, _ = strings.Cut(raw, " ")
	if strings.TrimSpace(raw) == "" {
		return
	}
	if sc.traceback && reStackLine.MatchString(raw) {
		return
	}
	if sc.last != nil && reStackLine.MatchString(raw) {
		if len(sc.last.stack) < 3 {
			sc.last.stack = append(sc.last.stack, logSample(raw, 200))
		}
		return
	}
	l := parseAppLine(raw)
	if strings.HasPrefix(l.msg, "Traceback (most recent call last)") {
		sc.traceback, sc.last = true, nil
		return
	}
	if sc.traceback {
		// The message of a Python traceback.
		sc.traceback = false
		if l.level == "" {
			l.level = "error"
		}
	}
	sc.last = nil
	g := sc.g
	if l.status > 0 {
		g.requests++
		if l.status >= 500 {
			g.failed++
			if key := fmt.Sprintf("%s: %d", l.path, l.status); g.paths[key] > 0 || len(g.paths) < 200 {
				g.paths[key]++
			}
		}
		return
	}
	if l.level == "" || l.msg == "" {
		return
	}
	msg := cutText(l.msg, 600)
	key := cutText(logPattern(msg), 160)
	if l.level == "fatal" {
		key = "fatal " + key
	}
	p := g.raw[key]
	if p == nil {
		// An app that writes different texts all the time must not fill the
		// memory. The page shows only the first ones in any case.
		if len(g.raw) >= 500 {
			return
		}
		// The ID of the finding comes from this key. It must not change with
		// a credential, and nobody must be able to guess one from it.
		msg = redactAndCut(l.msg, 600, false)
		safe := cutText(logPattern(msg), 160)
		if l.level == "fatal" {
			safe = "fatal " + safe
		}
		if p = g.patterns[safe]; p == nil {
			p = &logErrors{fatal: l.level == "fatal", sample: logSample(msg, 300), class: classifyError(msg), pods: map[string]bool{}}
			g.patterns[safe] = p
			sc.last = p
		}
		if g.raw == nil {
			g.raw = map[string]*logErrors{}
		}
		g.raw[key] = p
	} else if len(p.stack) == 0 && p.count == 1 {
		sc.last = p
	}
	if sc.last == nil {
		// Drop the stack lines of an error that is known.
		sc.last = &logErrors{stack: make([]string, 3)}
	}
	p.count++
	p.pods[sc.pod] = true
	if p.first.IsZero() || at.Before(p.first) {
		p.first = at
	}
	if at.After(p.last) {
		p.last = at
	}
}

// logSample makes a part of a log line safe to keep: the history file and
// the exports have it.
func logSample(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, reANSI.ReplaceAllString(s, ""))
	return cutText(strings.TrimSpace(redactText(s)), n)
}

// readLog reads one log. previous: the log before the last restart.
func (g *logGroup) readLog(ctx context.Context, cl *Cluster, pod string, window time.Duration, previous bool) error {
	tail, limit, since := int64(logTailLines), int64(logReadBytes), int64(window/time.Second)
	opts := &corev1.PodLogOptions{Container: g.container, Timestamps: true, TailLines: &tail, LimitBytes: &limit}
	if previous {
		tail = logPreviousLines
		opts.Previous = true
	}
	opts.SinceSeconds = &since
	ctx, cancel := context.WithTimeout(ctx, logReadTimeout)
	defer cancel()
	stream, err := cl.cs.CoreV1().Pods(g.ref.Namespace).GetLogs(pod, opts).Stream(ctx)
	if err != nil {
		return err
	}
	defer stream.Close()
	// Read first, then look at the lines under the lock.
	var lines []string
	err = readLines(io.LimitReader(stream, logReadBytes), logMaxLine, func(line string, _ bool) { lines = append(lines, line) })
	if err != nil && len(lines) == 0 {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.read++
	g.cut = g.cut || (!previous && len(lines) >= logTailLines)
	sc := logScan{g: g, pod: pod}
	for _, l := range lines {
		sc.line(l)
	}
	return nil
}

// ---- the workloads ----

var reCronJobRun = regexp.MustCompile(`^(.+)-\d{8,}$`)

// podWorkload gives the workload of a pod from its owner and its labels,
// with no other request.
func podWorkload(p *corev1.Pod) ObjectRef {
	ref := ObjectRef{Key: "pods", Kind: "Pod", Namespace: p.Namespace, Name: p.Name}
	o := metav1.GetControllerOf(p)
	if o == nil {
		return ref
	}
	group := ""
	if i := strings.IndexByte(o.APIVersion, '/'); i >= 0 {
		group = o.APIVersion[:i]
	}
	switch {
	case group == "apps" && o.Kind == "ReplicaSet":
		if hash := p.Labels["pod-template-hash"]; hash != "" && strings.HasSuffix(o.Name, "-"+hash) {
			ref.Key, ref.Kind, ref.Name = "deployments.apps", "Deployment", strings.TrimSuffix(o.Name, "-"+hash)
		} else if hash := p.Labels["rollouts-pod-template-hash"]; hash != "" && strings.HasSuffix(o.Name, "-"+hash) {
			ref.Key, ref.Kind, ref.Name = "rollouts.argoproj.io", "Rollout", strings.TrimSuffix(o.Name, "-"+hash)
		} else {
			ref.Key, ref.Kind, ref.Name = "replicasets.apps", "ReplicaSet", o.Name
		}
	case group == "apps" && o.Kind == "StatefulSet":
		ref.Key, ref.Kind, ref.Name = "statefulsets.apps", "StatefulSet", o.Name
	case group == "apps" && o.Kind == "DaemonSet":
		ref.Key, ref.Kind, ref.Name = "daemonsets.apps", "DaemonSet", o.Name
	case group == "batch" && o.Kind == "Job":
		ref.Key, ref.Kind, ref.Name = "jobs.batch", "Job", o.Name
		if m := reCronJobRun.FindStringSubmatch(o.Name); m != nil {
			ref.Key, ref.Kind, ref.Name = "cronjobs.batch", "CronJob", m[1]
		}
	}
	return ref
}

func containerStatus(p *corev1.Pod, name string) *corev1.ContainerStatus {
	for i := range p.Status.ContainerStatuses {
		if p.Status.ContainerStatuses[i].Name == name {
			return &p.Status.ContainerStatuses[i]
		}
	}
	return nil
}

// stoppedAt gives the time of the last stop of a container, or zero.
func stoppedAt(st *corev1.ContainerStatus) time.Time {
	if st == nil {
		return time.Time{}
	}
	if t := st.State.Terminated; t != nil && t.ExitCode != 0 {
		return t.FinishedAt.Time
	}
	if t := st.LastTerminationState.Terminated; t != nil && t.ExitCode != 0 {
		return t.FinishedAt.Time
	}
	return time.Time{}
}

// logGroups makes the groups for the pods of one namespace. The pods with
// problems come first, then the newest ones.
func logGroups(pods []corev1.Pod) []*logGroup {
	byWorkload := map[string][]*corev1.Pod{}
	var order []string
	refs := map[string]ObjectRef{}
	for i := range pods {
		p := &pods[i]
		ref := podWorkload(p)
		k := ref.Key + "/" + ref.Name
		if _, ok := refs[k]; !ok {
			refs[k] = ref
			order = append(order, k)
		}
		byWorkload[k] = append(byWorkload[k], p)
	}
	sort.Strings(order)
	var out []*logGroup
	for _, k := range order {
		list := byWorkload[k]
		sort.SliceStable(list, func(i, j int) bool {
			a, b := podTrouble(list[i]), podTrouble(list[j])
			if a != b {
				return a
			}
			return list[i].CreationTimestamp.After(list[j].CreationTimestamp.Time)
		})
		all := len(list)
		list = list[:min(all, logPodsPerWorkload)]
		containers := list[0].Spec.Containers
		for _, c := range containers {
			out = append(out, &logGroup{
				ref: refs[k], container: c.Name, only: len(containers) == 1, pods: list, all: all,
				patterns: map[string]*logErrors{}, paths: map[string]int{},
			})
		}
	}
	return out
}

func podTrouble(p *corev1.Pod) bool {
	for i := range p.Status.ContainerStatuses {
		if st := &p.Status.ContainerStatuses[i]; !st.Ready && st.State.Terminated == nil || st.RestartCount > 0 {
			return true
		}
	}
	return p.Status.Phase == corev1.PodFailed
}

// ---- the run ----

// checkAppLogs reads the logs of the selected namespaces and makes the
// findings. It returns an error only when the credentials do not work.
func (cl *Cluster) checkAppLogs(ctx context.Context, opts checkOptions) (checkResult, error) {
	var res checkResult
	unknown := map[string]bool{} // namespaces and workloads with no result
	res.Unknown = func(f *Finding) bool {
		if unknown[f.Namespace] {
			return true
		}
		return len(f.Objects) > 0 && unknown[f.Namespace+"/"+f.Objects[0].Key+"/"+f.Objects[0].Name]
	}
	skip := func(ns, reason string) {
		unknown[ns] = true
		res.Skipped = append(res.Skipped, SkippedCheck{Check: "app-logs/" + ns, Title: "App logs of " + ns, Reason: reason})
	}

	var groups []*logGroup
	for _, ns := range opts.Watch {
		var pods []corev1.Pod
		page := metav1.ListOptions{Limit: 500}
		for {
			l, err := cl.cs.CoreV1().Pods(ns).List(ctx, page)
			if err != nil {
				if authFailed(err) {
					return res, newCollectError(err)
				}
				skip(ns, friendlyError(err))
				break
			}
			pods = append(pods, l.Items...)
			if page.Continue = l.Continue; l.Continue == "" {
				break
			}
			if len(pods) >= logMaxPods {
				unknown[ns] = true
				res.Skipped = append(res.Skipped, SkippedCheck{Check: "app-logs/" + ns, Title: "Some app logs of " + ns,
					Reason: fmt.Sprintf("The namespace has many pods. Bunting looked at the first %d.", len(pods))})
				break
			}
		}
		groups = append(groups, logGroups(pods)...)
	}

	type job struct {
		g        *logGroup
		pod      string
		previous bool
	}
	var jobs []job
	left := map[string]bool{}
	// One pod of each workload comes first, so that the limit does not cut
	// off complete workloads.
	for i := 0; i < logPodsPerWorkload; i++ {
		for _, g := range groups {
			if i >= len(g.pods) {
				continue
			}
			p := g.pods[i]
			st := containerStatus(p, g.container)
			if st == nil || (st.State.Running == nil && st.State.Terminated == nil && st.LastTerminationState.Terminated == nil) {
				continue // The container did not start yet, so it has no log.
			}
			if len(jobs) >= logMaxReads {
				if i == 0 {
					left[g.ref.Namespace] = true
					unknown[g.ref.Namespace+"/"+g.ref.Key+"/"+g.ref.Name] = true
				}
				continue
			}
			jobs = append(jobs, job{g, p.Name, false})
			if t := st.LastTerminationState.Terminated; t != nil && opts.Now.Sub(t.FinishedAt.Time) < opts.LogWindow {
				jobs = append(jobs, job{g, p.Name, true})
			}
		}
	}

	var wg sync.WaitGroup
	next := make(chan job)
	for range logReaders {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range next {
				err := j.g.readLog(ctx, cl, j.pod, opts.LogWindow, j.previous)
				if err != nil && !j.previous {
					j.g.mu.Lock()
					j.g.lastErr = err
					j.g.mu.Unlock()
				}
			}
		}()
	}
	for _, j := range jobs {
		next <- j
	}
	close(next)
	wg.Wait()

	denied := map[string]error{}
	for _, g := range groups {
		// The list of the pods worked, so the credentials are good. A kubelet
		// or a proxy can still answer with 401.
		if g.lastErr != nil && authFailed(g.lastErr) && !apierrors.IsUnauthorized(g.lastErr) {
			return res, newCollectError(g.lastErr)
		}
		if g.read == 0 && g.lastErr != nil {
			unknown[g.ref.Namespace+"/"+g.ref.Key+"/"+g.ref.Name] = true
			// A pod that went away during the run is no problem.
			if !apierrors.IsNotFound(g.lastErr) && !apierrors.IsBadRequest(g.lastErr) {
				denied[g.ref.Namespace] = g.lastErr
			}
		}
		res.Findings = append(res.Findings, g.findings(opts)...)
	}
	for _, ns := range opts.Watch {
		switch err := denied[ns]; {
		case unknown[ns]:
		case err != nil && apierrors.IsForbidden(err):
			skip(ns, "Your user cannot read pod logs there")
		case err != nil:
			res.Skipped = append(res.Skipped, SkippedCheck{Check: "app-logs/" + ns, Title: "Some app logs of " + ns, Reason: friendlyError(err)})
		case left[ns]:
			res.Skipped = append(res.Skipped, SkippedCheck{Check: "app-logs/" + ns, Title: "Some app logs of " + ns,
				Reason: fmt.Sprintf("Bunting reads at most %d logs in one run", logMaxReads)})
		}
	}
	for _, ns := range opts.Watch {
		if !unknown[ns] {
			res.Done = []string{checkAppCrash, checkAppErrors, checkAppHTTP}
			break
		}
	}
	return res, nil
}

// ---- the findings ----

func (g *logGroup) name() string {
	if g.only {
		return g.ref.Name
	}
	return g.ref.Name + " (" + g.container + ")"
}

func (g *logGroup) finding(check, sev string, parts ...string) Finding {
	ref := g.ref
	if !g.only {
		ref.Note = "container " + g.container
	}
	return Finding{
		ID:    findingID(check, append([]string{g.ref.Namespace, g.ref.Key, g.ref.Name, g.container}, parts...)...),
		Check: check, Pack: packApps, Severity: sev, Namespace: g.ref.Namespace, Objects: []ObjectRef{ref}, Count: 1,
	}
}

func (g *logGroup) logFix(opts checkOptions, previous bool) Fix {
	c := checker{opts: opts}
	args := []string{"logs", target(g.ref), "-c", g.container}
	if g.ref.Kind == "CronJob" || g.ref.Kind == "Rollout" {
		args[1] = g.pods[0].Name // kubectl logs does not know these kinds.
	}
	if previous {
		return readFix("Read the log before the last stop", c.kubectl(g.ref.Namespace, append(args, "--previous", "--tail=100")...))
	}
	return readFix("Read the log", c.kubectl(g.ref.Namespace, append(args, fmt.Sprintf("--since=%dm", int(opts.LogWindow.Minutes())))...))
}

func times(n int, atLeast bool) string {
	s := "once"
	if n > 1 {
		s = fmt.Sprintf("%d times", n)
	}
	if atLeast {
		s = "at least " + s
	}
	return s
}

func (g *logGroup) findings(opts checkOptions) []Finding {
	window := windowText(opts.LogWindow)
	stopped := false
	for _, p := range g.pods {
		if at := stoppedAt(containerStatus(p, g.container)); !at.IsZero() && opts.Now.Sub(at) < opts.LogWindow {
			stopped = true
		}
	}
	type entry struct {
		key string
		p   *logErrors
	}
	var list []entry
	for k, p := range g.patterns {
		list = append(list, entry{k, p})
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.p.fatal != b.p.fatal {
			return a.p.fatal
		}
		if a.p.count != b.p.count {
			return a.p.count > b.p.count
		}
		return a.key < b.key
	})

	var out []Finding
	for i, x := range list {
		if i == logMaxPatterns {
			more := len(list) - i
			f := g.finding(checkAppErrors, sevInfo, "more")
			f.Title = g.name() + " logs many different errors"
			f.Detail = fmt.Sprintf("Bunting shows the %d most important ones. The log has %s %s.", logMaxPatterns, plural(more, "more type"), window)
			f.Fixes = []Fix{g.logFix(opts, false)}
			out = append(out, f)
			break
		}
		p := x.p
		check, sev := checkAppErrors, sevInfo
		if p.count >= 3 || p.class != nil {
			sev = sevWarning
		}
		if p.fatal {
			check, sev = checkAppCrash, sevWarning
			if stopped {
				sev = sevCritical
			}
		}
		f := g.finding(check, sev, x.key)
		short := cutText(p.sample, 90)
		if p.class != nil {
			short = p.class.short
		}
		if p.fatal && stopped {
			f.Title = g.name() + " crashes: " + short
		} else {
			f.Title = g.name() + " logs an error: " + short
		}
		f.Detail = fmt.Sprintf("The log has this error %s %s", times(p.count, g.cut), window)
		if g.all > 1 {
			f.Detail += fmt.Sprintf(", in %d of %s that Bunting read", len(p.pods), plural(len(g.pods), "pod"))
		}
		f.Detail += "."
		if p.class != nil {
			f.Detail += " " + p.class.about
		}
		f.Evidence = append(f.Evidence, "Log: "+p.sample)
		for _, s := range p.stack {
			if s != "" {
				f.Evidence = append(f.Evidence, "Log: "+s)
			}
		}
		f.Evidence = append(f.Evidence, fmt.Sprintf("First at %s, last at %s UTC", p.first.UTC().Format("15:04:05"), p.last.UTC().Format("15:04:05")))
		f.Fixes = []Fix{g.logFix(opts, p.fatal && stopped)}
		out = append(out, f)
	}
	if f, ok := g.httpFinding(opts, window); ok {
		out = append(out, f)
	}
	return out
}

func (g *logGroup) httpFinding(opts checkOptions, window string) (Finding, bool) {
	if g.failed < 5 || g.failed*100 < g.requests {
		return Finding{}, false
	}
	sev := sevWarning
	if g.requests >= 50 && g.failed*5 >= g.requests {
		sev = sevCritical
	}
	f := g.finding(checkAppHTTP, sev)
	f.Title = g.name() + " answers requests with server errors"
	f.Detail = fmt.Sprintf("In the access log, %d of %s %s have a 5xx status (%.0f%%).", g.failed, plural(g.requests, "request"), window, float64(g.failed)*100/float64(g.requests))
	keys := make([]string, 0, len(g.paths))
	for k := range g.paths {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int {
		if d := g.paths[b] - g.paths[a]; d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	for _, k := range keys[:min(len(keys), 4)] {
		f.Evidence = append(f.Evidence, logSample(k, 160)+", "+times(g.paths[k], false))
	}
	f.Fixes = []Fix{g.logFix(opts, false)}
	return f, true
}
