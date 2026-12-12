package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// ContextPrefs holds the user's customization of one context.
type ContextPrefs struct {
	Alias      string   `json:"alias,omitempty"`
	Pattern    int      `json:"pattern"`
	Colors     []string `json:"colors,omitempty"`
	Custom     bool     `json:"custom,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	Production bool     `json:"production,omitempty"`
}

// Settings are stored in the user config folder as JSON.
type Settings struct {
	Theme           string                  `json:"theme"`
	Startup         string                  `json:"startup"`
	LastContext     string                  `json:"lastContext"`
	Recent          []string                `json:"recent"`
	Contexts        map[string]ContextPrefs `json:"contexts"`
	KubeconfigPaths []string                `json:"kubeconfigPaths"`
	LogTail         int                     `json:"logTail"`
	LogWrap         bool                    `json:"logWrap"`
	LogTimestamps   bool                    `json:"logTimestamps"`
	LogFormat       string                  `json:"logFormat"` // "compact", "expanded" or "raw"
	Namespaces      map[string]string       `json:"namespaces"`
	SidebarWidth    int                     `json:"sidebarWidth"`
	Collapsed       map[string]bool         `json:"collapsed"`
	// Show the short explanation of a kind above its list.
	KindNotes bool `json:"kindNotes"`
}

func defaultSettings() Settings {
	return Settings{
		Theme:         "system",
		Startup:       "picker",
		Recent:        []string{},
		Contexts:      map[string]ContextPrefs{},
		LogTail:       500,
		LogWrap:       true,
		LogTimestamps: true,
		LogFormat:     "compact",
		Namespaces:    map[string]string{},
		SidebarWidth:  232,
		Collapsed:     map[string]bool{},
		KindNotes:     true,
	}
}

type settingsStore struct {
	mu   sync.Mutex
	path string
	s    Settings
}

func newSettingsStore() *settingsStore {
	st := &settingsStore{s: defaultSettings()}
	dir, err := os.UserConfigDir()
	if err != nil {
		return st
	}
	st.path = filepath.Join(dir, "Bunting", "settings.json")
	b, err := os.ReadFile(st.path)
	if errors.Is(err, fs.ErrNotExist) {
		// The app was called Kubeview before. Read the old settings once; the
		// next save writes them to the new folder.
		b, err = os.ReadFile(filepath.Join(dir, "Kubeview", "settings.json"))
	}
	if err == nil {
		s := defaultSettings()
		if json.Unmarshal(b, &s) == nil {
			st.s = normalize(s)
		}
	}
	return st
}

func normalize(s Settings) Settings {
	d := defaultSettings()
	if s.Theme == "" {
		s.Theme = d.Theme
	}
	if s.Startup == "" {
		s.Startup = d.Startup
	}
	if s.Recent == nil {
		s.Recent = []string{}
	}
	if s.Contexts == nil {
		s.Contexts = map[string]ContextPrefs{}
	}
	if s.Namespaces == nil {
		s.Namespaces = map[string]string{}
	}
	if s.Collapsed == nil {
		s.Collapsed = map[string]bool{}
	}
	if s.LogTail == 0 {
		s.LogTail = d.LogTail
	}
	if s.LogFormat != "compact" && s.LogFormat != "expanded" && s.LogFormat != "raw" {
		s.LogFormat = d.LogFormat
	}
	if s.SidebarWidth < 180 || s.SidebarWidth > 420 {
		s.SidebarWidth = d.SidebarWidth
	}
	return s
}

func (st *settingsStore) Get() Settings {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.s
}

func (st *settingsStore) Set(s Settings) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.s = normalize(s)
	if st.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(st.path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(st.s, "", "  ")
	if err != nil {
		return err
	}
	tmp := st.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, st.path)
}

// GetSettings returns the stored settings.
func (a *App) GetSettings() Settings { return a.settings.Get() }

// SaveSettings stores the settings.
func (a *App) SaveSettings(s Settings) error { return a.settings.Set(s) }
