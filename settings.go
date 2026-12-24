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
	// The Insights page: the checks, the loop and the AI.
	Insights InsightsSettings `json:"insights"`
}

// InsightsSettings configures the Insights page. Packs has the defaults for
// all clusters, and Clusters has the changes for one cluster.
type InsightsSettings struct {
	Enabled bool `json:"enabled"`
	// Auth is "login" (the sign-in of the claude CLI) or "apiKey" (the
	// ANTHROPIC_API_KEY variable of the login shell).
	Auth string `json:"auth"`
	// Model is for the loop and ChatModel is for the chat: an alias such as
	// "sonnet", or a full model name.
	Model     string `json:"model"`
	ChatModel string `json:"chatModel"`
	// PauseAt: the loop does not call the AI when this part of a plan limit
	// is used, in percent. 0 turns the rule off.
	PauseAt int `json:"pauseAt"`
	// Notify shows a macOS notification for a new critical finding.
	Notify            bool                       `json:"notify"`
	IgnoredNamespaces []string                   `json:"ignoredNamespaces"`
	Packs             map[string]PackSettings    `json:"packs"`
	Clusters          map[string]ClusterInsights `json:"clusters"`
}

// PackSettings configures one pack. An empty Model means the model of
// InsightsSettings.
type PackSettings struct {
	Enabled      bool   `json:"enabled"`
	IntervalMin  int    `json:"intervalMin"`
	Model        string `json:"model"`
	Instructions string `json:"instructions"`
}

// ClusterInsights has the settings of one cluster. The AI is off until the
// user turns it on for the cluster, because it sends data to Anthropic.
type ClusterInsights struct {
	AI bool `json:"ai"`
	// Logs: the AI can get the logs of pods. The chat then has a tool for
	// them, and the loop also explains the findings of the Apps pack.
	Logs bool `json:"logs"`
	// Watch has the namespaces of the apps that matter most. The Apps pack
	// reads their logs on this Mac, also when the AI is off.
	Watch []string                `json:"watch,omitempty"`
	Packs map[string]PackOverride `json:"packs,omitempty"`
}

// PackOverride changes some settings of a pack for one cluster. A nil field
// keeps the default.
type PackOverride struct {
	Enabled      *bool   `json:"enabled,omitempty"`
	IntervalMin  *int    `json:"intervalMin,omitempty"`
	Model        *string `json:"model,omitempty"`
	Instructions *string `json:"instructions,omitempty"`
}

const (
	minPackInterval = 1
	maxPackInterval = 7 * 24 * 60
	defaultAIModel  = "sonnet"
)

func defaultInsights() InsightsSettings {
	return InsightsSettings{
		Enabled:           true,
		Auth:              "login",
		Model:             defaultAIModel,
		ChatModel:         defaultAIModel,
		PauseAt:           80,
		IgnoredNamespaces: []string{"kube-system", "kube-public", "kube-node-lease"},
		Packs: map[string]PackSettings{
			packOps:      {Enabled: true, IntervalMin: 5},
			packApps:     {Enabled: true, IntervalMin: 5},
			packSecurity: {Enabled: true, IntervalMin: 60},
			packCapacity: {Enabled: true, IntervalMin: 30},
			packUpgrade:  {Enabled: true, IntervalMin: 360},
		},
		Clusters: map[string]ClusterInsights{},
	}
}

// pack returns the settings of a pack for one cluster. Model is never empty.
func (s InsightsSettings) pack(ctxName, pack string) PackSettings {
	p := s.Packs[pack]
	if o, ok := s.Clusters[ctxName].Packs[pack]; ok {
		if o.Enabled != nil {
			p.Enabled = *o.Enabled
		}
		if o.IntervalMin != nil {
			p.IntervalMin = *o.IntervalMin
		}
		if o.Model != nil {
			p.Model = *o.Model
		}
		if o.Instructions != nil {
			p.Instructions = *o.Instructions
		}
	}
	p.IntervalMin = min(max(p.IntervalMin, minPackInterval), maxPackInterval)
	if p.Model == "" {
		p.Model = s.Model
	}
	if p.Model == "" {
		p.Model = defaultAIModel
	}
	return p
}

func normalizeInsights(s InsightsSettings) InsightsSettings {
	d := defaultInsights()
	if s.Auth != "login" && s.Auth != "apiKey" {
		s.Auth = d.Auth
	}
	if s.Model == "" {
		s.Model = d.Model
	}
	if s.ChatModel == "" {
		s.ChatModel = d.ChatModel
	}
	s.PauseAt = min(max(s.PauseAt, 0), 100)
	if s.IgnoredNamespaces == nil {
		s.IgnoredNamespaces = d.IgnoredNamespaces
	}
	if s.Clusters == nil {
		s.Clusters = map[string]ClusterInsights{}
	}
	packs := map[string]PackSettings{}
	for _, name := range packOrder {
		p, ok := s.Packs[name]
		if !ok || p.IntervalMin <= 0 {
			p = d.Packs[name]
		}
		p.IntervalMin = min(p.IntervalMin, maxPackInterval)
		packs[name] = p
	}
	s.Packs = packs
	return s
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
		Insights:      defaultInsights(),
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
	s.Insights = normalizeInsights(s.Insights)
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
func (a *App) SaveSettings(s Settings) error {
	err := a.settings.Set(s)
	a.aiSettingsChanged()
	a.insights.settingsChanged()
	return err
}
