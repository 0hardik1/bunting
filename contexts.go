package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// ContextInfo describes one context from the kubeconfig files.
type ContextInfo struct {
	Name      string `json:"name"`
	Cluster   string `json:"cluster"`
	User      string `json:"user"`
	Namespace string `json:"namespace"`
	Server    string `json:"server"`
	Current   bool   `json:"current"`
	Auth      string `json:"auth"`
	Provider  string `json:"provider"`
	Source    string `json:"source"`
}

// ContextList is the result of ListContexts.
type ContextList struct {
	Contexts []ContextInfo `json:"contexts"`
	Files    []string      `json:"files"`
	Error    string        `json:"error"`
}

// ProbeResult tells if the API server of a context answers.
type ProbeResult struct {
	Context   string `json:"context"`
	Reachable bool   `json:"reachable"`
	Version   string `json:"version"`
	LatencyMs int64  `json:"latencyMs"`
	Error     string `json:"error"`
}

func (a *App) loadingRules() *clientcmd.ClientConfigLoadingRules {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	extra := a.settings.Get().KubeconfigPaths
	if len(extra) > 0 {
		var paths []string
		seen := map[string]bool{}
		for _, p := range append(rules.GetLoadingPrecedence(), extra...) {
			p = expandHome(p)
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			paths = append(paths, p)
		}
		rules.Precedence = paths
		rules.ExplicitPath = ""
	}
	return rules
}

func expandHome(p string) string {
	p = strings.TrimSpace(p)
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func (a *App) rawKubeconfig() (*clientcmdapi.Config, *clientcmd.ClientConfigLoadingRules, error) {
	rules := a.loadingRules()
	cfg, err := rules.Load()
	return cfg, rules, err
}

// ListContexts reads all kubeconfig files and returns their contexts.
func (a *App) ListContexts() ContextList {
	<-a.envReady
	cfg, rules, err := a.rawKubeconfig()
	res := ContextList{Contexts: []ContextInfo{}}
	for _, f := range rules.GetLoadingPrecedence() {
		if _, statErr := os.Stat(f); statErr == nil {
			res.Files = append(res.Files, f)
		}
	}
	if err != nil {
		res.Error = err.Error()
	}
	if cfg == nil {
		return res
	}
	for name, c := range cfg.Contexts {
		info := ContextInfo{
			Name:      name,
			Cluster:   c.Cluster,
			User:      c.AuthInfo,
			Namespace: c.Namespace,
			Current:   name == cfg.CurrentContext,
			Source:    c.LocationOfOrigin,
		}
		if cl, ok := cfg.Clusters[c.Cluster]; ok {
			info.Server = cl.Server
		}
		var execCmd string
		if u, ok := cfg.AuthInfos[c.AuthInfo]; ok {
			switch {
			case u.Exec != nil:
				execCmd = filepath.Base(u.Exec.Command)
				info.Auth = "Exec plugin: " + execCmd
			case u.AuthProvider != nil:
				info.Auth = "Auth provider: " + u.AuthProvider.Name
			case u.Token != "" || u.TokenFile != "":
				info.Auth = "Bearer token"
			case len(u.ClientCertificateData) > 0 || u.ClientCertificate != "":
				info.Auth = "Client certificate"
			case u.Username != "":
				info.Auth = "Basic auth"
			default:
				info.Auth = "None"
			}
		}
		info.Provider = detectProvider(name, info.Server, execCmd)
		res.Contexts = append(res.Contexts, info)
	}
	sort.Slice(res.Contexts, func(i, j int) bool { return res.Contexts[i].Name < res.Contexts[j].Name })
	return res
}

func detectProvider(name, server, execCmd string) string {
	n := strings.ToLower(name)
	s := strings.ToLower(server)
	switch {
	case n == "docker-desktop" || strings.Contains(s, "kubernetes.docker.internal"):
		return "Docker Desktop"
	case strings.HasPrefix(n, "kind-"):
		return "kind"
	case strings.HasPrefix(n, "k3d-"):
		return "k3d"
	case n == "minikube" || strings.Contains(n, "minikube"):
		return "minikube"
	case n == "orbstack":
		return "OrbStack"
	case n == "rancher-desktop":
		return "Rancher Desktop"
	case strings.HasPrefix(n, "colima"):
		return "Colima"
	case strings.Contains(n, "microk8s"):
		return "MicroK8s"
	case strings.Contains(s, ".eks.amazonaws.com") || execCmd == "aws" || execCmd == "aws-iam-authenticator":
		return "EKS"
	case strings.Contains(s, ".azmk8s.io") || execCmd == "kubelogin":
		return "AKS"
	case strings.HasPrefix(n, "gke_") || execCmd == "gke-gcloud-auth-plugin":
		return "GKE"
	case strings.Contains(s, "openshift") || execCmd == "oc":
		return "OpenShift"
	}
	return ""
}

// restConfigFor builds a client config for one context. It never writes to
// the kubeconfig files.
func (a *App) restConfigFor(name string) (*rest.Config, string, error) {
	rules := a.loadingRules()
	cc := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{CurrentContext: name})
	cfg, err := cc.ClientConfig()
	if err != nil {
		return nil, "", err
	}
	ns, _, _ := cc.Namespace()
	cfg.QPS = 50
	cfg.Burst = 100
	cfg.WarningHandler = rest.NoWarnings{}
	cfg.UserAgent = "bunting"
	return cfg, ns, nil
}

