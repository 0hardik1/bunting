package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// apiServer answers with fixed JSON texts. A path without a text is an empty
// list. The status of a path can be changed.
type apiServer struct {
	mu     sync.Mutex
	bodies map[string]string
	status map[string]int
	seen   []string
}

func (s *apiServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = append(s.seen, r.URL.String())
	code := s.status[r.URL.Path]
	if code == 0 {
		code = s.status["*"]
	}
	w.Header().Set("Content-Type", "application/json")
	if code != 0 {
		reason := map[int]string{401: "Unauthorized", 403: "Forbidden", 404: "NotFound", 503: "ServiceUnavailable"}[code]
		w.WriteHeader(code)
		fmt.Fprintf(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":%q,"code":%d,"message":"no"}`, reason, code)
		return
	}
	body, ok := s.bodies[r.URL.Path]
	if !ok {
		body = `{"items":[]}`
	}
	_, _ = io.WriteString(w, body)
}

func newAPIServer() *apiServer {
	return &apiServer{status: map[string]int{}, bodies: map[string]string{"/version": `{"gitVersion":"v1.36.2"}`, "/metrics": "# TYPE zzz counter\n"}}
}

func collect(t *testing.T, s *apiServer, packs ...string) (*snapshot, error) {
	t.Helper()
	a, _ := fakeCluster(t, s)
	return a.clusters["test"].collectSnapshot(t.Context(), packs)
}

const plantedSecret = "hunter2-planted"

// testCert makes a certificate for shop.example.com.
func testCert(t *testing.T, end time.Time) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "shop.example.com"}, DNSNames: []string{"shop.example.com"}, NotBefore: end.Add(-time.Hour), NotAfter: end}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func TestCollectSnapshotKeepsNoSecrets(t *testing.T) {
	srv := newAPIServer()
	template := `{"metadata":{"labels":{"app":"api"},"annotations":{"x":"PLANTED"}},"spec":{"containers":[{"name":"api","image":"api:1","command":["PLANTED"],"args":["PLANTED"],
		"env":[{"name":"DB_PASSWORD","value":"PLANTED"}],"livenessProbe":{"exec":{"command":["PLANTED"]}},"lifecycle":{"preStop":{"exec":{"command":["PLANTED"]}}}}]}}`
	annotations := `"annotations":{"kubectl.kubernetes.io/last-applied-configuration":"PLANTED","deployment.kubernetes.io/revision":"3"}`
	srv.bodies["/apis/apps/v1/deployments"] = `{"items":[{"metadata":{"namespace":"shop","name":"api",` + annotations + `},"spec":{"template":` + template + `}}]}`
	srv.bodies["/apis/apps/v1/replicasets"] = `{"items":[{"metadata":{"namespace":"shop","name":"api-1",` + annotations + `,"ownerReferences":[{"apiVersion":"apps/v1","kind":"Deployment","name":"api","controller":true}]},"spec":{"template":` + template + `}}]}`
	srv.bodies["/apis/batch/v1/cronjobs"] = `{"items":[{"metadata":{"namespace":"shop","name":"night"},"spec":{"jobTemplate":{"spec":{"template":` + template + `}}}}]}`
	srv.bodies["/api/v1/pods"] = `{"items":[{"metadata":{"namespace":"shop","name":"api-1-x",` + annotations + `},"spec":{"containers":[{"name":"api","env":[{"name":"DB_PASSWORD","value":"PLANTED"}]}]},
		"status":{"containerStatuses":[{"name":"api","lastState":{"terminated":{"exitCode":1,"message":"PLANTED"}}}]}}]}`
	end := time.Now().Add(72 * time.Hour).Truncate(time.Second)
	srv.bodies["/api/v1/secrets"] = `{"items":[
		{"type":"kubernetes.io/tls","metadata":{"namespace":"shop","name":"tls","annotations":{"cert-manager.io/certificate-name":"shop"}},"data":{"tls.crt":"` + testCert(t, end) + `","tls.key":"` + base64.StdEncoding.EncodeToString([]byte("PLANTED")) + `"}},
		{"type":"kubernetes.io/tls","metadata":{"namespace":"shop","name":"empty"},"data":{"tls.crt":""}},
		{"type":"Opaque","metadata":{"namespace":"shop","name":"db"},"data":{"password":"` + base64.StdEncoding.EncodeToString([]byte("PLANTED")) + `"}}]}`
	for path, body := range srv.bodies {
		srv.bodies[path] = strings.ReplaceAll(body, "PLANTED", plantedSecret)
	}
	s, err := collect(t, srv, packOrder...)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.failed) > 0 {
		t.Errorf("failed sources: %v", s.failed)
	}
	parts := []any{s.pods, s.deployments, s.cronJobs, s.replicaSets, s.certs}
	b, err := json.Marshal(parts)
	if err != nil {
		t.Fatal(err)
	}
	if text := string(b) + fmt.Sprintf("%+v", s); strings.Contains(text, plantedSecret) {
		t.Errorf("the snapshot has a secret value: %s", text)
	}
	if len(s.certs) != 1 || s.certs[0].subject != "shop.example.com" || !s.certs[0].notAfter.Equal(end) || s.certs[0].certManager != "shop" {
		t.Errorf("got certificates %+v", s.certs)
	}
	if len(s.replicaSets) != 1 || s.replicaSets[0].revision != 3 || s.replicaSets[0].owner.Name != "api" {
		t.Errorf("got ReplicaSets %+v", s.replicaSets)
	}
	if !slices.ContainsFunc(srv.seen, func(u string) bool {
		return strings.HasPrefix(u, "/api/v1/secrets?") && strings.Contains(u, "fieldSelector=type%3Dkubernetes.io%2Ftls")
	}) {
		t.Error("the list of Secrets has no selector for TLS")
	}
}

