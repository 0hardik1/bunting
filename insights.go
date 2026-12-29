package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// The times of the loop.
const (
	// The loop looks for work at this interval. A look costs almost nothing.
	loopTick = 5 * time.Second
	// The first run waits for this time after the connection, because the
	// page that opens at the same time also reads many lists.
	firstRunDelay = 3 * time.Second
	// The time limit for the checks of one cluster.
	checksTimeout = 2 * time.Minute
	// A finding that is away for this time is resolved. A problem that
	// comes and goes (a pod between two crashes) thus stays one finding.
	resolveAfter = 10 * time.Minute
	// A resolved finding that returns in this time is the same problem.
	reopenWithin = time.Hour
	// Resolved findings stay on the page for this time.
	keepResolved = 7 * 24 * time.Hour
	// The loop does not call the AI more often than this for one pack, also
	// when the findings change all the time.
	aiMinGap = 10 * time.Minute
	// The wait after an AI call that failed.
	aiRetryAfter = 15 * time.Minute
	// The number of clusters that the loop checks at the same time.
	loopWorkers = 2
	// The wait before a new try when the cluster did not answer.
	unreachableRetry = 5 * time.Minute
)

// packRun is the result of the checks of some packs of one cluster. uid and
// stats are empty when only the logs were read.
type packRun struct {
	uid     string
	stats   *ClusterStats
	results map[string]checkResult
}

// insightsEngine runs the checks of all connected clusters in a loop, keeps
// the history of the findings, and asks the AI when the findings changed.
type insightsEngine struct {
	a   *App
	dir string // the folder of the history files, "" to save nothing

	// These are functions so that the tests can replace them.
	now     func() time.Time
	run     func(ctx context.Context, cl *Cluster, packs []string, opts checkOptions) (*packRun, error)
	analyze func(ctx context.Context, req analysisRequest) (*Analysis, error)
	usage   func() AIUsage
	notify  func(ctxName, title, body string)

	ctx     context.Context
	cancel  context.CancelFunc
	wake    chan struct{}
	workers chan struct{}

	mu     sync.Mutex
	states map[string]*insightsState
	// The cluster that the user looks at.
	focus string
}

// insightsState is the state of one cluster.
type insightsState struct {
	// sendMu keeps the reports to the page in their order. Lock it before mu.
	sendMu sync.Mutex

	mu   sync.Mutex
	name string

	// The saved part.
	insightsFile

	// The connection that the loop saw last, and when it saw it first. A new
	// connection starts a loop that stopped because of the credentials.
	conn   *Cluster
	connAt time.Time

	running bool
	// Packs that RunInsights asked for while the checks were running.
	again map[string]bool
	// The credentials were rejected. The loop waits for the user.
	authError string
	// This cluster waits because its auth plugin can open a browser.
	background bool
	ai         map[string]*aiPackState
}

// aiPackState is the state of the AI for one pack.
type aiPackState struct {
	cancel context.CancelFunc
	err    string
	last   time.Time // the start of the last call
	// force: the user asked for a run, so the call does not wait.
	force bool
}

// insightsFile is the history of one cluster on the disk. It has names,
// events and settings of the cluster, but no Secret values.
type insightsFile struct {
	Context  string              `json:"context"`
	UID      string              `json:"uid"`
	Findings map[string]*Finding `json:"findings"`
	Packs    map[string]*packLog `json:"packs"`
	Stats    *ClusterStats       `json:"stats,omitempty"`
	// SeenAt is the time when the user last looked at the page.
	SeenAt string `json:"seenAt,omitempty"`
	// Notified has the time of the last notification of each finding.
	Notified map[string]string `json:"notified,omitempty"`
}

type packLog struct {
	LastRun  string         `json:"lastRun,omitempty"`
	NextTry  string         `json:"nextTry,omitempty"`
	Checks   int            `json:"checks"`
	Skipped  []SkippedCheck `json:"skipped,omitempty"`
	Error    string         `json:"error,omitempty"`
	Analysis *Analysis      `json:"analysis,omitempty"`
	// Watch has the namespaces of the last run of the Apps pack.
	Watch []string `json:"watch,omitempty"`
}

