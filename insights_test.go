package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"k8s.io/client-go/rest"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// loopTest runs the loop with a clock, checks and an AI that the test
// controls.
type loopTest struct {
	t  *testing.T
	a  *App
	e  *insightsEngine
	cl *Cluster

	mu      sync.Mutex
	clock   time.Time
	results map[string]checkResult
	uid     string
	err     error
	runs    [][]string
	asked   []analysisRequest
	aiErr   error
	aiHold  chan struct{}
	used    AIUsage
	alerts  []string
	events  int
}

func newLoopTest(t *testing.T) *loopTest {
	t.Helper()
	lt := &loopTest{t: t, clock: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), results: map[string]checkResult{}, uid: "u1"}
	a := &App{
		clusters: map[string]*Cluster{},
		subs:     map[string]*subscription{},
		settings: &settingsStore{s: defaultSettings()},
		envReady: make(chan struct{}),
	}
	a.onEmit = func(name string, data any) {
		lt.mu.Lock()
		defer lt.mu.Unlock()
		if name == "insights" {
			lt.events++
		}
	}
	e := newInsightsEngine(a, t.TempDir())
	a.insights = e
	lt.a, lt.e = a, e
	lt.mock(e)
	lt.cl = lt.connect("dev")
	t.Cleanup(e.stop)
	return lt
}