func TestCollectSnapshotReadsOnlyWhatThePacksNeed(t *testing.T) {
	srv := newAPIServer()
	srv.bodies["/api/v1/namespaces"] = `{"items":[{"metadata":{"name":"kube-system","uid":"u-1"}}]}`
	s, err := collect(t, srv, packUpgrade)
	if err != nil {
		t.Fatal(err)
	}
	if s.clusterUID() != "u-1" || s.stats().Version != "v1.36.2" || s.stats().Namespaces != 1 {
		t.Errorf("got uid %q, stats %+v", s.clusterUID(), s.stats())
	}
	for _, u := range srv.seen {
		if strings.Contains(u, "secrets") || strings.Contains(u, "events") || strings.Contains(u, "roles") {
			t.Errorf("the upgrade pack does not need %s", u)
		}
	}
	if len(srv.seen) != len(sourcesFor([]string{packUpgrade}))+1 {
		t.Errorf("got the requests %v", srv.seen)
	}
}

func TestCollectSnapshotWithFailedLists(t *testing.T) {
	srv := newAPIServer()
	srv.status["/api/v1/secrets"] = 403
	srv.status["/api/v1/namespaces"] = 403
	srv.bodies["/api/v1/namespaces/kube-system"] = `{"metadata":{"name":"kube-system","uid":"u-1"}}`
	srv.status["/apis/autoscaling/v2/horizontalpodautoscalers"] = 404
	srv.status["/apis/metrics.k8s.io/v1beta1/nodes"] = 404
	// The metrics server can reject the API server. The user is signed in.
	srv.status["/apis/metrics.k8s.io/v1beta1/pods"] = 401
	srv.status["/metrics"] = 403
	s, err := collect(t, srv, packOrder...)
	if err != nil {
		t.Fatal(err)
	}
	if s.clusterUID() != "u-1" {
		t.Errorf("got uid %q", s.clusterUID())
	}
	if s.stats().MetricsAvailable {
		t.Error("the metrics are not available")
	}
	reasons := map[string]string{}
	done := []string{}
	for _, pack := range packOrder {
		res := runChecks(s, pack, testOptions())
		done = append(done, res.Done...)
		for _, sk := range res.Skipped {
			reasons[sk.Check] = sk.Reason
		}
	}
	for id, want := range map[string]string{
		"cert-expiry":       "Your user cannot list the secrets",
		"stuck-terminating": "Your user cannot list the namespaces",
		"near-memory-limit": "Could not read the pod metrics",
		"removed-apis":      "/metrics",
	} {
		if !strings.Contains(reasons[id], want) {
			t.Errorf("%s: got the reason %q, want %q", id, reasons[id], want)
		}
	}
	// Without the API there can be no autoscaler, so there is no problem.
	if !slices.Contains(done, "hpa-at-max") {
		t.Error("hpa-at-max must run when the API is not installed")
	}
}