func newInsightsEngine(a *App, dir string) *insightsEngine {
	e := &insightsEngine{
		a:       a,
		dir:     dir,
		now:     time.Now,
		wake:    make(chan struct{}, 1),
		workers: make(chan struct{}, loopWorkers),
		states:  map[string]*insightsState{},
	}
	e.run = runPacks
	e.analyze = a.analyzeFindings
	e.usage = a.aiUsage
	e.notify = a.sendNotification
	e.ctx, e.cancel = context.WithCancel(context.Background())
	return e
}

// insightsDir is the folder of the history files, next to the settings.
func (st *settingsStore) insightsDir() string {
	if st.path == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(st.path), "insights")
}

// runPacks reads the cluster once and runs the checks of the packs.
func runPacks(ctx context.Context, cl *Cluster, packs []string, opts checkOptions) (*packRun, error) {
	out := &packRun{results: map[string]checkResult{}}
	var rest []string
	for _, p := range packs {
		if p != packApps {
			rest = append(rest, p)
		}
	}
	if len(rest) > 0 {
		snap, err := cl.collectSnapshot(ctx, rest)
		if err != nil {
			return nil, err
		}
		stats := snap.stats()
		out.uid, out.stats = snap.clusterUID(), &stats
		for _, p := range rest {
			r := runChecks(snap, p, opts)
			for i := range r.Findings {
				hideCredentials(&r.Findings[i])
			}
			out.results[p] = r
		}
	}
	if len(rest) < len(packs) {
		r, err := cl.checkAppLogs(ctx, opts)
		if err != nil {
			return nil, err
		}
		out.results[packApps] = r
	}
	return out, nil
}

// hideCredentials cleans the texts that come from the cluster, such as the
// message of an event. The history file and the exports have them.
func hideCredentials(f *Finding) {
	f.Detail = redactText(f.Detail)
	for i, e := range f.Evidence {
		f.Evidence[i] = redactText(e)
	}
}

// start runs the loop until stop.
func (e *insightsEngine) start() {
	cleanInsightsDir(e.dir, e.now())
	go func() {
		t := time.NewTicker(loopTick)
		defer t.Stop()
		for {
			select {
			case <-e.ctx.Done():
				return
			case <-t.C:
			case <-e.wake:
			}
			e.tick()
		}
	}()
}

func (e *insightsEngine) stop() { e.cancel() }

func (e *insightsEngine) kick() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// state returns the state of a cluster. The first call reads its history.
func (e *insightsEngine) state(name string) *insightsState {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.states[name]
	if st == nil {
		st = &insightsState{name: name, again: map[string]bool{}, ai: map[string]*aiPackState{}}
		st.insightsFile = loadInsights(e.dir, name)
		for _, p := range packOrder {
			st.ai[p] = &aiPackState{}
		}
		e.states[name] = st
	}
	return st
}

func (e *insightsEngine) focused() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.focus
}

// tick starts the work that is due.
func (e *insightsEngine) tick() {
	set := e.a.settings.Get().Insights
	e.a.mu.Lock()
	conns := make([]*Cluster, 0, len(e.a.clusters))
	for _, cl := range e.a.clusters {
		if cl.info != nil {
			conns = append(conns, cl)
		}
	}
	e.a.mu.Unlock()
	focus := e.focused()
	for _, cl := range conns {
		e.tickCluster(cl, set, cl.name == focus)
	}
	e.stopAI(set)
}

func (e *insightsEngine) tickCluster(cl *Cluster, set InsightsSettings, focused bool) {
	st := e.state(cl.name)
	now := e.now()
	st.mu.Lock()
	if st.conn != cl {
		st.conn, st.connAt, st.authError = cl, now, ""
	}
	if !set.Enabled {
		st.mu.Unlock()
		return
	}
	waits := !focused && cl.cfg != nil && opensBrowser(cl.cfg.ExecProvider)
	changed := st.background != waits
	st.background = waits
	var due []string
	if st.authError == "" && !waits && !st.running && passed(now, st.connAt) >= firstRunDelay {
		due = st.due(cl.name, set, now)
		st.running = len(due) > 0
	}
	st.mu.Unlock()
	if changed {
		e.send(st)
	}
	if len(due) > 0 {
		go e.check(cl, st, due, false)
	}
	for _, p := range packOrder {
		e.maybeAnalyze(st, p, set)
	}
}

