package main

import (
	"fmt"
	"net/http"
	"strings"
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
