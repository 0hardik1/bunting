package main

import (
	"os"
	"path/filepath"
	"runtime"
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

func TestNormalizeLogFormat(t *testing.T) {
	for in, want := range map[string]string{"": "compact", "bogus": "compact", "compact": "compact", "expanded": "expanded", "raw": "raw"} {
		if got := normalize(Settings{LogFormat: in}).LogFormat; got != want {
			t.Errorf("LogFormat %q becomes %q, want %q", in, got, want)
		}
	}
}