// due returns the packs whose interval is over. The caller holds st.mu.
func (st *insightsState) due(name string, set InsightsSettings, now time.Time) []string {
	var out []string
	for _, p := range packOrder {
		ps := set.pack(name, p)
		l := st.Packs[p]
		if try := parseTime(l.NextTry); !ps.Enabled || now.Before(try) && try.Sub(now) <= unreachableRetry {
			continue
		}
		if p == packApps {
			watch := set.Clusters[name].Watch
			if len(watch) == 0 {
				continue
			}
			if !slices.Equal(watch, l.Watch) {
				// The user selected other namespaces.
				out = append(out, p)
				continue
			}
		}
		if last := parseTime(l.LastRun); last.IsZero() || passed(now, last) >= time.Duration(ps.IntervalMin)*time.Minute {
			out = append(out, p)
		}
	}
	return out
}

// passed returns the time since t. If t is in the future, the clock of the Mac
// was wrong before, and nobody knows how long it is. Then it is very long, so
// that the loop does not wait for that time.
func passed(now, t time.Time) time.Duration {
	if t.After(now.Add(time.Minute)) {
		return math.MaxInt64
	}
	return now.Sub(t)
}

// check runs the checks of some packs. st.running is already set. manual:
// the user pressed the button.
func (e *insightsEngine) check(cl *Cluster, st *insightsState, packs []string, manual bool) {
	e.send(st)
	select {
	case e.workers <- struct{}{}:
	case <-e.ctx.Done():
		return
	}
	set := e.a.settings.Get().Insights
	watch := slices.Clone(set.Clusters[cl.name].Watch)
	ctx, cancel := context.WithTimeout(e.ctx, checksTimeout)
	res, err := e.run(ctx, cl, packs, checkOptions{
		Context: cl.name, IgnoredNamespaces: set.IgnoredNamespaces, Now: e.now(),
		Watch: watch, LogWindow: logWindow(set.pack(cl.name, packApps).IntervalMin),
	})
	cancel()
	<-e.workers

	if e.ctx.Err() != nil {
		// Bunting stops. This is no error of the cluster.
		return
	}

	now := e.now()
	var alerts []Finding
	st.mu.Lock()
	replaced := st.conn != cl && st.conn != nil
	switch {
	case replaced:
		// The user connected again during the checks. The next look of the
		// loop starts them again, but a run of the user does not wait.
		for _, p := range packs {
			st.again[p] = st.again[p] || manual
		}
		cl = st.conn
	case err != nil:
		var ce *collectError
		if errors.As(err, &ce) && ce.Auth {
			st.authError = ce.Msg
		}
		for _, p := range packs {
			st.Packs[p].Error = friendlyError(err)
			st.Packs[p].NextTry = rfc3339(now.Add(unreachableRetry))
		}
	default:
		alerts = st.apply(res, packs, watch, now, manual)
	}
	st.running = false
	var more []string
	for _, p := range packOrder {
		if st.again[p] {
			more = append(more, p)
		}
		if manual && !replaced {
			st.ai[p].force = st.ai[p].force || slices.Contains(packs, p)
		}
	}
	st.again = map[string]bool{}
	if st.authError != "" {
		// A new try can open one more login.
		more = nil
	}
	if len(more) > 0 {
		st.running = true
	}
	e.save(st)
	st.mu.Unlock()
	e.send(st)
	if len(more) > 0 {
		go e.check(cl, st, more, true)
	}
	if set.Notify && len(alerts) > 0 {
		e.alert(st.name, alerts)
	}
	e.kick()
}

