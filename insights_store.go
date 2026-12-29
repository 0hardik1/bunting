package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// keepInsightsFiles is the time after which the history of a cluster that
// the user did not open is deleted.
const keepInsightsFiles = 90 * 24 * time.Hour

func emptyInsights(name string) insightsFile {
	f := insightsFile{Context: name, Findings: map[string]*Finding{}, Packs: map[string]*packLog{}, Notified: map[string]string{}}
	for _, p := range packOrder {
		f.Packs[p] = &packLog{}
	}
	return f
}

// insightsPath gives the file of a context. A context name can have any
// character, so the file name is a hash.
func insightsPath(dir, name string) string {
	h := sha256.Sum256([]byte(name))
	return filepath.Join(dir, hex.EncodeToString(h[:10])+".json")
}

func loadInsights(dir, name string) insightsFile {
	f := emptyInsights(name)
	if dir == "" {
		return f
	}
	b, err := os.ReadFile(insightsPath(dir, name))
	if err != nil {
		return f
	}
	var got insightsFile
	if json.Unmarshal(b, &got) != nil || got.Context != name {
		return f
	}
	f.UID, f.Stats, f.SeenAt = got.UID, got.Stats, got.SeenAt
	for id, x := range got.Findings {
		if x != nil && x.ID == id {
			f.Findings[id] = x
		}
	}
	for _, p := range packOrder {
		if l := got.Packs[p]; l != nil {
			f.Packs[p] = l
		}
	}
	for id, at := range got.Notified {
		f.Notified[id] = at
	}
	return f
}

// save writes the history of a cluster. Only the user can read the file,
// because it has names and events of the cluster. The caller holds st.mu.
func (e *insightsEngine) save(st *insightsState) {
	if e.dir == "" {
		return
	}
	if err := os.MkdirAll(e.dir, 0o700); err != nil {
		return
	}
	b, err := json.Marshal(&st.insightsFile)
	if err != nil {
		return
	}
	path := insightsPath(e.dir, st.name)
	if os.WriteFile(path+".tmp", b, 0o600) == nil {
		_ = os.Rename(path+".tmp", path)
	}
}

// cleanInsightsDir deletes the histories that nobody used for a long time.
func cleanInsightsDir(dir string, now time.Time) {
	if dir == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, en := range entries {
		info, err := en.Info()
		if err == nil && strings.HasSuffix(en.Name(), ".json") && now.Sub(info.ModTime()) > keepInsightsFiles {
			_ = os.Remove(filepath.Join(dir, en.Name()))
		}
	}
}
