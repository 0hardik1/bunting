package main

import (
	"context"
	"os"
	"testing"
	"time"
)

// These tests talk to a real cluster. Run them with:
//
//	BUNTING_IT=docker-desktop go test -run Integration -v .
func itContext(t *testing.T) (*App, string) {
	name := os.Getenv("BUNTING_IT")
	if name == "" {
		t.Skip("set BUNTING_IT to a context name")
	}
	a := NewApp()
	a.ctx = context.Background()
	close(a.envReady)
	return a, name
}

func TestIntegrationContextsAndProbe(t *testing.T) {
	a, name := itContext(t)
	l := a.ListContexts()
	if len(l.Contexts) == 0 {
		t.Fatalf("no contexts: %s", l.Error)
	}
	cfg, _, _ := a.rawKubeconfig()
	for _, c := range l.Contexts {
		r := probeContext(cfg, c.Name)
		t.Logf("%-32s provider=%-15q reachable=%v version=%s %dms err=%s", c.Name, c.Provider, r.Reachable, r.Version, r.LatencyMs, r.Error)
	}
	r := probeContext(cfg, name)
	if !r.Reachable {
		t.Fatalf("%s not reachable: %s", name, r.Error)
	}
}

func TestIntegrationTables(t *testing.T) {
	a, name := itContext(t)
	start := time.Now()
	info, err := a.Connect(name, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("connect %s in %v: version %s, %d kinds", name, time.Since(start), info.Version, len(info.Kinds))
	for _, k := range info.Kinds[:12] {
		t.Logf("  %-14s %-40s %s", k.Section, k.Key, k.Label)
	}
	for _, key := range []string{"pods", "events", "deployments.apps", "configmaps", "nodes", "customresourcedefinitions.apiextensions.k8s.io"} {
		start := time.Now()
		tb, err := a.ListTable(TableRequest{Context: name, Key: key})
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		var cols []string
		for _, c := range tb.Columns {
			cols = append(cols, c.Name)
		}
		t.Logf("%s: %d rows in %v, columns %v", key, len(tb.Rows), time.Since(start), cols)
		if len(tb.Rows) > 0 {
			r := tb.Rows[0]
			t.Logf("  first: %s/%s uid=%s created=%s cells=%v", r.Namespace, r.Name, r.UID, r.Created, r.Cells)
		}
	}
	tb, err := a.ListTable(TableRequest{Context: name, Key: "secrets", IncludeObject: true, YAML: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(tb.Rows) > 0 {
		t.Logf("secret yaml:\n%s", tb.Rows[0].YAML)
	}
}

func TestIntegrationSummary(t *testing.T) {
	a, name := itContext(t)
	if _, err := a.Connect(name, false); err != nil {
		t.Fatal(err)
	}
	s, err := a.ResourceSummary(name)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("cpu %+v mem %+v pods %+v metrics=%v %s", s.CPU, s.Memory, s.Pods, s.MetricsAvailable, s.MetricsError)
	idx, err := a.SearchIndex(name)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("search index: %d items", len(idx))
}
