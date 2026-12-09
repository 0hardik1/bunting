package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"time"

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
// with the RFC 3339 timestamp from the kubelet.
type LogLine struct {
	C string `json:"c"`
	T string `json:"t"`
}

// LogEvent is sent with the "logs" event name.
type LogEvent struct {
	ID        string    `json:"id"`
	Lines     []LogLine `json:"lines,omitempty"`
	Ended     string    `json:"ended,omitempty"`
	Error     string    `json:"error,omitempty"`
	Completed bool      `json:"completed,omitempty"`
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

	var mu sync.Mutex
	var pending []LogLine
	flush := func() {
		mu.Lock()
		lines := pending
		pending = nil
		mu.Unlock()
		if len(lines) > 0 {
			a.emit("logs", LogEvent{ID: id, Lines: lines})
		}
	}
	go func() {
		t := time.NewTicker(80 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				flush()
			}
		}
	}()

	var wg sync.WaitGroup
	for _, c := range req.Containers {
		wg.Add(1)
		go func(container string) {
			defer wg.Done()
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
				if ctx.Err() == nil {
					flush()
					a.emit("logs", LogEvent{ID: id, Ended: container, Error: apiErrorText(err)})
				}
				return
			}
			defer stream.Close()
			r := bufio.NewReaderSize(stream, 64*1024)
			for {
				line, err := r.ReadString('\n')
				if len(line) > 0 {
					line = strings.TrimRight(line, "\r\n")
					if len(line) > 64*1024 {
						line = line[:64*1024] + " …(line cut at 64 KiB)"
					}
					mu.Lock()
					pending = append(pending, LogLine{C: container, T: line})
					n := len(pending)
					mu.Unlock()
					if n >= 2000 {
						flush()
					}
				}
				if err != nil {
					if ctx.Err() != nil {
						return
					}
					flush()
					msg := ""
					if err != io.EOF {
						msg = friendlyError(err)
					}
					a.emit("logs", LogEvent{ID: id, Ended: container, Error: msg})
					return
				}
			}
		}(c)
	}
	go func() {
		wg.Wait()
		if ctx.Err() == nil {
			flush()
			a.emit("logs", LogEvent{ID: id, Completed: true})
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