// apply merges the results of the checks into the history. It returns the
// critical findings that the user must hear about. The caller holds st.mu.
func (st *insightsState) apply(res *packRun, packs, watch []string, now time.Time, manual bool) []Finding {
	if st.UID != "" && res.uid != "" && st.UID != res.uid {
		// The context points to another cluster now, for example a local
		// cluster that was made again with the same name.
		st.insightsFile = emptyInsights(st.name)
	}
	if res.uid != "" {
		st.UID = res.uid
	}
	if res.stats != nil {
		st.Stats = res.stats
	}
	ts := rfc3339(now)

	var alerts []Finding
	for _, p := range packs {
		r := res.results[p]
		l := st.Packs[p]
		first := l.LastRun == ""
		if p == packApps {
			// The old problems of a namespace that is new here are no news.
			first = first || !slices.Equal(watch, l.Watch)
			l.Watch = watch
		}
		l.LastRun, l.NextTry, l.Error = ts, "", ""
		l.Checks, l.Skipped = len(r.Done), r.Skipped

		found := map[string]bool{}
		for i := range r.Findings {
			f := r.Findings[i]
			found[f.ID] = true
			old := st.Findings[f.ID]
			f.FirstSeen, f.LastSeen = ts, ts
			raised := true
			if old != nil {
				raised = sevRank(f.Severity) > sevRank(old.Severity)
				if old.ResolvedAt == "" || now.Sub(parseTime(old.ResolvedAt)) < reopenWithin {
					f.FirstSeen = old.FirstSeen
				} else {
					raised = true
				}
				f.Snooze = old.Snooze
			}
			f.endSnooze(now)
			st.Findings[f.ID] = &f
			// The first run finds all the old problems at once. This is no
			// news, so it makes no notification.
			if raised && !first && f.Severity == sevCritical && f.active() && passed(now, parseTime(st.Notified[f.ID])) > 24*time.Hour {
				st.Notified[f.ID] = ts
				alerts = append(alerts, f)
			}
		}

		// A check that could not run says nothing about its old findings.
		skipped := map[string]bool{}
		for _, s := range r.Skipped {
			skipped[s.Check] = true
		}
		for _, f := range st.Findings {
			if f.Pack != p || found[f.ID] || f.ResolvedAt != "" || skipped[f.Check] {
				continue
			}
			if r.Unknown != nil && r.Unknown(f) {
				continue
			}
			if manual || passed(now, parseTime(f.LastSeen)) >= resolveAfter {
				f.ResolvedAt = ts
			}
		}
	}
	for id, f := range st.Findings {
		f.endSnooze(now)
		if f.ResolvedAt != "" && now.Sub(parseTime(f.ResolvedAt)) > keepResolved {
			delete(st.Findings, id)
		}
	}
	for id, at := range st.Notified {
		if now.Sub(parseTime(at)) > keepResolved {
			delete(st.Notified, id)
		}
	}
	return alerts
}

// dropUnwatched removes the findings of the namespaces that the user does
// not watch any more. The caller holds st.mu.
func (st *insightsState) dropUnwatched(watch []string) {
	for id, f := range st.Findings {
		if f.Pack == packApps && !slices.Contains(watch, f.Namespace) {
			delete(st.Findings, id)
		}
	}
}

// aiPack tells if the AI can explain a pack. The findings of the Apps pack
// have parts of the logs, so they need the permission for the logs.
func aiPack(set InsightsSettings, ctxName, pack string) bool {
	c := set.Clusters[ctxName]
	return set.Enabled && c.AI && set.pack(ctxName, pack).Enabled && (pack != packApps || c.Logs)
}

// endSnooze removes a snooze that is over, or that was for a lower severity.
func (f *Finding) endSnooze(now time.Time) {
	s := f.Snooze
	if s == nil {
		return
	}
	if (s.Until != "" && !now.Before(parseTime(s.Until))) || sevRank(f.Severity) > sevRank(s.Severity) {
		f.Snooze = nil
	}
}

// ---- the AI ----

