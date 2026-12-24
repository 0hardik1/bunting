package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The app was called Kubeview before. Its settings must carry over.
func TestSettingsMigrateFromKubeview(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the config folder layout in this test is for macOS")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	support := filepath.Join(home, "Library", "Application Support")

	old := filepath.Join(support, "Kubeview", "settings.json")
	if err := os.MkdirAll(filepath.Dir(old), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte(`{"theme":"light","recent":["a","b"]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	st := newSettingsStore()
	if want := filepath.Join(support, "Bunting", "settings.json"); st.path != want {
		t.Fatalf("path = %q, want %q", st.path, want)
	}
	if st.s.Theme != "light" || len(st.s.Recent) != 2 {
		t.Fatalf("old settings not loaded: %+v", st.s)
	}

	// A new file wins over the old one.
	if err := os.MkdirAll(filepath.Dir(st.path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.path, []byte(`{"theme":"dark"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := newSettingsStore().s.Theme; got != "dark" {
		t.Fatalf("theme = %q, want dark from the new file", got)
	}
}

// A settings file from before the kindNotes key keeps the explanations on.
func TestKindNotesDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	// The test writes a settings file. On a system where HOME does not move
	// the config folder, that file would be the real file of the user.
	if !strings.HasPrefix(dir, home) {
		t.Skipf("the config folder %s is not in the test home", dir)
	}
	path := filepath.Join(dir, "Bunting", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	for content, want := range map[string]bool{`{"theme":"dark"}`: true, `{"kindNotes":false}`: false, `{"kindNotes":true}`: true} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := newSettingsStore().s.KindNotes; got != want {
			t.Errorf("settings %s: KindNotes = %v, want %v", content, got, want)
		}
	}
}

func TestNormalizeLogFormat(t *testing.T) {
	for in, want := range map[string]string{"": "compact", "bogus": "compact", "compact": "compact", "expanded": "expanded", "raw": "raw"} {
		if got := normalize(Settings{LogFormat: in}).LogFormat; got != want {
			t.Errorf("LogFormat %q becomes %q, want %q", in, got, want)
		}
	}
}

// A settings file from before the Insights page gets the defaults, and the
// AI is off for each cluster.
func TestInsightsDefaults(t *testing.T) {
	s := defaultSettings()
	if err := json.Unmarshal([]byte(`{"theme":"dark"}`), &s); err != nil {
		t.Fatal(err)
	}
	in := normalize(s).Insights
	if !in.Enabled || in.Auth != "login" || in.PauseAt != 80 || len(in.Packs) != len(packOrder) {
		t.Fatalf("unexpected defaults: %+v", in)
	}
	if in.Clusters["any"].AI || in.Clusters["any"].Logs {
		t.Error("the AI must be off until the user turns it on")
	}
}

func TestInsightsPackOverride(t *testing.T) {
	in := defaultInsights()
	off, every, model := false, 0, "opus"
	in.Clusters["prod"] = ClusterInsights{Packs: map[string]PackOverride{
		packOps:      {IntervalMin: &every, Model: &model},
		packSecurity: {Enabled: &off},
	}}
	if p := in.pack("prod", packOps); p.IntervalMin != minPackInterval || p.Model != "opus" || !p.Enabled {
		t.Errorf("ops of prod: %+v", p)
	}
	if in.pack("prod", packSecurity).Enabled {
		t.Error("the override must turn the pack off")
	}
	if p := in.pack("dev", packOps); p.IntervalMin != 5 || p.Model != defaultAIModel {
		t.Errorf("ops of dev: %+v", p)
	}
}