// ProbeContexts checks each context in parallel and sends one "probe" event
// for each result. The probe sends no credentials: it asks the API server
// for /version anonymously. This way no exec plugin runs and no browser
// login opens. A 401 or 403 answer still proves that the server is up.
func (a *App) ProbeContexts(names []string) {
	<-a.envReady
	cfg, _, err := a.rawKubeconfig()
	if err != nil && cfg == nil {
		return
	}
	var wg sync.WaitGroup
	for _, name := range names {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			r := probeContext(cfg, name)
			a.emit("probe", r)
		}(name)
	}
	wg.Wait()
}

func probeContext(cfg *clientcmdapi.Config, name string) ProbeResult {
	res := ProbeResult{Context: name}
	c, ok := cfg.Contexts[name]
	if !ok {
		res.Error = "Context not found"
		return res
	}
	cl, ok := cfg.Clusters[c.Cluster]
	if !ok || cl.Server == "" {
		res.Error = "Cluster entry has no server"
		return res
	}
	rc := &rest.Config{
		Host:    cl.Server,
		Timeout: 4 * time.Second,
		TLSClientConfig: rest.TLSClientConfig{
			Insecure:   cl.InsecureSkipTLSVerify,
			ServerName: cl.TLSServerName,
			CAData:     cl.CertificateAuthorityData,
			CAFile:     cl.CertificateAuthority,
		},
	}
	if cl.ProxyURL != "" {
		if u, err := url.Parse(cl.ProxyURL); err == nil {
			rc.Proxy = http.ProxyURL(u)
		}
	}
	hc, err := rest.HTTPClientFor(rc)
	if err != nil {
		res.Error = friendlyError(err)
		return res
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(cl.Server, "/")+"/version", nil)
	start := time.Now()
	resp, err := hc.Do(req)
	res.LatencyMs = time.Since(start).Milliseconds()
	if err != nil {
		res.Error = friendlyError(err)
		return res
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == 200:
		var v struct {
			GitVersion string `json:"gitVersion"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&v)
		res.Reachable = true
		res.Version = v.GitVersion
	case resp.StatusCode == 401 || resp.StatusCode == 403:
		res.Reachable = true
	default:
		res.Error = fmt.Sprintf("Server answered %d", resp.StatusCode)
	}
	return res
}

// friendlyError turns a client error into one short sentence.
func friendlyError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "No answer from the API server in time"
	}
	msg := err.Error()
	l := strings.ToLower(msg)
	switch {
	case strings.Contains(l, "connection refused"):
		return "Connection refused. The cluster is probably stopped."
	case strings.Contains(l, "no such host"):
		return "Host not found. Check the server address or your VPN."
	case strings.Contains(l, "deadline exceeded") || strings.Contains(l, "timeout") || strings.Contains(l, "i/o timeout"):
		return "No answer from the API server in time"
	case strings.Contains(l, "x509") || strings.Contains(l, "certificate"):
		return "TLS certificate error: " + lastPart(msg)
	case strings.Contains(l, "executable file not found") || strings.Contains(l, "exec: "):
		return "Auth plugin failed: " + lastPart(msg)
	case strings.Contains(l, "unauthorized"):
		return "The API server rejected the credentials"
	case strings.Contains(l, "forbidden"):
		return "Access denied: " + lastPart(msg)
	case strings.Contains(l, "network is unreachable"):
		return "Network is unreachable"
	}
	if len(msg) > 220 {
		msg = msg[:220] + "…"
	}
	return msg
}

func lastPart(msg string) string {
	parts := strings.Split(msg, ": ")
	s := parts[len(parts)-1]
	if len(parts) >= 2 {
		s = parts[len(parts)-2] + ": " + s
	}
	if len(s) > 180 {
		s = s[:180] + "…"
	}
	return s
}
