package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// LogSource is one container of one pod, in a stream of many pods.
type LogSource struct {
	Pod       string `json:"pod"`
	Container string `json:"container"`
	// Key comes back in the end notice of the source. The frontend sets it.
	Key string `json:"key"`
	// All: read all lines of the container, and not only the last
	// TailLines. This is for a container that started after the stream.
	All bool `json:"all"`
	// Resume: the stream had a reader for this container, and the reader
	// stopped while the container ran (the connection broke). Read only the
	// lines after the last line that the stream got from the container.
	Resume bool `json:"resume"`
}

// LogRequest selects the logs of one pod (Pod and Containers), or of the
// containers of many pods (Sources).
type LogRequest struct {
	Context    string      `json:"context"`
	Namespace  string      `json:"namespace"`
	Pod        string      `json:"pod"`
	Containers []string    `json:"containers"`
	Sources    []LogSource `json:"sources"`
	// Open: the stream stays open when it has no readers, and AddLogs can
	// add readers to it. This is for the pods of a workload, which come and
	// go.
	Open      bool  `json:"open"`
	Previous  bool  `json:"previous"`
	TailLines int64 `json:"tailLines"`
	Follow    bool  `json:"follow"`
}

// LogLine is one line. C is the container name and T the text, which starts
// with the RFC 3339 timestamp from the kubelet. P is the pod name, in a
// stream of many pods. Cut tells that the line was longer than maxLineBytes
// and that T has only its start.
type LogLine struct {
	P   string `json:"p,omitempty"`
	C   string `json:"c"`
	T   string `json:"t"`
	Cut bool   `json:"cut,omitempty"`
}

// LogEvent is sent with the "logs" event name. Skipped is the number of
// lines that were dropped before Lines, because they arrived faster than
// the UI can show them. Ended is the container of a reader that stopped. In
// a stream of many pods, Pod and Source tell which reader it was.
type LogEvent struct {
	ID        string    `json:"id"`
	Lines     []LogLine `json:"lines,omitempty"`
	Skipped   int       `json:"skipped,omitempty"`
	Ended     string    `json:"ended,omitempty"`
	Pod       string    `json:"pod,omitempty"`
	Source    string    `json:"source,omitempty"`
	Error     string    `json:"error,omitempty"`
	Completed bool      `json:"completed,omitempty"`
}

// The limits of a log stream. A container can write lines much faster than
// a person can read them, and one line can be very long. The limits keep
// the memory of the app and the work of the UI bounded in all cases.
const (
	// logFlushInterval is the time between two "logs" events of a stream.
	logFlushInterval = 50 * time.Millisecond
	// One "logs" event has at most this number of lines and this size.
	logBatchLines = 4000
	logBatchBytes = 1 << 20
	// The lines that wait for the UI. The UI keeps logBacklogLines lines,
	// thus older lines can be dropped here with no loss for the user.
	logBacklogLines = 20000
	logBacklogBytes = 32 << 20
	// A longer line is cut. The limit is high so that a long JSON line
	// stays complete and the UI can still parse it.
	maxLineBytes = 1 << 20
)

// logQueue holds the lines of a stream until the next flush. When it is
// full, it drops the oldest lines and counts them.
type logQueue struct {
	mu       sync.Mutex
	lines    []LogLine // a ring: the oldest line is at head
	head     int
	n        int
	bytes    int
	skipped  int
	maxLines int
	maxBytes int
}

func newLogQueue(maxLines, maxBytes int) *logQueue {
	return &logQueue{lines: make([]LogLine, 1024), maxLines: maxLines, maxBytes: maxBytes}
}

func (q *logQueue) push(l LogLine) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.n == len(q.lines) {
		// Grow the ring up to maxLines.
		grown := make([]LogLine, min(len(q.lines)*2, q.maxLines))
		for i := 0; i < q.n; i++ {
			grown[i] = q.lines[(q.head+i)%len(q.lines)]
		}
		q.lines, q.head = grown, 0
	}
	q.lines[(q.head+q.n)%len(q.lines)] = l
	q.n++
	q.bytes += len(l.T)
	// Keep at least the newest line, however long it is.
	for q.n > 1 && (q.n >= q.maxLines || q.bytes > q.maxBytes) {
		q.pop()
		q.skipped++
	}
}

func (q *logQueue) pop() LogLine {
	l := q.lines[q.head]
	q.lines[q.head] = LogLine{}
	q.head = (q.head + 1) % len(q.lines)
	q.n--
	q.bytes -= len(l.T)
	return l
}

