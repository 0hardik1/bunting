package main

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
)

// The types of the Insights page. The work has three layers:
//
//   - checks.go and applogs.go find the problems. They are plain Go code:
//     no AI.
//   - insights.go runs the checks in a loop and keeps the history.
//   - claude.go and chat.go explain the problems. They are optional.
//
// All layers only read from the cluster.

// A pack is a group of checks with its own switch, interval, model and
// instructions.
const (
	packOps      = "ops"
	packApps     = "apps"
	packSecurity = "security"
	packCapacity = "capacity"
	packUpgrade  = "upgrade"
)

// packOrder is the order of the packs on the page.
var packOrder = []string{packOps, packApps, packSecurity, packCapacity, packUpgrade}

const (
	sevCritical = "critical"
	sevWarning  = "warning"
	sevInfo     = "info"
)

// sevRank gives a higher number to a more important severity.
func sevRank(s string) int {
	switch s {
	case sevCritical:
		return 3
	case sevWarning:
		return 2
	case sevInfo:
		return 1
	}
	return 0
}

// ObjectRef points to one object of the cluster. Key is the key of its Kind
// ("pods", "deployments.apps"), so that the UI can open its page.
type ObjectRef struct {
	Key       string `json:"key"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	// Note is a short text about this object, for example "container api".
	Note string `json:"note,omitempty"`
}

// Fix is a text that the user can copy. Bunting never runs it.
type Fix struct {
	Label string `json:"label"`
	Lang  string `json:"lang"` // "sh" or "yaml"
	Text  string `json:"text"`
	// Changes: the command or the YAML changes the cluster. The UI then
	// shows a caution. A command that only reads has false.
	Changes bool `json:"changes,omitempty"`
	// Note is one sentence that the user must know before the use.
	Note string `json:"note,omitempty"`
}

// maxFindingObjects is the maximum length of Finding.Objects.
const maxFindingObjects = 50

// Finding is one problem that a check found. The checks set the first part.
// The loop sets the second part.
type Finding struct {
	// ID stays the same while the problem is the same. See findingID.
	ID        string `json:"id"`
	Check     string `json:"check"`
	Pack      string `json:"pack"`
	Severity  string `json:"severity"`
	Title     string `json:"title"`
	Detail    string `json:"detail"`
	Namespace string `json:"namespace,omitempty"`
	// Objects has the first maxFindingObjects objects. Count is the number
	// of all objects.
	Objects  []ObjectRef `json:"objects"`
	Count    int         `json:"count"`
	Evidence []string    `json:"evidence,omitempty"`
	Fixes    []Fix       `json:"fixes,omitempty"`

	FirstSeen  string `json:"firstSeen,omitempty"`
	LastSeen   string `json:"lastSeen,omitempty"`
	ResolvedAt string `json:"resolvedAt,omitempty"`
	// New: the finding appeared after the user last looked at the page.
	New    bool    `json:"new,omitempty"`
	Snooze *Snooze `json:"snooze,omitempty"`
}

// active tells if the finding needs attention now.
func (f *Finding) active() bool { return f.ResolvedAt == "" && f.Snooze == nil }

// Snooze hides a finding. Until is empty when the user accepted the risk.
// A finding that gets a higher severity than Severity comes back.
type Snooze struct {
	Until    string `json:"until,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Severity string `json:"severity"`
	At       string `json:"at"`
}

// findingID makes the ID of a finding from its check and from the things
// that identify the problem, for example the namespace and the workload. Do
// not use values that change (restart counts, times, pod names of a
// Deployment): the finding would look new each time.
func findingID(check string, parts ...string) string {
	h := sha256.Sum256([]byte(check + "\x00" + strings.Join(parts, "\x00")))
	return check + "-" + hex.EncodeToString(h[:6])
}

