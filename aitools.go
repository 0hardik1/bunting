package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

// The tools of the chat. The CLI reaches them with the Model Context
// Protocol (MCP) over HTTP, on this computer only.
//
// All tools only read. A conversation has its own random token, and the
// token belongs to one context: no argument of a tool can name another
// cluster. All results pass redact.go.

const (
	// The largest result of a tool. A longer result is cut.
	toolMaxResult  = 40 * 1024
	toolMaxRequest = 256 * 1024
	toolTimeout    = 40 * time.Second
	// The number of calls that one conversation can run at the same time.
	toolParallel = 4

	toolMaxRows      = 500
	toolMaxEvents    = 200
	toolMaxLogTail   = 500
	toolLogScan      = 5000    // lines that a search in a log reads
	toolMaxLogLine   = 4 << 10 // a longer line is cut
	toolMaxLogBytes  = 2 << 20
	toolEventPages   = 10
	toolsServerName  = "bunting"
	toolsNamePrefix  = "mcp__bunting__"
	toolsMCPFallback = "2025-06-18"
)

// toolServer is the local MCP server. It starts with the first chat.
type toolServer struct {
	a    *App
	st   *aiState
	srv  *http.Server
	host string // 127.0.0.1:port

	mu       sync.Mutex
	sessions []*toolSession
}

// toolSession is the access of one process of the CLI.
type toolSession struct {
	key     [sha256.Size]byte // the hash of the token
	ctxName string
	slots   chan struct{}
}

func startToolServer(a *App, st *aiState) (*toolServer, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("the local server for the chat could not start: %w", err)
	}
	s := &toolServer{a: a, st: st, host: l.Addr().String()}
	s.srv = &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      90 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          log.New(io.Discard, "", 0),
		BaseContext:       func(net.Listener) context.Context { return st.ctx },
	}
	go func() { _ = s.srv.Serve(l) }()
	return s, nil
}

func (s *toolServer) url() string { return "http://" + s.host + "/mcp" }

func (s *toolServer) close() { _ = s.srv.Close() }

// open makes a session for one context and returns its token. The function
// that it returns ends the session.
func (s *toolServer) open(ctxName string) (token string, end func()) {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // It never fails: see the package.
	token = base64.RawURLEncoding.EncodeToString(b)
	ses := &toolSession{key: sha256.Sum256([]byte(token)), ctxName: ctxName, slots: make(chan struct{}, toolParallel)}
	s.mu.Lock()
	s.sessions = append(s.sessions, ses)
	s.mu.Unlock()
	return token, func() {
		s.mu.Lock()
		s.sessions = slices.DeleteFunc(s.sessions, func(o *toolSession) bool { return o == ses })
		s.mu.Unlock()
	}
}

// session finds the session of a request. It compares the token with all
// sessions in constant time.
func (s *toolServer) session(r *http.Request) *toolSession {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return nil
	}
	key := sha256.Sum256([]byte(token))
	s.mu.Lock()
	defer s.mu.Unlock()
	var found *toolSession
	for _, ses := range s.sessions {
		if subtle.ConstantTimeCompare(ses.key[:], key[:]) == 1 {
			found = ses
		}
	}
	return found
}

type rpcRequest struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (s *toolServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	refuse := func(code int, text string) { http.Error(w, text, code) }
	// A web page can send requests to 127.0.0.1. It cannot have the token,
	// but do not even talk to it: a browser sends an Origin, and with DNS
	// rebinding the host is another name.
	if r.Host != s.host || len(r.Header.Values("Origin")) > 0 {
		refuse(http.StatusForbidden, "forbidden")
		return
	}
	if r.URL.Path != "/mcp" {
		refuse(http.StatusNotFound, "not found")
		return
	}
	ses := s.session(r)
	if ses == nil {
		refuse(http.StatusUnauthorized, "unauthorized")
		return
	}
	if r.Method != http.MethodPost {
		// The CLI asks for a stream of messages with GET. There is none.
		w.Header().Set("Allow", http.MethodPost)
		refuse(http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
		refuse(http.StatusUnsupportedMediaType, "send application/json")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, toolMaxRequest))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			refuse(http.StatusRequestEntityTooLarge, "the request is too large")
		} else {
			refuse(http.StatusBadRequest, "the request is not complete")
		}
		return
	}
	var req rpcRequest
	reply := func(result any, e *rpcError) {
		m := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		if len(req.ID) == 0 {
			m["id"] = nil
		}
		if e != nil {
			m["error"] = e
		} else {
			m["result"] = result
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(m)
	}
	if json.Unmarshal(body, &req) != nil || req.Method == "" {
		reply(nil, &rpcError{-32600, "send one JSON-RPC request"})
		return
	}
	if len(req.ID) == 0 {
		w.WriteHeader(http.StatusAccepted) // a notification
		return
	}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if !reProtocol.MatchString(p.ProtocolVersion) {
			p.ProtocolVersion = toolsMCPFallback
		}
		reply(map[string]any{
			"protocolVersion": p.ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]string{"name": toolsServerName, "title": "Bunting", "version": version},
		}, nil)
	case "ping":
		reply(map[string]any{}, nil)
	case "tools/list":
		reply(map[string]any{"tools": s.a.toolList(ses.ctxName)}, nil)
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(req.Params, &p) != nil || toolByName(p.Name) == nil {
			reply(nil, &rpcError{-32602, "unknown tool " + strconv.Quote(aiCut(p.Name, 60))})
			return
		}
		text, isError := s.call(r.Context(), ses, p.Name, p.Arguments)
		reply(map[string]any{
			"content": []map[string]string{{"type": "text", "text": text}},
			"isError": isError,
		}, nil)
	default:
		reply(nil, &rpcError{-32601, "method not found"})
	}
}