// take returns the next batch and the number of lines that were dropped
// before it. empty tells that no lines wait after this batch.
func (q *logQueue) take(maxLines, maxBytes int) (lines []LogLine, skipped int, empty bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	skipped, q.skipped = q.skipped, 0
	size := 0
	for q.n > 0 && len(lines) < maxLines && (size < maxBytes || len(lines) == 0) {
		l := q.pop()
		size += len(l.T)
		lines = append(lines, l)
	}
	return lines, skipped, q.n == 0
}

// readLines calls fn for each line of r. A line that is longer than max
// bytes is cut at a character boundary, and the rest of it is not kept in
// memory.
func readLines(r io.Reader, max int, fn func(line string, cut bool)) error {
	br := bufio.NewReaderSize(r, 64*1024)
	var line []byte
	cut := false
	for {
		chunk, err := br.ReadSlice('\n')
		if len(line) < max {
			line = append(line, chunk...)
		} else if len(bytes.TrimRight(chunk, "\r\n")) > 0 {
			cut = true
		}
		if err == bufio.ErrBufferFull {
			// The line continues in the next chunk.
			continue
		}
		if len(line) > 0 {
			for len(line) > 0 && (line[len(line)-1] == '\n' || line[len(line)-1] == '\r') {
				line = line[:len(line)-1]
			}
			if len(line) > max {
				n := max
				for n > 0 && !utf8.RuneStart(line[n]) {
					n--
				}
				line = line[:n]
				cut = true
			}
			fn(string(line), cut)
		}
		line, cut = line[:0], false
		if cap(line) > 4*64*1024 {
			line = nil
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

// The time limits of the merge, for a stream with more than one source.
const (
	// A source that sent no line for this time has no more old lines.
	mergeIdle = 150 * time.Millisecond
	// A source whose last line is this near to the newest line of all
	// sources has no more old lines: its lines are from now. Without this
	// rule, a container that writes many lines is never idle.
	mergeFresh = int64(time.Second)
	// The first lines wait for the sources that did not answer yet: three
	// times as long as the quickest source needed, in these limits. A
	// container that wrote no lines does not answer until it writes one.
	mergeConnectMin = 300 * time.Millisecond
	mergeConnectMax = 2 * time.Second
	// The first lines do not wait longer than this.
	mergeHoldMax = 3 * time.Second
)

// logMerger puts the lines of the sources of a stream in the sequence of
// their timestamps.
//
// Each source sends its old lines first, and the old lines of two sources
// are from the same period. Thus the merger keeps the first lines until
// each first source sent its old lines, and then sorts them. After that,
// it sorts only the lines that arrive between two flushes, and no line
// waits. All waits have a limit: with a slow source the lines go out in
// the sequence in which they arrived, as they do with no merger.
type logMerger struct {
	mu    sync.Mutex
	start time.Time
	// The sources of StartLogs, until the first lines went out.
	sources []*mergeSource
	// The time that the quickest source needed to answer, 0 if none did.
	first    time.Duration
	open     bool
	pending  []mergeLine
	bytes    int
	maxLines int
	maxBytes int
}

type mergeSource struct {
	m         *logMerger
	connected bool
	done      bool
	// The time when the last line arrived, or when the source answered.
	active time.Time
	// The timestamp of the last line.
	last int64
}

type mergeLine struct {
	ts int64
	l  LogLine
}

func newLogMerger(now time.Time, maxLines, maxBytes int) *logMerger {
	return &logMerger{start: now, maxLines: maxLines, maxBytes: maxBytes}
}

// source adds a source. hold: the first lines of the stream wait for the
// old lines of this source.
func (m *logMerger) source(hold bool) *mergeSource {
	s := &mergeSource{m: m}
	m.mu.Lock()
	if hold && !m.open {
		m.sources = append(m.sources, s)
	}
	m.mu.Unlock()
	return s
}

// connect tells that the API server answered and that lines can come.
func (s *mergeSource) connect(now time.Time) {
	m := s.m
	m.mu.Lock()
	s.connected, s.active = true, now
	if m.first == 0 {
		m.first = max(now.Sub(m.start), 1)
	}
	m.mu.Unlock()
}

func (s *mergeSource) push(l LogLine, now time.Time) {
	ts, ok := logTime(l.T)
	m := s.m
	m.mu.Lock()
	// The lines of one source stay in their sequence, also when a line has
	// no timestamp or when the clock of the node went back.
	if !ok || ts < s.last {
		ts = s.last
	}
	s.last, s.active = ts, now
	m.pending = append(m.pending, mergeLine{ts, l})
	m.bytes += len(l.T)
	m.mu.Unlock()
}

// end tells that the source has no more lines. It returns the timestamp of
// its last line.
func (s *mergeSource) end() int64 {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	s.done = true
	return s.last
}

// ready tells that the first lines can go out. The caller holds m.mu.
func (m *logMerger) ready(now time.Time) bool {
	age := now.Sub(m.start)
	if age >= mergeHoldMax || len(m.pending) >= m.maxLines || m.bytes >= m.maxBytes {
		return true
	}
	limit := min(max(3*m.first, mergeConnectMin), mergeConnectMax)
	var newest int64
	for _, s := range m.sources {
		newest = max(newest, s.last)
	}
	for _, s := range m.sources {
		switch {
		case s.done:
		case !s.connected:
			if m.first == 0 || age < limit {
				return false
			}
		case now.Sub(s.active) < mergeIdle && (s.last == 0 || s.last < newest-mergeFresh):
			// The source sends lines, and they are old lines.
			return false
		}
	}
	return true
}

// release moves the lines that can go out to q, in the sequence of their
// timestamps. It returns false while lines wait in the merger.
func (m *logMerger) release(now time.Time, q *logQueue) bool {
	m.mu.Lock()
	if !m.open {
		if !m.ready(now) {
			idle := len(m.pending) == 0
			m.mu.Unlock()
			return idle
		}
		m.open, m.sources = true, nil
	}
	lines := m.pending
	m.pending, m.bytes = nil, 0
	m.mu.Unlock()
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].ts < lines[j].ts })
	for i := range lines {
		q.push(lines[i].l)
	}
	return true
}