func TestCollectSnapshotErrors(t *testing.T) {
	check := func(name string, err error, auth bool, msg string) {
		t.Helper()
		var ce *collectError
		if !errors.As(err, &ce) {
			t.Errorf("%s: got %v", name, err)
			return
		}
		if ce.Auth != auth || !strings.Contains(ce.Msg, msg) {
			t.Errorf("%s: got %+v", name, ce)
		}
	}
	srv := newAPIServer()
	srv.status["*"] = 401
	_, err := collect(t, srv, packOps)
	check("rejected", err, true, "rejected the credentials")
	if len(srv.seen) != 1 {
		t.Errorf("got %d requests after a 401, want 1", len(srv.seen))
	}

	// The token ends while the lists run.
	srv = newAPIServer()
	srv.status["/api/v1/pods"] = 401
	_, err = collect(t, srv, packOps)
	check("rejected later", err, true, "rejected the credentials")

	srv = newAPIServer()
	srv.status["*"] = 503
	_, err = collect(t, srv, packOps)
	check("no lists", err, false, "")

	// A user without rights has a snapshot, and all checks are skipped.
	srv = newAPIServer()
	srv.status["*"] = 403
	s, err := collect(t, srv, packOrder...)
	if err != nil {
		t.Errorf("no rights: %v", err)
	} else if res := runChecks(s, packOps, testOptions()); len(res.Done) != 0 || len(res.Skipped) != len(packChecks[packOps]) {
		t.Errorf("no rights: done %v", res.Done)
	}

	a, _ := fakeCluster(t, newAPIServer())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = a.clusters["test"].collectSnapshot(ctx, packOrder)
	check("stopped", err, false, "stopped")

	down := httptest.NewServer(newAPIServer())
	down.Close()
	_, err = clusterFor(t, &rest.Config{Host: down.URL}).collectSnapshot(t.Context(), []string{packOps})
	check("unreachable", err, false, "refused")
}

func clusterFor(t *testing.T, cfg *rest.Config) *Cluster {
	t.Helper()
	rawCfg := rest.CopyConfig(cfg)
	rawCfg.GroupVersion = &schema.GroupVersion{}
	rawCfg.APIPath = "/"
	rawCfg.NegotiatedSerializer = scheme.Codecs.WithoutConversion()
	raw, err := rest.UnversionedRESTClientFor(rawCfg)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return &Cluster{name: "test", cfg: cfg, raw: raw, cs: cs, info: &ClusterInfo{Context: "test"}}
}