// SkippedCheck is a check that could not run, for example because the user
// has no access to a resource.
type SkippedCheck struct {
	Check  string `json:"check"`
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

// ClusterStats are the numbers at the top of the page. CPU is in cores and
// memory in bytes.
type ClusterStats struct {
	Version          string  `json:"version"`
	Nodes            int     `json:"nodes"`
	NodesReady       int     `json:"nodesReady"`
	Namespaces       int     `json:"namespaces"`
	Pods             int     `json:"pods"` // without finished pods
	PodsReady        int     `json:"podsReady"`
	Workloads        int     `json:"workloads"` // Deployments, StatefulSets, DaemonSets
	WorkloadsReady   int     `json:"workloadsReady"`
	CPUAllocatable   float64 `json:"cpuAllocatable"`
	CPURequests      float64 `json:"cpuRequests"`
	CPUUsage         float64 `json:"cpuUsage"`
	MemAllocatable   float64 `json:"memAllocatable"`
	MemRequests      float64 `json:"memRequests"`
	MemUsage         float64 `json:"memUsage"`
	MetricsAvailable bool    `json:"metricsAvailable"`
}

// checkOptions are the inputs of the checks that do not come from the
// cluster.
type checkOptions struct {
	// Context is the name of the kubeconfig context, for the commands.
	Context string
	// IgnoredNamespaces: the checks of configuration (limits, probes,
	// security settings) skip these namespaces. The checks for broken things
	// (crashes, pending pods) still include them.
	IgnoredNamespaces []string
	Now               time.Time
	// Watch has the namespaces whose app logs the Apps pack reads, and
	// LogWindow is the time that it reads.
	Watch     []string
	LogWindow time.Duration
}

// checkResult is the result of one pack.
type checkResult struct {
	Findings []Finding
	// Done has the IDs of the checks that ran. Only their old findings can
	// be resolved: a check that could not run says nothing.
	Done    []string
	Skipped []SkippedCheck
	// Unknown tells that the run says nothing about an old finding, for
	// example because one log could not be read. nil: see Skipped.
	Unknown func(f *Finding) bool
}

// collectError is returned when the cluster could not be read at all.
type collectError struct {
	// Auth: the credentials were rejected, or the auth plugin failed. The
	// loop then stops, because a new try can open a browser login.
	Auth bool
	Msg  string
}

func (e *collectError) Error() string { return e.Msg }

// Analysis is what the AI wrote about the findings of one pack.
type Analysis struct {
	Headline string          `json:"headline"`
	Summary  string          `json:"summary"`
	Groups   []AnalysisGroup `json:"groups"`
	Model    string          `json:"model"`
	At       string          `json:"at"`
	// Fingerprint identifies the input. The loop asks the AI again only when
	// the input changed.
	Fingerprint string `json:"fingerprint"`
}

// AnalysisGroup is a set of findings that probably have one cause.
type AnalysisGroup struct {
	Title string `json:"title"`
	Cause string `json:"cause"`
	// Confidence is "confirmed", "likely" or "possible".
	Confidence string   `json:"confidence"`
	Steps      []string `json:"steps"`
	Findings   []string `json:"findings"` // IDs of findings
}

// analysisRequest is the input of one AI analysis.
type analysisRequest struct {
	Pack         string
	Model        string
	Instructions string
	Production   bool
	Stats        ClusterStats
	// Findings has only active findings.
	Findings []Finding
}

// AIStatus tells if the AI can run on this computer.
type AIStatus struct {
	Available bool   `json:"available"`
	Path      string `json:"path"`
	Version   string `json:"version"`
	// SignedIn and Plan come from "claude auth status". Plan is for example
	// "max". The email address and the organization are never read.
	SignedIn bool   `json:"signedIn"`
	Plan     string `json:"plan"`
	// HasAPIKey: ANTHROPIC_API_KEY is in the login shell of the user.
	HasAPIKey bool   `json:"hasApiKey"`
	Error     string `json:"error,omitempty"`
}

// AIUsage is the use of the plan limits, from the last answer of the CLI.
// The values go from 0 to 1. Known is false before the first answer and
// when the CLI does not tell the limits (API key).
type AIUsage struct {
	Known         bool    `json:"known"`
	FiveHour      float64 `json:"fiveHour"`
	FiveHourReset string  `json:"fiveHourReset,omitempty"`
	Week          float64 `json:"week"`
	WeekReset     string  `json:"weekReset,omitempty"`
	At            string  `json:"at,omitempty"`
}

// PackReport is the state of one pack of one cluster.
type PackReport struct {
	Pack        string         `json:"pack"`
	Enabled     bool           `json:"enabled"`
	IntervalMin int            `json:"intervalMin"`
	Model       string         `json:"model"`
	LastRun     string         `json:"lastRun,omitempty"`
	NextRun     string         `json:"nextRun,omitempty"`
	Checks      int            `json:"checks"` // the number of checks that ran
	Skipped     []SkippedCheck `json:"skipped,omitempty"`
	Error       string         `json:"error,omitempty"`
	Analysis    *Analysis      `json:"analysis,omitempty"`
	// Stale: the findings changed after the analysis.
	Stale bool `json:"stale,omitempty"`
	// Setup: the pack is on, but the user did not select what it must look
	// at. Enabled is false then. Only the Apps pack has this.
	Setup     bool   `json:"setup,omitempty"`
	AIRunning bool   `json:"aiRunning,omitempty"`
	AIError   string `json:"aiError,omitempty"`
}

// InsightsReport is sent with the "insights" event name, and returned by
// GetInsights. Findings has the active, the snoozed and the resolved
// findings.
type InsightsReport struct {
	Context  string        `json:"context"`
	Running  bool          `json:"running"`
	Packs    []PackReport  `json:"packs"`
	Findings []Finding     `json:"findings"`
	Stats    *ClusterStats `json:"stats,omitempty"`
	// Paused tells why the loop does not run. Empty: it runs.
	Paused string `json:"paused,omitempty"`
	// AI: the user turned the AI on for this cluster.
	AI bool `json:"ai"`
	// AIPaused tells why the loop does not call the AI now, for example
	// because of the plan limits.
	AIPaused string  `json:"aiPaused,omitempty"`
	Usage    AIUsage `json:"usage"`
}

// ChatRequest is one message of the user. ID identifies the conversation:
// the frontend makes it. Attachments are things that the user selected (a
// finding, an object, a log line).
type ChatRequest struct {
	Context     string           `json:"context"`
	ID          string           `json:"id"`
	Text        string           `json:"text"`
	Attachments []ChatAttachment `json:"attachments"`
	// History has the earlier messages. The backend uses it only when it
	// must start the conversation again (a new process).
	History []ChatMessage `json:"history"`
	Model   string        `json:"model"`
}

type ChatAttachment struct {
	Label string `json:"label"`
	Text  string `json:"text"`
}

type ChatMessage struct {
	Role string `json:"role"` // "user" or "assistant"
	Text string `json:"text"`
	// Attachments went with this message.
	Attachments []ChatAttachment `json:"attachments,omitempty"`
}

// ChatEvent is sent with the "chat" event name.
type ChatEvent struct {
	ID string `json:"id"`
	// Type is "text" (Text is the next part of the answer), "tool" (Tool
	// and Detail tell what the AI reads now), "done" or "error".
	Type   string `json:"type"`
	Text   string `json:"text,omitempty"`
	Tool   string `json:"tool,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Model comes with "done".
	Model string `json:"model,omitempty"`
}

func rfc3339(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}