// logTime returns the kubelet timestamp at the start of a line, in
// nanoseconds.
func logTime(line string) (int64, bool) {
	sp := strings.IndexByte(line, ' ')
	if sp < 0 {
		sp = len(line)
	}
	// From 2006-01-02T15:04:05Z to 2006-01-02T15:04:05.000000000+00:00.
	if sp < 20 || sp > 35 {
		return 0, false
	}
	t, err := time.Parse(time.RFC3339Nano, line[:sp])
	if err != nil {
		return 0, false
	}
	return t.UnixNano(), true
}

// logStream is one log stream: its readers, the lines that wait for the
// next flush, and the end notices of the readers.
type logStream struct {
	a   *App
	id  string
	ctx context.Context
	cl  *Cluster
	req LogRequest
	// The stream is of many pods: lines and end notices have the pod name.
	pods bool
	q    *logQueue
	// nil for a stream of one source. Its lines go to q directly.
	m *logMerger

	mu sync.Mutex
	// The end notices of the readers. They go out after the lines.
	notices []LogEvent
	readers int
	// The timestamp of the last line of each container whose reader
	// stopped, for LogSource.Resume. The key is the pod and the container.
	last map[string]int64
}

// StartLogs streams the logs of one or more containers of a pod, or of the
// containers of many pods. Lines arrive as "logs" events in batches.
func (a *App) StartLogs(req LogRequest) (string, error) {
	cl, err := a.cluster(req.Context)
	if err != nil {
		return "", err
	}
	sources := req.Sources
	for _, c := range req.Containers {
		sources = append(sources, LogSource{Pod: req.Pod, Container: c})
	}
	// An open stream can start with no sources: a workload with no pods.
	if len(sources) == 0 && !req.Open {
		return "", errors.New("select a container")
	}
	id := a.newID("l")
	ctx, cancel := context.WithCancel(a.ctx)
	s := &logStream{
		a: a, id: id, ctx: ctx, cl: cl, req: req,
		pods: req.Open || len(req.Sources) > 0,
		q:    newLogQueue(logBacklogLines, logBacklogBytes),
	}
	if req.Open || len(sources) > 1 {
		s.m = newLogMerger(time.Now(), logBacklogLines, logBacklogBytes)
	}
	a.mu.Lock()
	a.subs[id] = &subscription{context: req.Context, cancel: cancel, logs: s}
	a.mu.Unlock()
	s.add(sources, true)
	go s.run()
	return id, nil
}

// AddLogs adds readers to an open log stream, for example for the new pods
// of a rollout. It does nothing when the stream was stopped.
func (a *App) AddLogs(id string, sources []LogSource) {
	a.mu.Lock()
	sub := a.subs[id]
	a.mu.Unlock()
	if sub == nil || sub.logs == nil || !sub.logs.req.Open {
		return
	}
	sub.logs.add(sources, false)
}