// An auth plugin can open a browser. It must not run again for each list.
func TestCollectSnapshotRunsAFailedAuthPluginOnce(t *testing.T) {
	dir := t.TempDir()
	runs := filepath.Join(dir, "runs")
	plugin := filepath.Join(dir, "plugin")
	if err := os.WriteFile(plugin, []byte("#!/bin/sh\necho run >> '"+runs+"'\necho 'please log in' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(newAPIServer())
	defer srv.Close()
	cfg := &rest.Config{Host: srv.URL, TLSClientConfig: rest.TLSClientConfig{Insecure: true}, ExecProvider: &clientcmdapi.ExecConfig{
		Command: plugin, APIVersion: "client.authentication.k8s.io/v1", InteractiveMode: clientcmdapi.NeverExecInteractiveMode,
	}}
	_, err := clusterFor(t, cfg).collectSnapshot(t.Context(), packOrder)
	var ce *collectError
	if !errors.As(err, &ce) || !ce.Auth || !strings.HasPrefix(ce.Msg, "Auth plugin failed: ") {
		t.Errorf("got %v", err)
	}
	b, _ := os.ReadFile(runs)
	if n := strings.Count(string(b), "run"); n != 1 {
		t.Errorf("the plugin ran %d times, want 1", n)
	}
}

func TestReadDeprecatedAPIs(t *testing.T) {
	text := "# HELP apiserver_audit_event_total x\n# TYPE apiserver_audit_event_total counter\napiserver_audit_event_total 3\n" +
		"# TYPE apiserver_requested_deprecated_apis gauge\n" +
		`apiserver_requested_deprecated_apis{group="",removed_release="",resource="endpoints",subresource="",version="v1"} 1` + "\n" +
		`apiserver_requested_deprecated_apis{group="policy",removed_release="1.25",resource="podsecuritypolicies",subresource="",version="v1beta1"} 1` + "\n"
	// The rest of the metrics is not necessary.
	r := &countingReader{r: io.MultiReader(strings.NewReader(text+"# TYPE apiserver_sli counter\n"), strings.NewReader(strings.Repeat("x 1\n", 1<<20)))}
	got, err := readDeprecatedAPIs(r, maxMetricsBytes)
	if err != nil {
		t.Fatal(err)
	}
	if want := []deprecatedAPI{{"policy", "v1beta1", "podsecuritypolicies", "", "1.25"}}; !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
	if r.n > 1<<17 {
		t.Errorf("read %d bytes after the metric", r.n)
	}
	if _, err := readDeprecatedAPIs(strings.NewReader(strings.Repeat("a 1\n", 1000)), 100); !errors.Is(err, errMetricsTooLarge) {
		t.Errorf("got %v for an answer that is too large", err)
	}
}

type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

func TestEnvMarker(t *testing.T) {
	for value, want := range map[string]string{
		"hunter2": envLiteral, "postgres://u:p@h/db": envURLPassword, "https://example.com/login": "", "/run/secret": "", "true": "", "3600": "", "30s": "",
		"$(OTHER)": "", "postgres://u:$(PW)@h/db": "", "vault:secret/data/db#pw": "", "arn:aws:secretsmanager:x": "", "": "",
	} {
		if got := envMarker(value); got != want {
			t.Errorf("envMarker(%q) = %q, want %q", value, got, want)
		}
	}
}

// The checks against a real cluster: see integration_test.go. The secret
// texts are planted in the demo cluster.
func TestIntegrationChecks(t *testing.T) {
	a, name := itContext(t)
	if _, err := a.Connect(name, false); err != nil {
		t.Fatal(err)
	}
	cl, err := a.cluster(name)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	start := time.Now()
	s, err := cl.collectSnapshot(ctx, packOrder)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("snapshot in %v, cluster %s, stats %+v", time.Since(start), s.clusterUID(), s.stats())
	if s.clusterUID() == "" {
		t.Error("no UID of the cluster")
	}
	ids := map[string]bool{}
	for _, pack := range packOrder {
		start := time.Now()
		res := runChecks(s, pack, checkOptions{Context: name, IgnoredNamespaces: defaultInsights().IgnoredNamespaces, Now: time.Now()})
		t.Logf("=== %s: %d findings, %d checks, %v", pack, len(res.Findings), len(res.Done), time.Since(start))
		for _, sk := range res.Skipped {
			t.Logf("  skipped %s (%s): %s", sk.Check, sk.Title, sk.Reason)
		}
		for _, f := range res.Findings {
			if ids[f.ID] {
				t.Errorf("two findings have the ID %s", f.ID)
			}
			ids[f.ID] = true
			t.Logf("[%s] %s (%s)\n    %s", f.Severity, f.Title, f.ID, f.Detail)
			for _, o := range f.Objects {
				t.Logf("    - %s %s", objTitle(o), o.Note)
			}
			for _, e := range f.Evidence {
				t.Logf("    * %s", e)
			}
			for _, x := range f.Fixes {
				t.Logf("    > %s (changes=%v) %s\n%s", x.Label, x.Changes, x.Note, x.Text)
			}
		}
		b, _ := json.Marshal(res)
		for _, secret := range []string{"hunter2", "s3cr3t-pass", "another-fake-secret", "PRIVATE KEY"} {
			if strings.Contains(string(b), secret) {
				t.Errorf("%s: the findings have the secret text %q", pack, secret)
			}
		}
	}
}