var reProtocol = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// call runs one tool. All errors are results with isError, so that the AI
// reads the text and can correct its call.
func (s *toolServer) call(ctx context.Context, ses *toolSession, name string, args json.RawMessage) (text string, isError bool) {
	ctx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	select {
	case ses.slots <- struct{}{}:
		defer func() { <-ses.slots }()
	case <-ctx.Done():
		return "Too many calls at the same time. Try again.", true
	}
	text, err := s.a.runTool(ctx, ses.ctxName, name, args)
	if err != nil {
		// An error text can have data of the cluster too.
		text, isError = aiCut(redactText(err.Error()), 2000), true
	}
	if f := s.st.onTool; f != nil {
		f(name, args, text, isError)
	}
	return text, isError
}

// ---- the tools ----

// toolArgs has the arguments of all tools. Each tool accepts only the ones
// in its schema.
type toolArgs struct {
	Pack          string   `json:"pack"`
	Kind          string   `json:"kind"`
	Namespace     string   `json:"namespace"`
	Name          string   `json:"name"`
	LabelSelector string   `json:"label_selector"`
	FieldSelector string   `json:"field_selector"`
	Limit         toolInt  `json:"limit"`
	WarningsOnly  toolBool `json:"warnings_only"`
	Pod           string   `json:"pod"`
	Container     string   `json:"container"`
	Previous      toolBool `json:"previous"`
	Tail          toolInt  `json:"tail"`
	Contains      string   `json:"contains"`
}

// A model sometimes writes 20 as "20", and true as "true".
type toolInt int

func (n *toolInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f != f || f > 1e9 || f < -1e9 {
		return fmt.Errorf("%s is not a number", s)
	}
	*n = toolInt(f)
	return nil
}

type toolBool bool

func (v *toolBool) UnmarshalJSON(b []byte) error {
	switch strings.Trim(string(b), `"`) {
	case "true":
		*v = true
	case "false", "", "null":
	default:
		return fmt.Errorf("%s is not true or false", b)
	}
	return nil
}

type toolParam struct {
	name, kind, about string
	required          bool
	enum              []string
}

type toolDef struct {
	name, about string
	params      []toolParam
	run         func(a *App, ctx context.Context, ctxName string, args toolArgs) (string, error)
}

const toolKindAbout = "The kind: the plural (pods), the short name (deploy), the Kind (Deployment), or the full key for a custom resource (certificates.cert-manager.io)"

