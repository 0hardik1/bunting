package main

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

type gotLine struct {
	text string
	cut  bool
}

func collectLines(t *testing.T, in string, max int) []gotLine {
	t.Helper()
	var out []gotLine
	if err := readLines(strings.NewReader(in), max, func(line string, cut bool) {
		out = append(out, gotLine{line, cut})
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestReadLines(t *testing.T) {
	got := collectLines(t, "one\ntwo\r\n\nlast without newline", 100)
	want := []gotLine{{"one", false}, {"two", false}, {"", false}, {"last without newline", false}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestReadLinesCutsLongLines(t *testing.T) {
	const max = 100_000
	// Longer than the read buffer and than the limit, with characters of
	// more than one byte around the limit.
	long := strings.Repeat("a", max-1) + strings.Repeat("é", 150_000)
	exact := strings.Repeat("b", max)
	got := collectLines(t, long+"\n"+exact+"\nshort\n", max)
	if len(got) != 3 {
		t.Fatalf("got %d lines, want 3", len(got))
	}
	if !got[0].cut || len(got[0].text) > max || len(got[0].text) < max-4 {
		t.Errorf("long line: cut=%v len=%d", got[0].cut, len(got[0].text))
	}
	if !utf8.ValidString(got[0].text) {
		t.Error("the cut must be at a character boundary")
	}
	if got[1].cut || got[1].text != exact {
		t.Errorf("a line of exactly the limit must stay complete: cut=%v len=%d", got[1].cut, len(got[1].text))
	}
	if got[2] != (gotLine{"short", false}) {
		t.Errorf("the line after a long line: %+v", got[2])
	}
}

func TestLogQueueDropsOldestLines(t *testing.T) {
	q := newLogQueue(5000, 1<<30)
	for i := 0; i < 12_000; i++ {
		q.push(LogLine{T: fmt.Sprint(i)})
	}
	var all []LogLine
	skipped := 0
	for {
		lines, s, empty := q.take(1000, 1<<30)
		all = append(all, lines...)
		skipped += s
		if empty {
			break
		}
	}
	if len(all)+skipped != 12_000 {
		t.Fatalf("%d lines and %d skipped, want 12000 together", len(all), skipped)
	}
	if len(all) < 4000 || len(all) > 5000 {
		t.Fatalf("kept %d lines, want about 5000", len(all))
	}
	// The newest lines stay, in order.
	for i, l := range all {
		if want := fmt.Sprint(12_000 - len(all) + i); l.T != want {
			t.Fatalf("line %d is %q, want %q", i, l.T, want)
		}
	}
}

func TestLogQueueLimitsBytes(t *testing.T) {
	q := newLogQueue(1000, 100)
	for i := 0; i < 50; i++ {
		q.push(LogLine{T: strings.Repeat("x", 10)})
	}
	lines, skipped, empty := q.take(1000, 1<<30)
	if len(lines) != 10 || skipped != 40 || !empty {
		t.Fatalf("lines=%d skipped=%d empty=%v", len(lines), skipped, empty)
	}
	// One line that is larger than the limit still goes through.
	q.push(LogLine{T: strings.Repeat("y", 500)})
	lines, _, _ = q.take(1000, 50)
	if len(lines) != 1 {
		t.Fatalf("a large line must pass, got %d lines", len(lines))
	}
}

func TestLogQueueBatches(t *testing.T) {
	q := newLogQueue(1000, 1<<30)
	for i := 0; i < 10; i++ {
		q.push(LogLine{T: strings.Repeat("x", 10)})
	}
	if lines, _, empty := q.take(3, 1<<30); len(lines) != 3 || empty {
		t.Fatalf("line limit: %d lines, empty=%v", len(lines), empty)
	}
	if lines, _, empty := q.take(100, 25); len(lines) != 3 || empty {
		t.Fatalf("byte limit: %d lines, empty=%v", len(lines), empty)
	}
	if lines, _, empty := q.take(100, 1<<30); len(lines) != 4 || !empty {
		t.Fatalf("rest: %d lines, empty=%v", len(lines), empty)
	}
}

// All lines arrive in order, then the end notice, then Completed.
func TestStartLogsSendsLinesThenEnd(t *testing.T) {
	const n = 9000
	a, events := fakeCluster(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/namespaces/shop/pods/web/log" {
			http.NotFound(w, r)
			return
		}
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "2026-12-09T10:00:00.000000000Z line %d\n", i)
		}
		fmt.Fprint(w, b.String())
	}))
	id, err := a.StartLogs(LogRequest{Context: "test", Namespace: "shop", Pod: "web", Containers: []string{"web"}, TailLines: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer a.StopLogs(id)
	next := 0
	ended := false
	for {
		var e LogEvent
		select {
		case v := <-events:
			e = v.(LogEvent)
		case <-time.After(5 * time.Second):
			t.Fatalf("the stream stopped after %d lines", next)
		}
		if len(e.Lines) > logBatchLines {
			t.Fatalf("a batch of %d lines", len(e.Lines))
		}
		for _, l := range e.Lines {
			if ended {
				t.Fatal("a line arrived after the end notice")
			}
			if want := fmt.Sprintf("2026-12-09T10:00:00.000000000Z line %d", next); l.T != want || l.C != "web" {
				t.Fatalf("got %q, want %q", l.T, want)
			}
			next++
		}
		if e.Ended != "" {
			if e.Ended != "web" || e.Error != "" {
				t.Fatalf("end notice: %+v", e)
			}
			ended = true
		}
		if e.Completed {
			break
		}
	}
	if next != n || !ended {
		t.Fatalf("got %d lines, ended=%v", next, ended)
	}
}

func TestStartLogsReportsError(t *testing.T) {
	a, events := fakeCluster(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"BadRequest","code":400,"message":"container \"web\" in pod \"web\" is waiting to start: ContainerCreating"}`)
	}))
	id, err := a.StartLogs(LogRequest{Context: "test", Namespace: "shop", Pod: "web", Containers: []string{"web"}})
	if err != nil {
		t.Fatal(err)
	}
	defer a.StopLogs(id)
	var msg string
	for {
		select {
		case v := <-events:
			e := v.(LogEvent)
			if e.Ended != "" {
				msg = e.Error
			}
			if e.Completed {
				if !strings.Contains(msg, "ContainerCreating") {
					t.Fatalf("error text: %q", msg)
				}
				return
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no end of the stream")
		}
	}
}

func mergedTexts(q *logQueue) []string {
	lines, _, _ := q.take(1<<20, 1<<30)
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = l.P + ":" + l.T
	}
	return out
}

func stamp(sec int, text string) string {
	return fmt.Sprintf("2026-12-09T10:00:%02d.000000000Z %s", sec, text)
}

// The old lines of two sources are from the same period. They go out in
// the sequence of their timestamps, after both sources sent them.
func TestLogMergerSortsFirstLines(t *testing.T) {
	t0 := time.Unix(1000, 0)
	m := newLogMerger(t0, 1000, 1<<30)
	q := newLogQueue(1000, 1<<30)
	a, b := m.source(true), m.source(true)
	at := t0.Add(20 * time.Millisecond)
	a.connect(at)
	for _, sec := range []int{1, 3, 5} {
		a.push(LogLine{P: "a", T: stamp(sec, "x")}, at)
	}
	// b did not answer yet.
	if m.release(at, q) || len(mergedTexts(q)) != 0 {
		t.Fatal("the lines of a must wait for b")
	}
	at = t0.Add(60 * time.Millisecond)
	b.connect(at)
	for _, sec := range []int{2, 3} {
		b.push(LogLine{P: "b", T: stamp(sec, "y")}, at)
	}
	// b sent lines a moment ago, and they are older than those of a: more
	// old lines can come.
	if m.release(at.Add(mergeIdle/2), q) {
		t.Fatal("the lines must wait while b sends")
	}
	if !m.release(at.Add(mergeIdle), q) {
		t.Fatal("the lines must go out when all sources are idle")
	}
	// Lines with the same timestamp stay in the sequence of arrival.
	want := []string{"a:" + stamp(1, "x"), "b:" + stamp(2, "y"), "a:" + stamp(3, "x"), "b:" + stamp(3, "y"), "a:" + stamp(5, "x")}
	if got := mergedTexts(q); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
	// After the first lines, no line waits.
	late := at.Add(time.Second)
	b.push(LogLine{P: "b", T: stamp(9, "y")}, late)
	a.push(LogLine{P: "a", T: stamp(8, "x")}, late)
	if !m.release(late, q) {
		t.Fatal("a line waited after the first lines went out")
	}
	want = []string{"a:" + stamp(8, "x"), "b:" + stamp(9, "y")}
	if got := mergedTexts(q); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

// A container with no lines does not answer. The lines of the other
// sources wait for it only a short time.
func TestLogMergerDoesNotWaitForSilentSource(t *testing.T) {
	t0 := time.Unix(1000, 0)
	m := newLogMerger(t0, 1000, 1<<30)
	q := newLogQueue(1000, 1<<30)
	a := m.source(true)
	m.source(true) // never answers
	a.connect(t0.Add(40 * time.Millisecond))
	a.push(LogLine{P: "a", T: stamp(1, "x")}, t0.Add(40*time.Millisecond))
	if m.release(t0.Add(mergeConnectMin-time.Millisecond), q) {
		t.Fatal("the line must wait for the source that did not answer")
	}
	if !m.release(t0.Add(mergeConnectMin), q) || len(mergedTexts(q)) != 1 {
		t.Fatal("the line must go out after the wait")
	}

	// With a slow API server, the wait is longer, but it has a limit.
	m = newLogMerger(t0, 1000, 1<<30)
	a = m.source(true)
	m.source(true)
	a.connect(t0.Add(time.Second))
	a.push(LogLine{P: "a", T: stamp(1, "x")}, t0.Add(time.Second))
	if m.release(t0.Add(mergeConnectMax-time.Millisecond), q) {
		t.Fatal("the line must wait")
	}
	if !m.release(t0.Add(mergeConnectMax), q) {
		t.Fatal("the wait for a source has a limit")
	}

	// A source that sends old lines without a stop cannot hold the lines
	// for ever.
	m = newLogMerger(t0, 1000, 1<<30)
	a, b := m.source(true), m.source(true)
	a.connect(t0)
	b.connect(t0)
	b.push(LogLine{P: "b", T: stamp(30, "y")}, t0)
	for at := t0; at.Before(t0.Add(mergeHoldMax)); at = at.Add(mergeIdle / 2) {
		a.push(LogLine{P: "a", T: stamp(1, "x")}, at)
		if m.release(at, q) {
			t.Fatalf("the lines went out after %v, while a source sends old lines", at.Sub(t0))
		}
	}
	if !m.release(t0.Add(mergeHoldMax), q) {
		t.Fatal("the first lines waited longer than the limit")
	}
}

// Containers that write lines all the time are never idle. Their lines go
// out when the last line of each is from the same moment: no source has
// old lines then.
func TestLogMergerDoesNotWaitForBusySources(t *testing.T) {
	t0 := time.Unix(1000, 0)
	m := newLogMerger(t0, 1000, 1<<30)
	q := newLogQueue(1000, 1<<30)
	a, b := m.source(true), m.source(true)
	a.connect(t0)
	b.connect(t0)
	// a sent all its old lines. b did not: its last line is 20 s older.
	a.push(LogLine{P: "a", T: stamp(30, "x")}, t0)
	b.push(LogLine{P: "b", T: stamp(10, "y")}, t0)
	if m.release(t0, q) {
		t.Fatal("the lines must wait for the old lines of b")
	}
	// The last line of b is 0.5 s older than that of a.
	b.push(LogLine{P: "b", T: "2026-12-09T10:00:29.500000000Z y"}, t0.Add(10*time.Millisecond))
	if !m.release(t0.Add(10*time.Millisecond), q) {
		t.Fatal("the lines waited, but no source has old lines")
	}
	want := []string{"b:" + stamp(10, "y"), "b:2026-12-09T10:00:29.500000000Z y", "a:" + stamp(30, "x")}
	if got := mergedTexts(q); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

func TestLogMergerEdges(t *testing.T) {
	t0 := time.Unix(1000, 0)
	q := newLogQueue(1000, 1<<30)

	// A source that ended or failed holds nothing.
	m := newLogMerger(t0, 1000, 1<<30)
	a, b := m.source(true), m.source(true)
	a.connect(t0)
	a.push(LogLine{P: "a", T: stamp(1, "x")}, t0)
	a.end()
	b.end()
	if !m.release(t0, q) || len(mergedTexts(q)) != 1 {
		t.Fatal("the lines must go out when all sources ended")
	}

	// A source that comes later does not hold the lines of the others, and
	// a line with no timestamp stays after the line before it.
	c := m.source(false)
	at := t0.Add(time.Second)
	c.connect(at)
	c.push(LogLine{P: "c", T: stamp(7, "z")}, at)
	c.push(LogLine{P: "c", T: "no timestamp here"}, at)
	c.push(LogLine{P: "c", T: stamp(6, "the clock went back")}, at)
	d := m.source(false)
	d.connect(at)
	d.push(LogLine{P: "d", T: stamp(6, "w")}, at)
	if !m.release(at, q) {
		t.Fatal("a later source held the lines")
	}
	want := []string{"d:" + stamp(6, "w"), "c:" + stamp(7, "z"), "c:no timestamp here", "c:" + stamp(6, "the clock went back")}
	if got := mergedTexts(q); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}

	// The lines that wait have a limit.
	m = newLogMerger(t0, 10, 1<<30)
	a = m.source(true)
	m.source(true)
	a.connect(t0)
	for i := 0; i < 9; i++ {
		a.push(LogLine{P: "a", T: stamp(i, "x")}, t0)
	}
	if m.release(t0, q) {
		t.Fatal("the lines must wait")
	}
	a.push(LogLine{P: "a", T: stamp(9, "x")}, t0)
	if !m.release(t0, q) || len(mergedTexts(q)) != 10 {
		t.Fatal("the lines must go out when the merger is full")
	}
	m = newLogMerger(t0, 1000, 50)
	a = m.source(true)
	m.source(true)
	a.connect(t0)
	a.push(LogLine{P: "a", T: stamp(1, strings.Repeat("x", 60))}, t0)
	if !m.release(t0, q) {
		t.Fatal("the bytes that wait have a limit")
	}
}

func TestLogTime(t *testing.T) {
	for line, want := range map[string]int64{
		"2026-12-09T10:00:01.000000002Z text":      time.Date(2026, 12, 9, 10, 0, 1, 2, time.UTC).UnixNano(),
		"2026-12-09T12:00:01.5+02:00 text":         time.Date(2026, 12, 9, 10, 0, 1, 500_000_000, time.UTC).UnixNano(),
		"2026-12-09T10:00:01Z":                     time.Date(2026, 12, 9, 10, 0, 1, 0, time.UTC).UnixNano(),
		"2026-12-09T10:00:01.000000000+02:00 text": time.Date(2026, 12, 9, 8, 0, 1, 0, time.UTC).UnixNano(),
	} {
		if got, ok := logTime(line); !ok || got != want {
			t.Errorf("%q: got %d %v, want %d", line, got, ok, want)
		}
	}
	for _, line := range []string{"", "plain text", "unable to retrieve container logs for containerd://abc", "2026-12-09 10:00:01 text"} {
		if _, ok := logTime(line); ok {
			t.Errorf("%q has no kubelet timestamp", line)
		}
	}
}

// logServer serves the logs of pods. Each pod has lines that it sends at
// once, and it can then stay open as a followed log does.
type logServer struct {
	mu    sync.Mutex
	lines map[string][]string
	// The pods whose log stays open after the lines.
	follow map[string]bool
	stop   chan struct{}
	// The sinceTime of the last request.
	since string
}

func (s *logServer) set(key string, lines ...string) {
	s.mu.Lock()
	s.lines[key] = lines
	s.mu.Unlock()
}

func (s *logServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const prefix, suffix = "/api/v1/namespaces/shop/pods/", "/log"
	if !strings.HasPrefix(r.URL.Path, prefix) || !strings.HasSuffix(r.URL.Path, suffix) {
		http.NotFound(w, r)
		return
	}
	pod := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, prefix), suffix)
	s.mu.Lock()
	lines, ok := s.lines[pod+"/"+r.URL.Query().Get("container")]
	s.since = r.URL.Query().Get("sinceTime")
	s.mu.Unlock()
	if !ok {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprintf(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404,"message":"pods %q not found"}`, pod)
		return
	}
	if tail := r.URL.Query().Get("tailLines"); tail != "" {
		var n int
		fmt.Sscan(tail, &n)
		if n < len(lines) {
			lines = lines[len(lines)-n:]
		}
	}
	fmt.Fprint(w, strings.Join(lines, "\n")+"\n")
	w.(http.Flusher).Flush()
	if s.follow[pod] {
		select {
		case <-s.stop:
		case <-r.Context().Done():
		}
	}
}

