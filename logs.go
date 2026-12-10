package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"time"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// LogRequest selects the logs of one pod.
type LogRequest struct {
	Context    string   `json:"context"`
	Namespace  string   `json:"namespace"`
	Pod        string   `json:"pod"`
	Containers []string `json:"containers"`
	Previous   bool     `json:"previous"`
	TailLines  int64    `json:"tailLines"`
	Follow     bool     `json:"follow"`
}

// LogLine is one line. C is the container name and T the text, which starts
// with the RFC 3339 timestamp from the kubelet. Cut tells that the line was
// longer than maxLineBytes and that T has only its start.
type LogLine struct {
	C   string `json:"c"`
	T   string `json:"t"`
	Cut bool   `json:"cut,omitempty"`
}

// LogEvent is sent with the "logs" event name. Skipped is the number of
// lines that were dropped before Lines, because they arrived faster than
// the UI can show them.
type LogEvent struct {
	ID        string    `json:"id"`
	Lines     []LogLine `json:"lines,omitempty"`
	Skipped   int       `json:"skipped,omitempty"`
	Ended     string    `json:"ended,omitempty"`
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

// StartLogs streams the logs of one or more containers of a pod. Lines
// arrive as "logs" events in batches.
func (a *App) StartLogs(req LogRequest) (string, error) {
	cl, err := a.cluster(req.Context)
	if err != nil {
		return "", err
	}
	if len(req.Containers) == 0 {
		return "", errors.New("select a container")
	}
	id := a.newID("l")
	ctx, cancel := context.WithCancel(a.ctx)
	a.mu.Lock()
	a.subs[id] = &subscription{context: req.Context, cancel: cancel}
	a.mu.Unlock()

	q := newLogQueue(logBacklogLines, logBacklogBytes)
	// The end notices of the containers. They go out after the lines.
	var mu sync.Mutex
	var notices []LogEvent
	readers := len(req.Containers)

	for _, c := range req.Containers {
		go func(container string) {
			end := LogEvent{ID: id, Ended: container}
			defer func() {
				mu.Lock()
				notices = append(notices, end)
				readers--
				mu.Unlock()
			}()
			opts := &corev1.PodLogOptions{
				Container:  container,
				Follow:     req.Follow && !req.Previous,
				Previous:   req.Previous,
				Timestamps: true,
			}
			if req.TailLines > 0 {
				opts.TailLines = &req.TailLines
			}
			stream, err := cl.cs.CoreV1().Pods(req.Namespace).GetLogs(req.Pod, opts).Stream(ctx)
			if err != nil {
				end.Error = apiErrorText(err)
				return
			}
			defer stream.Close()
			err = readLines(stream, maxLineBytes, func(line string, cut bool) {
				q.push(LogLine{C: container, T: line, Cut: cut})
			})
			if err != nil && ctx.Err() == nil {
				end.Error = friendlyError(err)
			}
		}(c)
	}

	// One goroutine sends all events of the stream, thus they stay in order.
	go func() {
		t := time.NewTicker(logFlushInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			// Read the notices before the lines: a reader adds its notice
			// after its last line, so all lines of that reader are in the
			// queue now.
			mu.Lock()
			out, done := notices, readers == 0
			notices = nil
			mu.Unlock()
			lines, skipped, empty := q.take(logBatchLines, logBatchBytes)
			if len(lines) > 0 || skipped > 0 {
				a.emit("logs", LogEvent{ID: id, Lines: lines, Skipped: skipped})
			}
			if !empty {
				// More lines wait. The notices stay behind them.
				mu.Lock()
				notices = append(out, notices...)
				mu.Unlock()
				continue
			}
			for _, e := range out {
				a.emit("logs", e)
			}
			if done {
				a.emit("logs", LogEvent{ID: id, Completed: true})
				return
			}
		}
	}()
	return id, nil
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