var toolDefs = []toolDef{
	{
		name:  "list_findings",
		about: "List the active problems that the checks of Bunting found in the cluster, the most severe first. Start here for questions about the health, the security, the capacity or the upgrade of the cluster.",
		params: []toolParam{
			{name: "pack", kind: "string", about: "Only the findings of this group of checks", enum: packOrder},
		},
		run: (*App).toolFindings,
	},
	{
		name:  "list_kinds",
		about: "List all kinds of objects that the cluster has, with their keys and short names, also the custom resources.",
		run:   (*App).toolKinds,
	},
	{
		name:  "list_objects",
		about: "List the objects of one kind as a table, with the same columns as kubectl get.",
		params: []toolParam{
			{name: "kind", kind: "string", about: toolKindAbout, required: true},
			{name: "namespace", kind: "string", about: "Only this namespace. Without it, all namespaces"},
			{name: "label_selector", kind: "string", about: "For example app=api,tier!=web"},
			{name: "field_selector", kind: "string", about: "For example status.phase=Pending or spec.nodeName=node-1"},
			{name: "limit", kind: "integer", about: "The maximum number of rows, 1 to 500. The default is 100"},
		},
		run: (*App).toolObjects,
	},
	{
		name:  "get_object",
		about: "Read one object as YAML. The values of Secrets, ConfigMaps and environment variables are hidden.",
		params: []toolParam{
			{name: "kind", kind: "string", about: toolKindAbout, required: true},
			{name: "namespace", kind: "string", about: "The namespace of the object. Leave it out for a kind without namespaces"},
			{name: "name", kind: "string", about: "The name of the object", required: true},
		},
		run: (*App).toolObject,
	},
	{
		name:  "get_events",
		about: "Read the events of the cluster, the newest first. An event of a Deployment is often on its Pod or its ReplicaSet.",
		params: []toolParam{
			{name: "namespace", kind: "string", about: "Only this namespace. Without it, all namespaces"},
			{name: "kind", kind: "string", about: "Only events about objects of this kind"},
			{name: "name", kind: "string", about: "Only events about the object with this name"},
			{name: "warnings_only", kind: "boolean", about: "Leave out the normal events"},
		},
		run: (*App).toolEvents,
	},
	{
		name:  "get_capacity",
		about: "Read the CPU, the memory and the number of pods of the cluster and of each node: allocatable, requests, limits and usage. Also the containers that are near their limit.",
		run:   (*App).toolCapacity,
	},
	{
		name:  toolLogs,
		about: "Read the last lines of the log of a container. For a container that crashed, use previous.",
		params: []toolParam{
			{name: "pod", kind: "string", about: "The name of the pod", required: true},
			{name: "namespace", kind: "string", about: "The namespace of the pod", required: true},
			{name: "container", kind: "string", about: "The container. It is necessary if the pod has more than one"},
			{name: "previous", kind: "boolean", about: "Read the log of the last container that stopped"},
			{name: "tail", kind: "integer", about: "The number of lines, 1 to 500. The default is 100"},
			{name: "contains", kind: "string", about: "Only lines with this text, in small or capital letters"},
		},
		run: (*App).toolLogs,
	},
}

// toolLogs is the tool that exists only if the user lets the AI read logs.
const toolLogs = "get_logs"

func toolByName(name string) *toolDef {
	for i := range toolDefs {
		if toolDefs[i].name == name {
			return &toolDefs[i]
		}
	}
	return nil
}

func (a *App) logsAllowed(ctxName string) bool {
	return a.settings.Get().Insights.Clusters[ctxName].Logs
}

// toolList returns the tools of a cluster in the format of MCP.
func (a *App) toolList(ctxName string) []map[string]any {
	out := []map[string]any{}
	if a.aiAllowed(ctxName) != nil {
		return out
	}
	for _, t := range toolDefs {
		if t.name == toolLogs && !a.logsAllowed(ctxName) {
			continue
		}
		props := map[string]any{}
		required := []string{}
		for _, p := range t.params {
			prop := map[string]any{"type": p.kind, "description": p.about}
			if p.enum != nil {
				prop["enum"] = p.enum
			}
			props[p.name] = prop
			if p.required {
				required = append(required, p.name)
			}
		}
		out = append(out, map[string]any{
			"name":        t.name,
			"description": t.about,
			"inputSchema": map[string]any{
				"type": "object", "properties": props, "required": required, "additionalProperties": false,
			},
			"annotations": map[string]any{
				"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false,
			},
			// Without this, the CLI writes a long result to a file, and the
			// AI has no tool to read that file.
			"_meta": map[string]any{"anthropic/maxResultSizeChars": 2 * toolMaxResult},
		})
	}
	return out
}

// runTool checks the settings and the arguments, and runs one tool.
func (a *App) runTool(ctx context.Context, ctxName, name string, raw json.RawMessage) (string, error) {
	if err := a.aiAllowed(ctxName); err != nil {
		return "", err
	}
	t := toolByName(name)
	if t == nil {
		return "", fmt.Errorf("there is no tool %q", aiCut(name, 60))
	}
	if name == toolLogs && !a.logsAllowed(ctxName) {
		return "", errors.New("The user does not allow the AI to read logs in this cluster. The user can change this in the settings of Insights.")
	}
	args, err := parseToolArgs(t, raw)
	if err != nil {
		return "", err
	}
	logs := a.logsAllowed(ctxName)
	text, err := t.run(a, ctx, ctxName, args)
	if err != nil {
		return "", err
	}
	// The user can withdraw a permission while the tool reads.
	if err := a.aiAllowed(ctxName); err != nil {
		return "", err
	}
	if logs && !a.logsAllowed(ctxName) {
		return "", errors.New("The user does not allow the AI to read logs any more.")
	}
	return cutResult(text, name == toolLogs), nil
}