// add starts a reader for each source. first: these are the sources of
// StartLogs, and the first lines of the stream wait for their old lines.
func (s *logStream) add(sources []LogSource, first bool) {
	s.mu.Lock()
	s.readers += len(sources)
	s.mu.Unlock()
	for _, src := range sources {
		var ms *mergeSource
		if s.m != nil {
			ms = s.m.source(first)
		}
		go s.read(src, ms)
	}
}

// read reads the lines of one container until its log ends.
func (s *logStream) read(src LogSource, ms *mergeSource) {
	end := LogEvent{ID: s.id, Ended: src.Container}
	pod := ""
	if s.pods {
		pod = src.Pod
		end.Pod, end.Source = src.Pod, src.Key
	}
	name := src.Pod + "/" + src.Container
	// The lines up to this timestamp came before. 0: this is not a resume.
	var since int64
	if src.Resume {
		s.mu.Lock()
		since = s.last[name]
		s.mu.Unlock()
	}
	defer func() {
		last := since
		if ms != nil {
			last = max(last, ms.end())
		}
		s.mu.Lock()
		if last > 0 {
			if s.last == nil {
				s.last = map[string]int64{}
			}
			s.last[name] = last
		}
		s.notices = append(s.notices, end)
		s.readers--
		s.mu.Unlock()
	}()
	opts := &corev1.PodLogOptions{
		Container:  src.Container,
		Follow:     s.req.Follow && !s.req.Previous,
		Previous:   s.req.Previous,
		Timestamps: true,
	}
	if since > 0 {
		// The API server has times in full seconds, so it also sends lines
		// from before the last line. These lines are dropped below.
		opts.SinceTime = &metav1.Time{Time: time.Unix(0, since)}
	} else if s.req.TailLines > 0 && !src.All {
		opts.TailLines = &s.req.TailLines
	}
	stream, err := s.cl.cs.CoreV1().Pods(s.req.Namespace).GetLogs(src.Pod, opts).Stream(s.ctx)
	if err != nil {
		end.Error = apiErrorText(err)
		return
	}
	defer stream.Close()
	if ms != nil {
		ms.connect(time.Now())
	}
	old := since > 0
	err = readLines(stream, maxLineBytes, func(line string, cut bool) {
		if old {
			if ts, ok := logTime(line); ok && ts <= since {
				return
			}
			old = false
		}
		l := LogLine{P: pod, C: src.Container, T: line, Cut: cut}
		if ms != nil {
			ms.push(l, time.Now())
		} else {
			s.q.push(l)
		}
	})
	if err != nil && s.ctx.Err() == nil {
		end.Error = friendlyError(err)
	}
}

// run sends all events of the stream. One goroutine sends them, thus they
// stay in order.
func (s *logStream) run() {
	t := time.NewTicker(logFlushInterval)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
		}
		// Read the notices before the lines: a reader adds its notice
		// after its last line, so all lines of that reader are in the
		// merger or in the queue now.
		s.mu.Lock()
		out, done := s.notices, s.readers == 0 && !s.req.Open
		s.notices = nil
		s.mu.Unlock()
		held := s.m != nil && !s.m.release(time.Now(), s.q)
		lines, skipped, empty := s.q.take(logBatchLines, logBatchBytes)
		if len(lines) > 0 || skipped > 0 {
			s.a.emit("logs", LogEvent{ID: s.id, Lines: lines, Skipped: skipped})
		}
		if !empty || held {
			// More lines wait. The notices stay behind them.
			s.mu.Lock()
			s.notices = append(out, s.notices...)
			s.mu.Unlock()
			continue
		}
		for _, e := range out {
			s.a.emit("logs", e)
		}
		if done {
			s.a.emit("logs", LogEvent{ID: s.id, Completed: true})
			return
		}
	}
}

// StopLogs stops a log stream.
func (a *App) StopLogs(id string) { a.Unsubscribe(id) }

// SaveText asks for a file name and writes the text to it. It returns the
// path, or an empty string when the user cancels.
func (a *App) SaveText(defaultName, content string) (string, error) {
	path, err := wruntime.SaveFileDialog(a.ctx, wruntime.SaveDialogOptions{
		DefaultFilename: defaultName,
		Title:           "Save logs",
	})
	if err != nil || path == "" {
		return "", err
	}
	return path, os.WriteFile(path, []byte(content), 0o644)
}