func nextLogs(t *testing.T, events chan any) LogEvent {
	t.Helper()
	select {
	case e := <-events:
		return e.(LogEvent)
	case <-time.After(5 * time.Second):
		t.Fatal("no log event")
		return LogEvent{}
	}
}

// The logs of the pods of a workload: one stream of all pods in the
// sequence of time, which stays open while pods come and go.
func TestStartLogsOfManyPods(t *testing.T) {
	srv := &logServer{
		lines: map[string][]string{
			"web-1/app":  {stamp(1, "a1"), stamp(4, "a4"), stamp(5, "a5")},
			"web-2/app":  {stamp(2, "b2"), stamp(3, "b3"), stamp(6, "b6")},
			"web-2/side": {stamp(0, "s0"), stamp(7, "s7")},
			"web-3/app":  {stamp(8, "c8"), stamp(9, "c9"), stamp(10, "c10")},
		},
		follow: map[string]bool{"web-1": true, "web-2": true},
		stop:   make(chan struct{}),
	}
	a, events := fakeCluster(t, srv)
	id, err := a.StartLogs(LogRequest{
		Context: "test", Namespace: "shop", Open: true, Follow: true, TailLines: 2,
		Sources: []LogSource{
			{Pod: "web-1", Container: "app", Key: "k1"},
			{Pod: "web-2", Container: "app", Key: "k2"},
			{Pod: "web-2", Container: "side", Key: "k3"},
			{Pod: "gone", Container: "app", Key: "k4"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	var ended []LogEvent
	read := func(lines, ends int) {
		t.Helper()
		got, ended = nil, nil
		for len(got) < lines || len(ended) < ends {
			e := nextLogs(t, events)
			if e.Completed {
				t.Fatal("an open stream must not complete")
			}
			for _, l := range e.Lines {
				got = append(got, l.P+"/"+l.C+" "+l.T)
			}
			if e.Ended != "" {
				ended = append(ended, e)
			}
		}
	}
	// The last 2 lines of each container, in the sequence of time.
	read(6, 1)
	want := []string{
		"web-2/side " + stamp(0, "s0"), "web-2/app " + stamp(3, "b3"), "web-1/app " + stamp(4, "a4"),
		"web-1/app " + stamp(5, "a5"), "web-2/app " + stamp(6, "b6"), "web-2/side " + stamp(7, "s7"),
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
	// The pod that does not exist gives an end notice with the error.
	if e := ended[0]; e.Pod != "gone" || e.Source != "k4" || e.Ended != "app" || !strings.Contains(e.Error, "Not found") {
		t.Fatalf("end notice: %+v", e)
	}

	// A new pod: all its lines come, and its log ends.
	a.AddLogs(id, []LogSource{{Pod: "web-3", Container: "app", Key: "k5", All: true}})
	read(3, 1)
	want = []string{"web-3/app " + stamp(8, "c8"), "web-3/app " + stamp(9, "c9"), "web-3/app " + stamp(10, "c10")}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
	if e := ended[0]; e.Pod != "web-3" || e.Source != "k5" || e.Error != "" {
		t.Fatalf("end notice: %+v", e)
	}

	// All other logs end. The stream stays open and takes a new source.
	close(srv.stop)
	read(0, 3)
	a.AddLogs(id, []LogSource{{Pod: "web-3", Container: "app", Key: "k6"}})
	read(2, 1)
	if ended[0].Source != "k6" {
		t.Fatalf("end notice: %+v", ended[0])
	}

	a.StopLogs(id)
	if n := a.ActiveStreams(); n != 0 {
		t.Fatalf("%d streams after the stop", n)
	}
	// A stream that was stopped takes no sources.
	a.AddLogs(id, []LogSource{{Pod: "web-3", Container: "app", Key: "k7"}})
	select {
	case e := <-events:
		t.Fatalf("an event after the stop: %+v", e)
	case <-time.After(200 * time.Millisecond):
	}
}

// The connection of a reader broke while its container ran. A resume
// gives the lines after the last line, and each line only one time.
func TestAddLogsResumesAfterLastLine(t *testing.T) {
	const half = "2026-12-09T10:00:05.500000000Z a5.5"
	srv := &logServer{lines: map[string][]string{"web-1/app": {stamp(1, "a1"), stamp(5, "a5"), half}}}
	a, events := fakeCluster(t, srv)
	id, err := a.StartLogs(LogRequest{
		Context: "test", Namespace: "shop", Open: true, Follow: true, TailLines: 2,
		Sources: []LogSource{{Pod: "web-1", Container: "app", Key: "k1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer a.StopLogs(id)
	read := func(ends int) (got []string) {
		t.Helper()
		for ends > 0 {
			e := nextLogs(t, events)
			for _, l := range e.Lines {
				got = append(got, l.T)
			}
			if e.Ended != "" {
				ends--
			}
		}
		return got
	}
	if got, want := read(1), []string{stamp(5, "a5"), half}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
	// The log has new lines. The API server sends all lines of the second
	// of sinceTime, also those from before the last line.
	srv.set("web-1/app", stamp(1, "a1"), stamp(5, "a5"), half, stamp(6, "a6"), stamp(7, "a7"))
	a.AddLogs(id, []LogSource{{Pod: "web-1", Container: "app", Key: "k1", Resume: true}})
	if got, want := read(1), []string{stamp(6, "a6"), stamp(7, "a7")}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
	srv.mu.Lock()
	since := srv.since
	srv.mu.Unlock()
	if since != "2026-12-09T10:00:05Z" {
		t.Fatalf("sinceTime is %q", since)
	}
	// A resume with no new lines gives nothing, and the next one continues
	// from the same line.
	a.AddLogs(id, []LogSource{{Pod: "web-1", Container: "app", Key: "k1", Resume: true}})
	if got := read(1); len(got) != 0 {
		t.Fatalf("got %v, want no lines", got)
	}
	srv.set("web-1/app", stamp(7, "a7"), stamp(8, "a8"))
	a.AddLogs(id, []LogSource{{Pod: "web-1", Container: "app", Key: "k1", Resume: true}})
	if got, want := read(1), []string{stamp(8, "a8")}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
	// A container that had no reader: a resume is a usual start.
	srv.set("web-2/app", stamp(1, "b1"), stamp(2, "b2"), stamp(3, "b3"))
	a.AddLogs(id, []LogSource{{Pod: "web-2", Container: "app", Key: "k2", Resume: true}})
	if got, want := read(1), []string{stamp(2, "b2"), stamp(3, "b3")}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

// A workload with no pods: the stream starts and waits for sources.
func TestStartLogsWithNoSources(t *testing.T) {
	srv := &logServer{lines: map[string][]string{"web-1/app": {stamp(1, "a1")}}}
	a, events := fakeCluster(t, srv)
	id, err := a.StartLogs(LogRequest{Context: "test", Namespace: "shop", Open: true, Follow: true})
	if err != nil {
		t.Fatal(err)
	}
	defer a.StopLogs(id)
	select {
	case e := <-events:
		t.Fatalf("an event from a stream with no sources: %+v", e)
	case <-time.After(300 * time.Millisecond):
	}
	a.AddLogs(id, []LogSource{{Pod: "web-1", Container: "app", Key: "k1"}})
	if e := nextLogs(t, events); len(e.Lines) != 1 || e.Lines[0].P != "web-1" {
		t.Fatalf("got %+v", e)
	}
	// A stream of one pod is not open: it takes no more sources.
	one, err := a.StartLogs(LogRequest{Context: "test", Namespace: "shop", Pod: "web-1", Containers: []string{"app"}})
	if err != nil {
		t.Fatal(err)
	}
	defer a.StopLogs(one)
	a.AddLogs(one, []LogSource{{Pod: "web-1", Container: "app", Key: "k2"}})
	lines := 0
	for {
		e := nextLogs(t, events)
		if e.ID != one {
			continue
		}
		lines += len(e.Lines)
		if e.Completed {
			break
		}
	}
	if lines != 1 {
		t.Fatalf("%d lines, want 1", lines)
	}
}

// All containers of one pod: the lines are in the sequence of time, they
// have no pod name, and the stream completes.
func TestStartLogsMergesContainersOfOnePod(t *testing.T) {
	srv := &logServer{lines: map[string][]string{
		"web/app":  {stamp(1, "a1"), stamp(3, "a3")},
		"web/side": {stamp(2, "s2"), stamp(4, "s4")},
	}}
	a, events := fakeCluster(t, srv)
	id, err := a.StartLogs(LogRequest{Context: "test", Namespace: "shop", Pod: "web", Containers: []string{"app", "side"}})
	if err != nil {
		t.Fatal(err)
	}
	defer a.StopLogs(id)
	var got []string
	ended := 0
	for {
		e := nextLogs(t, events)
		for _, l := range e.Lines {
			if ended > 0 {
				t.Fatal("a line arrived after an end notice")
			}
			got = append(got, l.P+"/"+l.C+" "+l.T)
		}
		if e.Ended != "" {
			if e.Pod != "" || e.Source != "" {
				t.Fatalf("end notice: %+v", e)
			}
			ended++
		}
		if e.Completed {
			break
		}
	}
	want := []string{"/app " + stamp(1, "a1"), "/side " + stamp(2, "s2"), "/app " + stamp(3, "a3"), "/side " + stamp(4, "s4")}
	if fmt.Sprint(got) != fmt.Sprint(want) || ended != 2 {
		t.Fatalf("ended=%d got %v\nwant %v", ended, got, want)
	}
}