func parseToolArgs(t *toolDef, raw json.RawMessage) (toolArgs, error) {
	var args toolArgs
	if len(raw) == 0 || string(raw) == "null" {
		raw = json.RawMessage("{}")
	}
	var given map[string]json.RawMessage
	if json.Unmarshal(raw, &given) != nil {
		return args, errors.New("the arguments must be a JSON object")
	}
	names := []string{}
	for _, p := range t.params {
		names = append(names, p.name)
	}
	for k := range given {
		if !slices.Contains(names, k) {
			if len(names) == 0 {
				return args, fmt.Errorf("%s has no arguments", t.name)
			}
			return args, fmt.Errorf("%s has no argument %q. Its arguments are: %s", t.name, aiCut(k, 60), strings.Join(names, ", "))
		}
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return args, fmt.Errorf("a wrong argument: %v", err)
	}
	for _, p := range t.params {
		v, ok := given[p.name]
		if p.required && (!ok || string(v) == `""` || string(v) == "null") {
			return args, fmt.Errorf("the argument %q is missing", p.name)
		}
	}
	if args.Namespace != "" && !reNamespace.MatchString(args.Namespace) {
		return args, fmt.Errorf("%q is not a name of a namespace", aiCut(args.Namespace, 80))
	}
	// These names become a part of a URL. A name with a slash could reach
	// another path of the API server, for example the log of a pod.
	for _, n := range []string{args.Name, args.Pod, args.Container} {
		if n != "" && (!reObjectName.MatchString(n) || n == "." || n == "..") {
			return args, fmt.Errorf("%q is not a name of an object. Give only the name, without the kind and the namespace", aiCut(n, 80))
		}
	}
	if len(args.LabelSelector) > 1000 || len(args.FieldSelector) > 1000 || len(args.Contains) > 500 {
		return args, errors.New("an argument is too long")
	}
	return args, nil
}