func (lt *loopTest) mock(e *insightsEngine) {
	e.now = func() time.Time { lt.mu.Lock(); defer lt.mu.Unlock(); return lt.clock }
	e.run = func(_ context.Context, _ *Cluster, packs []string, _ checkOptions) (*packRun, error) {
		lt.mu.Lock()
		defer lt.mu.Unlock()
		lt.runs = append(lt.runs, packs)
		if lt.err != nil {
			return nil, lt.err
		}
		out := &packRun{uid: lt.uid, stats: &ClusterStats{Nodes: 3}, results: map[string]checkResult{}}
		for _, p := range packs {
			r := lt.results[p]
			r.Findings = append([]Finding(nil), r.Findings...)
			out.results[p] = r
		}
		return out, nil
	}
	e.analyze = func(ctx context.Context, req analysisRequest) (*Analysis, error) {
		lt.mu.Lock()
		lt.asked = append(lt.asked, req)
		err, hold := lt.aiErr, lt.aiHold
		lt.mu.Unlock()
		if hold != nil {
			select {
			case <-hold:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if err != nil {
			return nil, err
		}
		return &Analysis{Headline: "h"}, nil
	}
	e.usage = func() AIUsage { lt.mu.Lock(); defer lt.mu.Unlock(); return lt.used }
	e.notify = func(ctxName, title, body string) {
		lt.mu.Lock()
		defer lt.mu.Unlock()
		lt.alerts = append(lt.alerts, title+": "+body)
	}
}

func (lt *loopTest) connect(name string) *Cluster {
	cl := &Cluster{name: name, cfg: &rest.Config{}, info: &ClusterInfo{Context: name}}
	lt.a.mu.Lock()
	lt.a.clusters[name] = cl
	lt.a.mu.Unlock()
	return cl
}

func (lt *loopTest) set(change func(s *Settings)) {
	s := lt.a.settings.Get()
	b, _ := json.Marshal(s)
	var c Settings
	if err := json.Unmarshal(b, &c); err != nil {
		lt.t.Fatal(err)
	}
	change(&c)
	if err := lt.a.settings.Set(c); err != nil {
		lt.t.Fatal(err)
	}
}

func (lt *loopTest) aiOn() {
	lt.set(func(s *Settings) { s.Insights.Clusters["dev"] = ClusterInsights{AI: true} })
}

func (lt *loopTest) find(pack string, checks []string, fs ...Finding) {
	lt.mu.Lock()
	defer lt.mu.Unlock()
	for i := range fs {
		fs[i].Pack = pack
	}
	lt.results[pack] = checkResult{Findings: fs, Done: checks}
}

// wait lets the goroutines of the loop finish.
func (lt *loopTest) wait() {
	lt.t.Helper()
	for i := 0; i < 400; i++ {
		busy := false
		for _, st := range lt.e.all() {
			st.mu.Lock()
			busy = busy || st.running
			if lt.aiHold == nil {
				for _, ai := range st.ai {
					busy = busy || ai.cancel != nil
				}
			}
			st.mu.Unlock()
		}
		if !busy {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	lt.t.Fatal("the loop did not become idle")
}

// step moves the clock and lets the loop look for work. The second look
// is for the AI, which starts after the checks.
func (lt *loopTest) step(d time.Duration) *InsightsReport {
	lt.t.Helper()
	lt.mu.Lock()
	lt.clock = lt.clock.Add(d)
	lt.mu.Unlock()
	for range 2 {
		lt.e.tick()
		lt.wait()
	}
	r, _ := lt.a.GetInsights("dev")
	return r
}

func (lt *loopTest) start() *InsightsReport {
	lt.t.Helper()
	lt.step(0)
	return lt.step(firstRunDelay)
}

func (lt *loopTest) countRuns(pack string) int {
	lt.mu.Lock()
	defer lt.mu.Unlock()
	n := 0
	for _, r := range lt.runs {
		if slices.Contains(r, pack) {
			n++
		}
	}
	return n
}

func (lt *loopTest) askedFor(pack string) int {
	lt.mu.Lock()
	defer lt.mu.Unlock()
	n := 0
	for _, r := range lt.asked {
		if r.Pack == pack {
			n++
		}
	}
	return n
}

func oom(sev string) Finding {
	return Finding{ID: "oom-1", Check: "oom", Severity: sev, Title: "api runs out of memory", Count: 1,
		Objects: []ObjectRef{{Key: "deployments.apps", Kind: "Deployment", Namespace: "shop", Name: "api"}}}
}

func findOne(t *testing.T, r *InsightsReport, id string) *Finding {
	t.Helper()
	for i := range r.Findings {
		if r.Findings[i].ID == id {
			return &r.Findings[i]
		}
	}
	return nil
}

func TestLoopRunsEachPackAtItsInterval(t *testing.T) {
	lt := newLoopTest(t)
	lt.step(0)
	if len(lt.runs) != 0 {
		t.Fatal("the first run must wait until the page has loaded")
	}
	lt.step(firstRunDelay)
	for _, p := range packOrder {
		if p == packApps {
			// No namespace is selected, so there are no logs to read.
			if lt.countRuns(p) != 0 {
				t.Fatal("the apps checks must wait for the user")
			}
			continue
		}
		if lt.countRuns(p) != 1 {
			t.Fatalf("%s ran %d times at the start, want 1", p, lt.countRuns(p))
		}
	}
	for range 12 {
		lt.step(5 * time.Minute)
	}
	want := map[string]int{packOps: 13, packSecurity: 2, packCapacity: 3, packUpgrade: 1}
	for p, n := range want {
		if got := lt.countRuns(p); got != n {
			t.Errorf("%s ran %d times in one hour, want %d", p, got, n)
		}
	}
	// A pack that is off does not run, and Insights that are off do nothing.
	off := false
	lt.set(func(s *Settings) {
		s.Insights.Clusters["dev"] = ClusterInsights{Packs: map[string]PackOverride{packOps: {Enabled: &off}}}
	})
	lt.step(time.Hour)
	if got := lt.countRuns(packOps); got != 13 {
		t.Errorf("ops is off and ran %d times", got-13)
	}
	lt.set(func(s *Settings) { s.Insights.Enabled = false })
	n := len(lt.runs)
	if r := lt.step(24 * time.Hour); len(lt.runs) != n || r.Paused == "" {
		t.Errorf("insights are off: %d more runs, paused=%q", len(lt.runs)-n, r.Paused)
	}
}

func TestFindingLifecycle(t *testing.T) {
	lt := newLoopTest(t)
	lt.find(packOps, []string{"oom"}, oom(sevCritical))
	r := lt.start()
	f := findOne(t, r, "oom-1")
	if f == nil || f.ResolvedAt != "" || f.New {
		t.Fatalf("after the first run: %+v", f)
	}
	first := f.FirstSeen

	// The finding is away for one run only: it stays.
	lt.find(packOps, []string{"oom"})
	if f = findOne(t, lt.step(5*time.Minute), "oom-1"); f.ResolvedAt != "" {
		t.Error("one run without the finding must not resolve it")
	}
	if f = findOne(t, lt.step(5*time.Minute), "oom-1"); f.ResolvedAt == "" {
		t.Error("the finding is away for 10 minutes and must be resolved")
	}
	// It returns soon after: the same problem with the same age.
	lt.find(packOps, []string{"oom"}, oom(sevCritical))
	if f = findOne(t, lt.step(5*time.Minute), "oom-1"); f.ResolvedAt != "" || f.FirstSeen != first {
		t.Errorf("a finding that returns soon: %+v, first seen %s", f, first)
	}
	// The check cannot run: its finding stays.
	lt.mu.Lock()
	lt.results[packOps] = checkResult{Skipped: []SkippedCheck{{Check: "oom", Reason: "Access denied"}}}
	lt.mu.Unlock()
	if f = findOne(t, lt.step(time.Hour), "oom-1"); f.ResolvedAt != "" {
		t.Error("a check that could not run must not resolve its finding")
	}
	// The user fixed it and presses the button.
	lt.find(packOps, []string{"oom"})
	if err := lt.a.RunInsights("dev", packOps); err != nil {
		t.Fatal(err)
	}
	lt.wait()
	if f = findOne(t, lt.step(0), "oom-1"); f.ResolvedAt == "" {
		t.Error("a run of the user must resolve the finding at once")
	}
	// Later it is a new problem, and in the end the old one goes away.
	lt.find(packOps, []string{"oom"}, oom(sevCritical))
	if f = findOne(t, lt.step(2*time.Hour), "oom-1"); f.ResolvedAt != "" || f.FirstSeen == first {
		t.Errorf("a finding that returns after hours must be new: %+v", f)
	}
	lt.find(packOps, []string{"oom"})
	lt.step(time.Hour)
	if f = findOne(t, lt.step(keepResolved+time.Hour), "oom-1"); f != nil {
		t.Errorf("an old resolved finding must go away: %+v", f)
	}
}

func TestNewSinceLastVisit(t *testing.T) {
	lt := newLoopTest(t)
	lt.find(packOps, []string{"oom"}, oom(sevCritical))
	lt.start()
	lt.a.InsightsSeen("dev")
	other := oom(sevWarning)
	other.ID = "oom-2"
	lt.find(packOps, []string{"oom"}, oom(sevCritical), other)
	r := lt.step(5 * time.Minute)
	if findOne(t, r, "oom-1").New || !findOne(t, r, "oom-2").New {
		t.Error("only the finding after the visit is new")
	}
	lt.a.InsightsSeen("dev")
	if r = lt.step(time.Second); findOne(t, r, "oom-2").New {
		t.Error("after the next visit the finding is not new")
	}
}

func TestSnooze(t *testing.T) {
	lt := newLoopTest(t)
	lt.find(packOps, []string{"oom"}, oom(sevWarning))
	lt.start()
	if lt.a.SnoozeFinding("dev", "oom-1", 0, "  ") == nil {
		t.Error("a risk cannot be accepted without a reason")
	}
	if lt.a.SnoozeFinding("dev", "nope", 1, "") == nil {
		t.Error("an unknown finding must give an error")
	}
	if err := lt.a.SnoozeFinding("dev", "oom-1", 1, "known"); err != nil {
		t.Fatal(err)
	}
	if f := findOne(t, lt.step(time.Hour), "oom-1"); f.Snooze == nil || f.Snooze.Reason != "known" {
		t.Fatalf("the snooze must stay: %+v", f.Snooze)
	}
	if f := findOne(t, lt.step(24*time.Hour), "oom-1"); f.Snooze != nil {
		t.Error("the snooze is over after one day")
	}
	// An accepted risk stays for good, but not if it gets worse.
	if err := lt.a.SnoozeFinding("dev", "oom-1", 0, "test cluster"); err != nil {
		t.Fatal(err)
	}
	if f := findOne(t, lt.step(100*24*time.Hour), "oom-1"); f.Snooze == nil {
		t.Error("an accepted risk must stay hidden")
	}
	lt.find(packOps, []string{"oom"}, oom(sevCritical))
	if f := findOne(t, lt.step(time.Hour), "oom-1"); f.Snooze != nil {
		t.Error("a finding that got worse must come back")
	}
	if err := lt.a.SnoozeFinding("dev", "oom-1", 7, ""); err != nil {
		t.Fatal(err)
	}
	if err := lt.a.UnsnoozeFinding("dev", "oom-1"); err != nil {
		t.Fatal(err)
	}
	if f := findOne(t, lt.step(0), "oom-1"); f.Snooze != nil {
		t.Error("the user showed the finding again")
	}
}

func TestHistoryIsSaved(t *testing.T) {
	lt := newLoopTest(t)
	lt.find(packOps, []string{"oom"}, oom(sevCritical))
	lt.start()
	if err := lt.a.SnoozeFinding("dev", "oom-1", 0, "known"); err != nil {
		t.Fatal(err)
	}
	path := insightsPath(lt.e.dir, "dev")
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("history file: %v %v", info, err)
	}
	// The next start of the app reads it.
	e2 := newInsightsEngine(lt.a, lt.e.dir)
	lt.mock(e2)
	defer e2.stop()
	f := findOne(t, e2.report(e2.state("dev")), "oom-1")
	if f == nil || f.Snooze == nil || f.Snooze.Reason != "known" {
		t.Fatalf("after a restart: %+v", f)
	}
	// Another cluster with the same context name starts from zero.
	lt.mu.Lock()
	lt.uid = "u2"
	lt.mu.Unlock()
	if f := findOne(t, lt.step(time.Hour), "oom-1"); f == nil || f.Snooze != nil {
		t.Errorf("the history of the old cluster must go away: %+v", f)
	}
	// A broken file is not an error.
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadInsights(lt.e.dir, "dev"); len(got.Findings) != 0 || got.Packs[packOps] == nil {
		t.Errorf("broken file: %+v", got)
	}
	old := filepath.Join(lt.e.dir, "old.json")
	_ = os.WriteFile(old, []byte("{}"), 0o600)
	cleanInsightsDir(lt.e.dir, time.Now().Add(keepInsightsFiles+time.Hour))
	if _, err := os.Stat(old); err == nil {
		t.Error("an old history file must be deleted")
	}
}

func TestLoopStopsWhenTheCredentialsFail(t *testing.T) {
	lt := newLoopTest(t)
	lt.err = &collectError{Auth: true, Msg: "The API server rejected the credentials"}
	r := lt.start()
	if r.Paused == "" {
		t.Fatal("the report must tell that the loop stopped")
	}
	n := len(lt.runs)
	lt.step(24 * time.Hour)
	if len(lt.runs) != n {
		t.Fatal("no try without the user: it can open a browser login")
	}
	// A new connection starts the loop again.
	lt.mu.Lock()
	lt.err = nil
	lt.mu.Unlock()
	lt.connect("dev")
	lt.step(0)
	if r = lt.step(firstRunDelay); r.Paused != "" || len(lt.runs) != n+1 {
		t.Errorf("after a new connection: paused=%q, %d runs", r.Paused, len(lt.runs)-n)
	}
}

func TestLoopTriesAgainWhenTheClusterIsAway(t *testing.T) {
	lt := newLoopTest(t)
	lt.find(packOps, []string{"oom"}, oom(sevCritical))
	lt.start()
	lt.mu.Lock()
	lt.err = &collectError{Msg: "No answer"}
	lt.mu.Unlock()
	r := lt.step(5 * time.Minute)
	if r.Paused != "" || r.Packs[0].Error == "" || findOne(t, r, "oom-1").ResolvedAt != "" {
		t.Fatalf("a cluster that is away: %+v", r.Packs[0])
	}
	n := lt.countRuns(packOps)
	lt.step(time.Minute)
	if lt.countRuns(packOps) != n {
		t.Error("the next try must wait")
	}
	lt.mu.Lock()
	lt.err = nil
	lt.mu.Unlock()
	if r = lt.step(unreachableRetry); r.Packs[0].Error != "" || lt.countRuns(packOps) != n+1 {
		t.Errorf("the cluster is back: %+v", r.Packs[0])
	}
}

func TestBrowserLoginOnlyInFocus(t *testing.T) {
	lt := newLoopTest(t)
	lt.cl.cfg = &rest.Config{ExecProvider: &clientcmdapi.ExecConfig{Command: "kubectl", Args: []string{"oidc-login", "get-token"}}}
	if r := lt.start(); len(lt.runs) != 0 || r.Paused == "" {
		t.Fatalf("not in focus: %d runs, paused=%q", len(lt.runs), r.Paused)
	}
	lt.a.InsightsFocus("dev")
	if r := lt.step(0); len(lt.runs) != 1 || r.Paused != "" {
		t.Errorf("in focus: %d runs, paused=%q", len(lt.runs), r.Paused)
	}
	for _, c := range []struct {
		cmd  string
		args []string
		want bool
	}{
		{"/usr/local/bin/aws", []string{"eks", "get-token"}, false},
		{"gke-gcloud-auth-plugin", nil, false},
		{"kubelogin", []string{"get-token", "--login", "azurecli"}, false},
		{"kubelogin", []string{"get-token", "--login", "devicecode"}, true},
		{"kubectl-oidc_login", nil, true},
		{"tsh", []string{"kube", "credentials"}, true},
	} {
		if got := opensBrowser(&clientcmdapi.ExecConfig{Command: c.cmd, Args: c.args}); got != c.want {
			t.Errorf("%s %v: %v, want %v", c.cmd, c.args, got, c.want)
		}
	}
}

func TestAIOnlyWhenTheFindingsChange(t *testing.T) {
	lt := newLoopTest(t)
	lt.find(packOps, []string{"oom"}, oom(sevCritical))
	lt.start()
	if len(lt.asked) != 0 {
		t.Fatal("the AI is off until the user turns it on")
	}
	lt.aiOn()
	r := lt.step(0)
	if lt.askedFor(packOps) != 1 || len(lt.asked) != 1 || r.Packs[0].Analysis == nil || r.Packs[0].Stale {
		t.Fatalf("AI on: asked %d times, %+v", len(lt.asked), r.Packs[0])
	}
	// The same problem with other counts: no call.
	same := oom(sevCritical)
	same.Detail = "It restarted 99 times."
	lt.find(packOps, []string{"oom"}, same)
	for range 20 {
		lt.step(5 * time.Minute)
	}
	if len(lt.asked) != 1 {
		t.Errorf("nothing changed, but the AI was asked %d times", len(lt.asked))
	}
	// A new problem: one call.
	other := oom(sevWarning)
	other.ID = "oom-2"
	lt.find(packOps, []string{"oom"}, same, other)
	lt.step(5 * time.Minute)
	if len(lt.asked) != 2 || len(lt.asked[1].Findings) != 2 {
		t.Errorf("a new finding: asked %d times", len(lt.asked))
	}
	// A change right after a call waits.
	lt.find(packOps, []string{"oom"}, oom(sevCritical))
	if err := lt.a.SnoozeFinding("dev", "oom-2", 1, ""); err != nil {
		t.Fatal(err)
	}
	if r = lt.step(time.Minute); len(lt.asked) != 2 || !r.Packs[0].Stale {
		t.Errorf("the next call must wait: asked %d times, stale=%v", len(lt.asked), r.Packs[0].Stale)
	}
	lt.step(aiMinGap)
	if len(lt.asked) != 3 || len(lt.asked[2].Findings) != 1 {
		t.Errorf("the AI must not get a snoozed finding: asked %d times", len(lt.asked))
	}
	// No findings: the old text goes away, without a call.
	lt.find(packOps, []string{"oom"})
	lt.step(5 * time.Minute)
	if r = lt.step(10 * time.Minute); r.Packs[0].Analysis != nil || len(lt.asked) != 3 {
		t.Errorf("no findings: %+v", r.Packs[0].Analysis)
	}
}

func TestAIWaitsForThePlanLimit(t *testing.T) {
	lt := newLoopTest(t)
	lt.find(packOps, []string{"oom"}, oom(sevCritical))
	lt.aiOn()
	lt.used = AIUsage{Known: true, FiveHour: 0.2, Week: 0.85, WeekReset: rfc3339(lt.clock.Add(24 * time.Hour))}
	r := lt.start()
	if len(lt.asked) != 0 || !strings.Contains(r.AIPaused, "85% of the weekly limit") {
		t.Fatalf("over the limit: asked %d times, %q", len(lt.asked), r.AIPaused)
	}
	// The user can still ask.
	if err := lt.a.RunInsights("dev", packOps); err != nil {
		t.Fatal(err)
	}
	lt.wait()
	lt.step(0)
	if len(lt.asked) != 1 {
		t.Errorf("a run of the user: asked %d times", len(lt.asked))
	}
	// After the reset, the old numbers mean nothing.
	if r = lt.step(25 * time.Hour); r.AIPaused != "" {
		t.Errorf("after the reset: %q", r.AIPaused)
	}
	if s := usagePause(AIUsage{Known: true, FiveHour: 0.99}, 0, lt.clock); s != "" {
		t.Errorf("0 turns the rule off: %q", s)
	}
}

func TestAIErrorsWaitAndTheSwitchStopsTheCall(t *testing.T) {
	lt := newLoopTest(t)
	lt.find(packOps, []string{"oom"}, oom(sevCritical))
	lt.aiOn()
	lt.aiErr = errors.New("not signed in")
	r := lt.start()
	if r.Packs[0].AIError != "not signed in" {
		t.Fatalf("error: %+v", r.Packs[0])
	}
	lt.step(5 * time.Minute)
	if len(lt.asked) != 1 {
		t.Errorf("the next try must wait: %d calls", len(lt.asked))
	}
	lt.step(aiRetryAfter)
	if len(lt.asked) != 2 {
		t.Errorf("after the wait: %d calls", len(lt.asked))
	}
	// Turn the AI off during a call.
	lt.mu.Lock()
	lt.aiErr, lt.aiHold = nil, make(chan struct{})
	lt.mu.Unlock()
	if r = lt.step(aiRetryAfter); !r.Packs[0].AIRunning {
		t.Fatal("the call must run now")
	}
	lt.set(func(s *Settings) { s.Insights.Clusters["dev"] = ClusterInsights{} })
	lt.e.tick()
	lt.mu.Lock()
	lt.aiHold = nil
	lt.mu.Unlock()
	lt.wait()
	if r = lt.step(0); r.AI || r.Packs[0].AIRunning || r.Packs[0].Analysis != nil || r.Packs[0].AIError != "" {
		t.Errorf("the AI is off: %+v", r.Packs[0])
	}
}

func TestNotifyNewCriticalFindings(t *testing.T) {
	lt := newLoopTest(t)
	lt.set(func(s *Settings) { s.Insights.Notify = true; s.Contexts["dev"] = ContextPrefs{Alias: "Dev EU"} })
	lt.find(packOps, []string{"oom"}, oom(sevCritical))
	lt.start()
	if len(lt.alerts) != 0 {
		t.Fatalf("the first run finds old problems and must be quiet: %v", lt.alerts)
	}
	b, c, d := oom(sevCritical), oom(sevCritical), oom(sevWarning)
	b.ID, b.Title, c.ID, d.ID = "b", "db is down", "c", "d"
	lt.find(packOps, []string{"oom"}, oom(sevCritical), b, c, d)
	lt.step(5 * time.Minute)
	if len(lt.alerts) != 1 || lt.alerts[0] != "Dev EU: db is down, and 1 more critical finding" {
		t.Fatalf("alerts: %v", lt.alerts)
	}
	lt.step(5 * time.Minute)
	d.Severity = sevCritical
	lt.find(packOps, []string{"oom"}, oom(sevCritical), b, c, d)
	lt.step(5 * time.Minute)
	if len(lt.alerts) != 2 {
		t.Errorf("only the finding that got worse is news: %v", lt.alerts)
	}
}

// The user connects again while the checks run: the old result is dropped.
func TestReconnectDuringTheChecks(t *testing.T) {
	lt := newLoopTest(t)
	lt.start()
	hold := make(chan struct{})
	inner, old := lt.e.run, lt.cl
	lt.e.run = func(ctx context.Context, cl *Cluster, packs []string, o checkOptions) (*packRun, error) {
		<-hold
		if cl != old {
			lt.find(packOps, []string{"oom"})
		}
		return inner(ctx, cl, packs, o)
	}
	lt.find(packOps, []string{"oom"}, oom(sevCritical))
	if err := lt.a.RunInsights("dev", packOps); err != nil {
		t.Fatal(err)
	}
	// A second request during the run starts one more run after it.
	if err := lt.a.RunInsights("dev", packSecurity); err != nil {
		t.Fatal(err)
	}
	lt.connect("dev")
	lt.e.tick()
	close(hold)
	lt.wait()
	if r, _ := lt.a.GetInsights("dev"); findOne(t, r, "oom-1") != nil {
		t.Error("the result is from the old connection")
	}
	if got := lt.countRuns(packSecurity); got != 2 {
		t.Errorf("security ran %d times, want 2", got)
	}
}

func (lt *loopTest) watch(logs bool, ns ...string) {
	lt.set(func(s *Settings) {
		s.Insights.Clusters["dev"] = ClusterInsights{AI: true, Logs: logs, Watch: ns}
		s.Insights.Notify = true
	})
}

func appError(id, ns string) Finding {
	return Finding{ID: id, Check: checkAppErrors, Severity: sevCritical, Title: id, Namespace: ns, Count: 1}
}

func appsPack(r *InsightsReport) PackReport {
	return r.Packs[slices.IndexFunc(r.Packs, func(p PackReport) bool { return p.Pack == packApps })]
}

func TestAppsPackFollowsTheSelection(t *testing.T) {
	lt := newLoopTest(t)
	r := lt.start()
	if p := appsPack(r); !p.Setup || p.Enabled || lt.countRuns(packApps) != 0 {
		t.Fatalf("with no selection: %+v", p)
	}
	lt.find(packApps, []string{checkAppErrors}, appError("a", "shop"))
	lt.watch(false, "shop")
	r = lt.step(time.Second)
	if p := appsPack(r); p.Setup || !p.Enabled || lt.countRuns(packApps) != 1 || findOne(t, r, "a") == nil {
		t.Fatalf("after the selection: %+v, %d runs", p, lt.countRuns(packApps))
	}
	if len(lt.runs[len(lt.runs)-1]) != 1 || r.Stats == nil || r.Stats.Nodes != 3 {
		t.Error("a run of the logs alone must keep the numbers of the cluster")
	}
	// Another namespace: the logs are read at once, and its old problems
	// make no notification.
	lt.find(packApps, []string{checkAppErrors}, appError("a", "shop"), appError("b", "bank"))
	lt.watch(false, "shop", "bank")
	if r = lt.step(time.Second); lt.countRuns(packApps) != 2 || findOne(t, r, "b") == nil || len(lt.alerts) != 0 {
		t.Errorf("a new namespace: %d runs, alerts %v", lt.countRuns(packApps), lt.alerts)
	}
	// Later a new error is news.
	lt.find(packApps, []string{checkAppErrors}, appError("a", "shop"), appError("b", "bank"), appError("c", "bank"))
	if lt.step(5 * time.Minute); len(lt.alerts) != 1 {
		t.Errorf("a new error: alerts %v", lt.alerts)
	}
	// A log that cannot be read keeps its findings.
	lt.mu.Lock()
	lt.results[packApps] = checkResult{Done: []string{checkAppErrors}, Unknown: func(f *Finding) bool { return f.Namespace == "bank" }}
	lt.mu.Unlock()
	r = lt.step(time.Hour)
	if findOne(t, r, "a").ResolvedAt == "" || findOne(t, r, "b").ResolvedAt != "" {
		t.Error("only the findings of shop are resolved")
	}
	// The findings go away with the namespace.
	lt.watch(false, "shop")
	if r = lt.step(0); findOne(t, r, "b") != nil || findOne(t, r, "a") == nil {
		t.Error("the findings of a namespace that is not selected must go away")
	}
}

func TestAppLogsGoToTheAIOnlyWithPermission(t *testing.T) {
	lt := newLoopTest(t)
	lt.find(packOps, []string{"oom"}, oom(sevCritical))
	lt.find(packApps, []string{checkAppErrors}, appError("a", "shop"))
	lt.watch(false, "shop")
	r := lt.start()
	if lt.askedFor(packApps) != 0 || lt.askedFor(packOps) != 1 {
		t.Fatalf("no permission for the logs, but the AI got them %d times", lt.askedFor(packApps))
	}
	lt.watch(true, "shop")
	if r = lt.step(time.Second); lt.askedFor(packApps) != 1 || appsPack(r).Analysis == nil {
		t.Fatalf("with the permission: asked %d times", lt.askedFor(packApps))
	}
	lt.watch(false, "shop")
	if r = lt.step(aiMinGap); lt.askedFor(packApps) != 1 || appsPack(r).Analysis != nil {
		t.Errorf("the permission is gone: %+v", appsPack(r))
	}
}