// activeFindings returns the findings of a pack that need attention, in the
// order of their IDs. The caller holds st.mu.
func (st *insightsState) activeFindings(pack string) []Finding {
	var out []Finding
	for _, f := range st.Findings {
		if f.Pack == pack && f.active() {
			out = append(out, *f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// fingerprint identifies the input of an analysis. It leaves out the texts
// with counts and times, because they change at each run. The order of the
// objects can follow their use of CPU, so it does not count.
func fingerprint(ps PackSettings, production bool, findings []Finding) string {
	h := sha256.New()
	fmt.Fprintf(h, "%q %q %v\n", ps.Model, ps.Instructions, production)
	for _, f := range findings {
		fmt.Fprintf(h, "%s %s %d\n", f.ID, f.Severity, f.Count)
		var objects []string
		for _, o := range f.Objects {
			objects = append(objects, fmt.Sprintf(" %q %q %q\n", o.Key, o.Namespace, o.Name))
		}
		slices.Sort(objects)
		for _, o := range objects {
			_, _ = io.WriteString(h, o)
		}
	}
	return hex.EncodeToString(h.Sum(nil)[:12])
}

// usagePause tells why the loop must not use the AI now.
func usagePause(u AIUsage, limit int, now time.Time) string {
	if !u.Known || limit <= 0 {
		return ""
	}
	check := func(used float64, reset, name string) string {
		r := parseTime(reset)
		if used*100 < float64(limit) || (!r.IsZero() && now.After(r)) {
			return ""
		}
		text := fmt.Sprintf("The loop does not call the AI now: %.0f%% of the %s limit of your plan is used.", used*100, name)
		if !r.IsZero() {
			text += " It continues after " + r.Local().Format("Mon 15:04") + "."
		}
		return text
	}
	if s := check(u.FiveHour, u.FiveHourReset, "5-hour"); s != "" {
		return s
	}
	return check(u.Week, u.WeekReset, "weekly")
}

// maybeAnalyze asks the AI about a pack if the findings changed.
func (e *insightsEngine) maybeAnalyze(st *insightsState, pack string, set InsightsSettings) {
	now := e.now()
	st.mu.Lock()
	defer st.mu.Unlock()
	ai, l := st.ai[pack], st.Packs[pack]
	ps := set.pack(st.name, pack)
	if !aiPack(set, st.name, pack) || ai.cancel != nil || st.running || l.LastRun == "" {
		return
	}
	st.dropUnwatched(set.Clusters[st.name].Watch)
	force := ai.force
	ai.force = false
	findings := st.activeFindings(pack)
	if len(findings) == 0 {
		// Nothing is wrong, so there is nothing to explain.
		if l.Analysis != nil || ai.err != "" {
			l.Analysis, ai.err = nil, ""
			e.save(st)
			go e.send(st)
		}
		return
	}
	production := e.a.settings.Get().Contexts[st.name].Production
	fp := fingerprint(ps, production, findings)
	if l.Analysis != nil && l.Analysis.Fingerprint == fp {
		return
	}
	if !force {
		wait := aiMinGap
		if ai.err != "" {
			wait = aiRetryAfter
		}
		if !ai.last.IsZero() && now.Sub(ai.last) < wait {
			return
		}
		if usagePause(e.usage(), set.PauseAt, now) != "" {
			return
		}
	}
	req := analysisRequest{Pack: pack, Model: ps.Model, Instructions: ps.Instructions, Production: production, Findings: findings}
	if st.Stats != nil {
		req.Stats = *st.Stats
	}
	ctx, cancel := context.WithCancel(e.ctx)
	ai.cancel, ai.last, ai.err = cancel, now, ""
	go func() {
		e.send(st)
		res, err := e.analyze(ctx, req)
		stopped := ctx.Err() != nil
		cancel()
		st.mu.Lock()
		ai.cancel = nil
		switch {
		case stopped:
			// The user turned the AI off, or the app stops.
			ai.last = time.Time{}
		case err != nil:
			ai.err = err.Error()
		default:
			res.Fingerprint = fp
			st.Packs[pack].Analysis = res
			e.save(st)
		}
		st.mu.Unlock()
		e.send(st)
	}()
}

// stopAI stops the calls that the user does not permit any more.
func (e *insightsEngine) stopAI(set InsightsSettings) {
	for _, st := range e.all() {
		st.mu.Lock()
		for p, ai := range st.ai {
			if aiPack(set, st.name, p) {
				continue
			}
			if ai.cancel != nil {
				ai.cancel()
			}
			ai.err = ""
		}
		st.mu.Unlock()
	}
}

func (e *insightsEngine) all() []*insightsState {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]*insightsState, 0, len(e.states))
	for _, st := range e.states {
		out = append(out, st)
	}
	return out
}

// ---- the report ----

func (e *insightsEngine) report(st *insightsState) *InsightsReport {
	set := e.a.settings.Get()
	in := set.Insights
	now := e.now()
	usage := e.usage()
	watch := in.Clusters[st.name].Watch
	st.mu.Lock()
	defer st.mu.Unlock()
	st.dropUnwatched(watch)
	r := &InsightsReport{
		Context: st.name, Running: st.running, Findings: []Finding{}, Stats: st.Stats,
		AI: in.Enabled && in.Clusters[st.name].AI, Usage: usage,
	}
	switch {
	case !in.Enabled:
		r.Paused = "Insights are off."
	case st.authError != "":
		r.Paused = st.authError + ". The checks stopped, because a new try can open a login. Run them again when you are signed in."
	case st.background:
		r.Paused = "The auth plugin of this cluster can open a browser, so the checks run only while you look at the cluster."
	}
	if r.AI {
		r.AIPaused = usagePause(usage, in.PauseAt, now)
	}
	on := map[string]bool{}
	for _, p := range packOrder {
		ps, l, ai := in.pack(st.name, p), st.Packs[p], st.ai[p]
		setup := p == packApps && ps.Enabled && len(watch) == 0
		if setup {
			ps.Enabled = false
		}
		on[p] = ps.Enabled
		pr := PackReport{
			Setup: setup,
			Pack:  p, Enabled: ps.Enabled, IntervalMin: ps.IntervalMin, Model: ps.Model,
			LastRun: l.LastRun, Checks: l.Checks, Skipped: l.Skipped, Error: l.Error,
		}
		if last := parseTime(l.LastRun); ps.Enabled && r.Paused == "" && !last.IsZero() {
			next := last.Add(time.Duration(ps.IntervalMin) * time.Minute)
			if try := parseTime(l.NextTry); try.After(next) {
				next = try
			}
			pr.NextRun = rfc3339(next)
		}
		if aiPack(in, st.name, p) && ps.Enabled {
			pr.Analysis, pr.AIRunning, pr.AIError = l.Analysis, ai.cancel != nil, ai.err
			if l.Analysis != nil {
				pr.Stale = l.Analysis.Fingerprint != fingerprint(ps, set.Contexts[st.name].Production, st.activeFindings(p))
			}
		}
		r.Packs = append(r.Packs, pr)
	}
	seen := parseTime(st.SeenAt)
	for _, f := range st.Findings {
		if !on[f.Pack] {
			continue
		}
		c := *f
		c.New = !seen.IsZero() && f.ResolvedAt == "" && parseTime(f.FirstSeen).After(seen)
		r.Findings = append(r.Findings, c)
	}
	sort.Slice(r.Findings, func(i, j int) bool {
		a, b := &r.Findings[i], &r.Findings[j]
		if x, y := sevRank(a.Severity), sevRank(b.Severity); x != y {
			return x > y
		}
		return a.ID < b.ID
	})
	return r
}

func (e *insightsEngine) send(st *insightsState) {
	st.sendMu.Lock()
	defer st.sendMu.Unlock()
	if e.ctx.Err() == nil {
		e.a.emit("insights", e.report(st))
	}
}

// settingsChanged sends the reports again and starts the work that the new
// settings ask for.
func (e *insightsEngine) settingsChanged() {
	for _, st := range e.all() {
		e.send(st)
	}
	e.kick()
}

// alert shows one notification for all new critical findings of a run.
func (e *insightsEngine) alert(name string, found []Finding) {
	title := name
	if alias := e.a.settings.Get().Contexts[name].Alias; alias != "" {
		title = alias
	}
	body := found[0].Title
	if n := len(found) - 1; n == 1 {
		body += ", and 1 more critical finding"
	} else if n > 1 {
		body += fmt.Sprintf(", and %d more critical findings", n)
	}
	e.notify(name, title, body)
}

// opensBrowser tells if an auth plugin can open a login page in the
// browser when its token expires. Such a page must not come up while the
// user works in another cluster or in another app.
func opensBrowser(x *clientcmdapi.ExecConfig) bool {
	if x == nil {
		return false
	}
	args := strings.ToLower(strings.Join(x.Args, " "))
	switch cmd := strings.ToLower(filepath.Base(x.Command)); {
	case strings.HasPrefix(cmd, "kubelogin"):
		// The plugin of Azure has the same name. These modes of it never ask
		// the user.
		for _, quiet := range []string{"azurecli", "msi", "spn", "workloadidentity", "azd"} {
			if strings.Contains(args, quiet) {
				return false
			}
		}
		return true
	case strings.Contains(cmd, "oidc") || strings.Contains(args, "oidc-login"):
		return true
	case cmd == "tsh" || cmd == "pinniped" || cmd == "tanzu" || cmd == "gangway":
		return true
	}
	return false
}

// ---- the methods for the frontend ----

// GetInsights returns the findings of a cluster and the state of the loop.
func (a *App) GetInsights(ctxName string) (*InsightsReport, error) {
	return a.insights.report(a.insights.state(ctxName)), nil
}

// RunInsights runs the checks now. An empty pack means all packs that are
// on. The result comes as an "insights" event.
func (a *App) RunInsights(ctxName, pack string) error {
	cl, err := a.cluster(ctxName)
	if err != nil {
		return err
	}
	set := a.settings.Get().Insights
	if !set.Enabled {
		return errors.New("insights are off, turn them on in the settings")
	}
	var packs []string
	for _, p := range packOrder {
		if p == packApps && len(set.Clusters[ctxName].Watch) == 0 {
			continue
		}
		if (pack == "" || pack == p) && set.pack(ctxName, p).Enabled {
			packs = append(packs, p)
		}
	}
	if len(packs) == 0 {
		return errors.New("no checks are on for this cluster")
	}
	e := a.insights
	st := e.state(ctxName)
	st.mu.Lock()
	if st.conn != cl {
		st.conn, st.connAt = cl, e.now()
	}
	st.authError = ""
	if st.running {
		for _, p := range packs {
			st.again[p] = true
		}
		st.mu.Unlock()
		return nil
	}
	st.running = true
	st.mu.Unlock()
	go e.check(cl, st, packs, true)
	return nil
}

// changeFinding changes one finding, saves the history and sends the report.
func (e *insightsEngine) changeFinding(ctxName, id string, change func(f *Finding)) error {
	st := e.state(ctxName)
	st.mu.Lock()
	f := st.Findings[id]
	if f == nil {
		st.mu.Unlock()
		return errors.New("this finding does not exist any more")
	}
	change(f)
	e.save(st)
	st.mu.Unlock()
	e.send(st)
	e.kick()
	return nil
}

// SnoozeFinding hides a finding for some days. With 0 days the user accepts
// the risk, and the finding comes back only if it gets worse.
func (a *App) SnoozeFinding(ctxName, id string, days int, reason string) error {
	reason = strings.TrimSpace(reason)
	if days < 0 || days > 3650 {
		return errors.New("the number of days is not correct")
	}
	if days == 0 && reason == "" {
		return errors.New("write a reason, so that you know later why you accepted this")
	}
	now := a.insights.now()
	return a.insights.changeFinding(ctxName, id, func(f *Finding) {
		f.Snooze = &Snooze{Reason: reason, Severity: f.Severity, At: rfc3339(now)}
		if days > 0 {
			f.Snooze.Until = rfc3339(now.AddDate(0, 0, days))
		}
	})
}

// UnsnoozeFinding shows a finding again.
func (a *App) UnsnoozeFinding(ctxName, id string) error {
	return a.insights.changeFinding(ctxName, id, func(f *Finding) { f.Snooze = nil })
}

// InsightsSeen tells that the user looked at the page. The findings of now
// are not new at the next visit.
func (a *App) InsightsSeen(ctxName string) {
	e := a.insights
	st := e.state(ctxName)
	st.mu.Lock()
	st.SeenAt = rfc3339(e.now())
	e.save(st)
	st.mu.Unlock()
	e.send(st)
}

// InsightsFocus tells which cluster the user looks at. Empty: none.
func (a *App) InsightsFocus(ctxName string) {
	e := a.insights
	e.mu.Lock()
	e.focus = ctxName
	e.mu.Unlock()
	e.kick()
}