var (
	reNamespace  = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?$`)
	reObjectName = regexp.MustCompile(`^[^/%?#\s\x00-\x1f,=]{1,253}$`)
)

// cutResult limits the size of a result. The newest lines of a log are at
// its end, so a log loses its start.
func cutResult(s string, keepEnd bool) string {
	if len(s) <= toolMaxResult {
		return s
	}
	const note = "[The result was longer than 40 KB and was cut here. Ask for less: one namespace, a selector, or a smaller limit.]"
	if keepEnd {
		s = s[len(s)-toolMaxResult:]
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
		return note + "\n" + strings.ToValidUTF8(s, "")
	}
	s = s[:toolMaxResult]
	if i := strings.LastIndexByte(s, '\n'); i > 0 {
		s = s[:i]
	}
	return strings.ToValidUTF8(s, "") + "\n" + note
}

// toolCluster returns the clients of a context. The user can disconnect a
// cluster while a conversation is open: then connect again.
func (a *App) toolCluster(ctxName string) (*Cluster, error) {
	if cl, err := a.cluster(ctxName); err == nil {
		return cl, nil
	}
	if _, err := a.Connect(ctxName, false); err != nil {
		return nil, err
	}
	return a.cluster(ctxName)
}

// findKind finds a kind by its key, its plural, its Kind or a short name.
// The kinds are in the order of the sidebar, so a built-in kind wins over a
// custom resource with the same name.
func findKind(kinds []Kind, s string) (Kind, error) {
	want := strings.ToLower(strings.TrimSpace(s))
	for _, match := range []func(k Kind) bool{
		func(k Kind) bool { return k.Key == want },
		func(k Kind) bool { return k.Resource == want },
		func(k Kind) bool { return strings.ToLower(k.Kind) == want },
		func(k Kind) bool { return slices.Contains(k.ShortNames, want) },
		// "Certificate.cert-manager.io" and "deployments.v1.apps".
		func(k Kind) bool {
			return k.Group != "" && (strings.ToLower(k.Kind)+"."+k.Group == want || k.Resource+"."+k.Version+"."+k.Group == want)
		},
	} {
		if i := slices.IndexFunc(kinds, match); i >= 0 {
			return kinds[i], nil
		}
	}
	var near []string
	for _, k := range kinds {
		if stem := strings.TrimSuffix(want, "s"); len(stem) >= 3 && strings.Contains(k.Key, stem) && len(near) < 8 {
			near = append(near, k.Key)
		}
	}
	msg := fmt.Sprintf("the cluster has no kind %q.", aiCut(s, 80))
	if near != nil {
		return Kind{}, errors.New(msg + " Similar kinds: " + strings.Join(near, ", "))
	}
	return Kind{}, errors.New(msg + " Use list_kinds to see all kinds")
}

func (a *App) toolFindings(_ context.Context, ctxName string, args toolArgs) (string, error) {
	if args.Pack != "" && !slices.Contains(packOrder, args.Pack) {
		return "", fmt.Errorf("pack must be one of: %s", strings.Join(packOrder, ", "))
	}
	r, err := a.GetInsights(ctxName)
	if err != nil {
		return "", err
	}
	note := ""
	if !a.logsAllowed(ctxName) {
		note = hideAppLogs(r)
	}
	return note + toolFindingsText(r, args.Pack), nil
}

// hideAppLogs removes the Apps pack from a report. Its findings have parts
// of the logs, and the user did not permit the AI to read logs. It returns a
// note for the AI if there was something to remove.
func hideAppLogs(r *InsightsReport) string {
	if r == nil {
		return ""
	}
	n := len(r.Findings)
	r.Findings = slices.DeleteFunc(r.Findings, func(f Finding) bool { return f.Pack == packApps })
	r.Packs = slices.DeleteFunc(r.Packs, func(p PackReport) bool { return p.Pack == packApps })
	if len(r.Findings) == n {
		return ""
	}
	return "There are also findings from the logs of the apps, but the user did not permit the AI to read logs.\n"
}

// toolFindingsText writes the active findings of a report, the most severe
// first.
func toolFindingsText(r *InsightsReport, pack string) string {
	if r == nil {
		return "There is no report for this cluster yet."
	}
	var b strings.Builder
	for _, p := range r.Packs {
		if pack != "" && p.Pack != pack {
			continue
		}
		switch {
		case !p.Enabled:
			fmt.Fprintf(&b, "The %s checks are off.\n", p.Pack)
		case p.LastRun == "":
			fmt.Fprintf(&b, "The %s checks did not run yet.\n", p.Pack)
		default:
			fmt.Fprintf(&b, "The %s checks ran at %s.\n", p.Pack, p.LastRun)
		}
		if p.Error != "" {
			fmt.Fprintf(&b, "Their last run had an error: %s\n", aiCut(redactText(p.Error), 300))
		}
		for _, s := range p.Skipped {
			fmt.Fprintf(&b, "Not checked: %s (%s)\n", s.Title, aiCut(redactText(s.Reason), 200))
		}
	}
	var active []Finding
	hidden := 0
	for _, f := range r.Findings {
		switch {
		case pack != "" && f.Pack != pack:
		case f.active():
			active = append(active, f)
		case f.ResolvedAt == "":
			hidden++
		}
	}
	slices.SortStableFunc(active, func(a, b Finding) int { return sevRank(b.Severity) - sevRank(a.Severity) })
	fmt.Fprintf(&b, "\n%d active findings", len(active))
	if hidden > 0 {
		fmt.Fprintf(&b, " (the user hid %d more)", hidden)
	}
	b.WriteString("\n")
	for _, f := range active {
		p := promptFindingOf(f, 10)
		fmt.Fprintf(&b, "\n[%s] %s (%s)\n", p.Severity, p.Title, f.Pack)
		if p.Detail != "" {
			fmt.Fprintf(&b, "  %s\n", p.Detail)
		}
		if len(p.Objects) > 0 {
			fmt.Fprintf(&b, "  Objects: %s", strings.Join(p.Objects, ", "))
			if more := p.ObjectCount - len(p.Objects); more > 0 {
				fmt.Fprintf(&b, " and %d more", more)
			}
			b.WriteString("\n")
		}
		for _, e := range p.Evidence {
			fmt.Fprintf(&b, "  Evidence: %s\n", e)
		}
		if p.FirstSeen != "" {
			fmt.Fprintf(&b, "  First seen: %s\n", p.FirstSeen)
		}
	}
	return strings.TrimSpace(b.String())
}

func (a *App) toolKinds(_ context.Context, ctxName string, _ toolArgs) (string, error) {
	cl, err := a.toolCluster(ctxName)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("KEY\tKIND\tSHORT NAMES\tNAMESPACED\n")
	for _, k := range cl.info.Kinds {
		fmt.Fprintf(&b, "%s\t%s\t%s\t%v\n", k.Key, k.Kind, strings.Join(k.ShortNames, ","), k.Namespaced)
	}
	return b.String(), nil
}

func (a *App) toolObjects(ctx context.Context, ctxName string, args toolArgs) (string, error) {
	cl, err := a.toolCluster(ctxName)
	if err != nil {
		return "", err
	}
	k, err := findKind(cl.info.Kinds, args.Kind)
	if err != nil {
		return "", err
	}
	if !k.Namespaced {
		args.Namespace = ""
	}
	limit := 100
	if args.Limit > 0 {
		limit = min(int(args.Limit), toolMaxRows)
	}
	page, cont, err := cl.listPage(ctx, k, TableRequest{
		Context: ctxName, Key: k.Key, Namespace: args.Namespace,
		LabelSelector: args.LabelSelector, FieldSelector: args.FieldSelector,
	}, "")
	if err != nil {
		return "", errors.New(apiErrorText(err))
	}
	where := ""
	if k.Namespaced {
		where = " in all namespaces"
		if args.Namespace != "" {
			where = " in the namespace " + args.Namespace
		}
	}
	if len(page.Rows) == 0 {
		return fmt.Sprintf("There are no %s%s that match.", k.Key, where), nil
	}
	total := len(page.Rows) + int(page.remaining)
	count := strconv.Itoa(total)
	if cont != "" && page.remaining == 0 {
		count = "more than " + count
	}
	rows := page.Rows[:min(limit, len(page.Rows))]
	return fmt.Sprintf("%s%s: %s objects, %d shown\n", k.Key, where, count, len(rows)) +
		toolTableText(page.Columns, rows, k.Namespaced && args.Namespace == ""), nil
}

// toolTableText writes rows with a tab between the cells. Columns without a
// value in all rows are left out.
func toolTableText(cols []Column, rows []Row, namespace bool) string {
	cell := func(r Row, i int) string {
		if i >= len(r.Cells) || r.Cells[i] == nil {
			return ""
		}
		v := redactCell(cols[i].Name, r.Cells[i])
		s := ""
		switch v := v.(type) {
		case string:
			s = v
		case float64:
			s = strconv.FormatFloat(v, 'f', -1, 64)
		default:
			s = fmt.Sprint(v)
		}
		return aiCut(strings.Join(strings.Fields(s), " "), 400)
	}
	var used []int
	for i := range cols {
		if slices.ContainsFunc(rows, func(r Row) bool { c := cell(r, i); return c != "" && c != "<none>" }) {
			used = append(used, i)
		}
	}
	var b strings.Builder
	var line []string
	flush := func() {
		b.WriteString(strings.Join(line, "\t") + "\n")
		line = line[:0]
	}
	if namespace {
		line = append(line, "NAMESPACE")
	}
	for _, i := range used {
		line = append(line, strings.ToUpper(cols[i].Name))
	}
	flush()
	for _, r := range rows {
		if namespace {
			line = append(line, r.Namespace)
		}
		for _, i := range used {
			line = append(line, cell(r, i))
		}
		flush()
	}
	return b.String()
}

func (a *App) toolObject(ctx context.Context, ctxName string, args toolArgs) (string, error) {
	cl, err := a.toolCluster(ctxName)
	if err != nil {
		return "", err
	}
	k, err := findKind(cl.info.Kinds, args.Kind)
	if err != nil {
		return "", err
	}
	var obj map[string]any
	if k.Namespaced {
		if args.Namespace == "" {
			return "", fmt.Errorf("%s are in namespaces: give the namespace of %s", k.Key, args.Name)
		}
		u, err := cl.dyn.Resource(k.gvr()).Namespace(args.Namespace).Get(ctx, args.Name, metav1.GetOptions{})
		if err != nil {
			return "", errors.New(apiErrorText(err))
		}
		obj = u.Object
	} else {
		u, err := cl.dyn.Resource(k.gvr()).Get(ctx, args.Name, metav1.GetOptions{})
		if err != nil {
			return "", errors.New(apiErrorText(err))
		}
		obj = u.Object
	}
	redactObject(obj)
	if !a.logsAllowed(ctxName) {
		dropLogMessages(obj)
	}
	b, err := yaml.Marshal(obj)
	return string(b), err
}

// dropLogMessages removes the termination messages of the containers of a pod.
// A container can write anything there, and Kubernetes can put the end of the
// log there. The messages of Kubernetes itself stay.
func dropLogMessages(obj map[string]any) {
	status, _ := obj["status"].(map[string]any)
	for _, list := range []string{"initContainerStatuses", "containerStatuses", "ephemeralContainerStatuses"} {
		all, _ := status[list].([]any)
		for _, one := range all {
			c, _ := one.(map[string]any)
			for _, when := range []string{"state", "lastState"} {
				st, _ := c[when].(map[string]any)
				t, _ := st["terminated"].(map[string]any)
				if t["message"] == nil || runtimeMessage(fmt.Sprint(t["reason"])) {
					continue
				}
				t["message"] = "(hidden: the user does not allow the AI to read logs)"
			}
		}
	}
}

func (a *App) toolEvents(ctx context.Context, ctxName string, args toolArgs) (string, error) {
	cl, err := a.toolCluster(ctxName)
	if err != nil {
		return "", err
	}
	k, err := cl.kind(eventsKey)
	if err != nil {
		return "", err
	}
	var fields []string
	if args.Kind != "" {
		of, err := findKind(cl.info.Kinds, args.Kind)
		if err != nil {
			return "", err
		}
		fields = append(fields, "involvedObject.kind="+of.Kind)
	}
	if args.Name != "" {
		fields = append(fields, "involvedObject.name="+args.Name)
	}
	if args.WarningsOnly {
		fields = append(fields, "type=Warning")
	}
	req := TableRequest{
		Context: ctxName, Key: eventsKey, Namespace: args.Namespace,
		FieldSelector: strings.Join(fields, ","), IncludeObject: true,
	}
	// The server does not sort the events by time. So read many of them, and
	// then sort.
	var events []*eventView
	cont, more := "", false
	for range toolEventPages {
		page, next, err := cl.listPage(ctx, k, req, cont)
		if err != nil {
			return "", errors.New(apiErrorText(err))
		}
		for _, r := range page.Rows {
			if ev, ok := r.Object.(*eventView); ok {
				events = append(events, ev)
			}
		}
		cont = next
		if more = cont != ""; !more {
			break
		}
	}
	if len(events) == 0 {
		return "There are no events that match. Kubernetes keeps events for about one hour.", nil
	}
	sort.SliceStable(events, func(i, j int) bool { return toolEventTime(events[i]).After(toolEventTime(events[j])) })
	var b strings.Builder
	fmt.Fprintf(&b, "%d events, %d shown, the newest first\n", len(events), min(len(events), toolMaxEvents))
	if more {
		b.WriteString("The cluster has more events than this tool reads. Give a namespace or an object.\n")
	}
	b.WriteString("LAST SEEN\tTYPE\tREASON\tOBJECT\tCOUNT\tMESSAGE\n")
	for _, ev := range events[:min(len(events), toolMaxEvents)] {
		obj := ""
		if o := ev.InvolvedObject; o != nil {
			obj = aiRefText(ObjectRef{Kind: o.Kind, Namespace: o.Namespace, Name: o.Name})
		}
		count := ev.Count
		if ev.Series != nil {
			count = max(count, ev.Series.Count)
		}
		msg := aiCut(strings.Join(strings.Fields(redactText(ev.Message)), " "), 600)
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%d\t%s\n", rfc3339(toolEventTime(ev)), ev.Type, redactText(ev.Reason), obj, max(count, 1), msg)
	}
	return b.String(), nil
}

func toolEventTime(ev *eventView) time.Time {
	if ev.Series != nil {
		if t, err := time.Parse(time.RFC3339Nano, ev.Series.LastObservedTime); err == nil {
			return t
		}
	}
	for _, s := range []string{ev.LastTimestamp, ev.EventTime, ev.FirstTimestamp} {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func (a *App) toolCapacity(_ context.Context, ctxName string, _ toolArgs) (string, error) {
	if _, err := a.toolCluster(ctxName); err != nil {
		return "", err
	}
	s, err := a.ResourceSummary(ctxName)
	if err != nil {
		return "", err
	}
	return toolCapacityText(s), nil
}

func toolCapacityText(s *Summary) string {
	var b strings.Builder
	line := func(name string, cpu, mem, pods Amount) {
		fmt.Fprintf(&b, "%s\n", name)
		fmt.Fprintf(&b, "  CPU: %s, limits %s%s\n", aiAmountText(cpu.Requests, cpu.Usage, cpu.Allocatable, s.MetricsAvailable, aiCPUText), aiCPUText(cpu.Limits), aiPercentText(cpu.Limits, cpu.Allocatable))
		fmt.Fprintf(&b, "  Memory: %s, limits %s%s\n", aiAmountText(mem.Requests, mem.Usage, mem.Allocatable, s.MetricsAvailable, aiMemText), aiMemText(mem.Limits), aiPercentText(mem.Limits, mem.Allocatable))
		fmt.Fprintf(&b, "  Pods: %.0f of %.0f\n", pods.Requests, pods.Allocatable)
	}
	line(fmt.Sprintf("Cluster (%d nodes)", len(s.Nodes)), s.CPU, s.Memory, s.Pods)
	if !s.MetricsAvailable {
		b.WriteString(s.MetricsError + "\n")
	}
	for _, n := range s.Nodes {
		state := "ready"
		if !n.Ready {
			state = "NOT READY"
		}
		if n.Roles != "" {
			state += ", " + n.Roles
		}
		line(fmt.Sprintf("node/%s (%s)", n.Name, state), n.CPU, n.Memory, n.Pods)
	}
	if len(s.Hot) > 0 {
		b.WriteString("Containers that use 95% of a limit or more:\n")
		for _, h := range s.Hot {
			unit := aiMemText
			if h.Resource == "cpu" {
				unit = aiCPUText
			}
			fmt.Fprintf(&b, "  pod/%s/%s container %s: %s %s of %s\n", h.Namespace, h.Pod, h.Container, h.Resource, unit(h.Usage), unit(h.Limit))
		}
	}
	return b.String()
}

func (a *App) toolLogs(ctx context.Context, ctxName string, args toolArgs) (string, error) {
	cl, err := a.toolCluster(ctxName)
	if err != nil {
		return "", err
	}
	tail := 100
	if args.Tail > 0 {
		tail = min(int(args.Tail), toolMaxLogTail)
	}
	read := int64(tail)
	if args.Contains != "" {
		read = toolLogScan
	}
	stream, err := cl.cs.CoreV1().Pods(args.Namespace).GetLogs(args.Pod, &corev1.PodLogOptions{
		Container: args.Container, Previous: bool(args.Previous), Timestamps: true, TailLines: &read,
	}).Stream(ctx)
	if err != nil {
		return "", errors.New(apiErrorText(err))
	}
	defer stream.Close()
	var lines []string
	size := 0
	err = readLines(stream, toolMaxLogLine+redactMargin, func(line string, cut bool) {
		line = redactAndCut(line, toolMaxLogLine, cut)
		lines = append(lines, line)
		size += len(line)
		for size > toolMaxLogBytes {
			size -= len(lines[0])
			lines = lines[1:]
		}
	})
	if err != nil && len(lines) == 0 {
		return "", errors.New(friendlyError(err))
	}
	return toolLogText(lines, args.Contains, tail), nil
}

// toolLogText hides the credentials and then searches. In the other order, the
// search could tell the AI if a hidden value has some text.
func toolLogText(lines []string, contains string, tail int) string {
	if len(lines) == 0 {
		return "The log is empty."
	}
	text := redactText(strings.Join(lines, "\n"))
	if contains == "" {
		return text
	}
	want := strings.ToLower(contains)
	var found []string
	for _, l := range strings.Split(text, "\n") {
		if strings.Contains(strings.ToLower(l), want) {
			found = append(found, l)
		}
	}
	if len(found) == 0 {
		return fmt.Sprintf("The last %d lines of the log do not have this text.", len(lines))
	}
	head := fmt.Sprintf("%d of the last %d lines have this text", len(found), len(lines))
	if len(found) > tail {
		found = found[len(found)-tail:]
		head += fmt.Sprintf(", the newest %d are shown", tail)
	}
	return head + "\n" + strings.Join(found, "\n")
}

// toolDetail describes a tool call for the user, for example
// "deployment shop/api".
func toolDetail(name string, input json.RawMessage) string {
	var args toolArgs
	_ = json.Unmarshal(input, &args)
	in := func(what string) string {
		if args.Namespace == "" {
			return strings.TrimSpace(what + " in all namespaces")
		}
		return strings.TrimSpace(what + " in " + args.Namespace)
	}
	object := func(ns, name string) string {
		if ns == "" {
			return name
		}
		return ns + "/" + name
	}
	var s string
	switch name {
	case "list_findings":
		s = args.Pack
	case "list_objects":
		s = in(strings.ToLower(args.Kind))
		if sel := strings.Trim(args.LabelSelector+","+args.FieldSelector, ","); sel != "" {
			s += " with " + sel
		}
	case "get_object":
		s = strings.ToLower(args.Kind) + " " + object(args.Namespace, args.Name)
	case "get_events":
		if args.Name != "" {
			s = strings.TrimSpace(strings.ToLower(args.Kind) + " " + object(args.Namespace, args.Name))
		} else {
			s = in(strings.ToLower(args.Kind))
		}
	case toolLogs:
		s = object(args.Namespace, args.Pod)
		if args.Container != "" {
			s += ", container " + args.Container
		}
		if args.Previous {
			s += ", previous"
		}
	}
	return aiCut(string(bytes.ToValidUTF8([]byte(s), nil)), 160)
}
