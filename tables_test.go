package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
)

func tableRow(cells []any, object string) metav1.TableRow {
	return metav1.TableRow{Cells: cells, Object: runtime.RawExtension{Raw: []byte(object)}}
}

func TestConvertRowEventIsSmall(t *testing.T) {
	raw := `{
		"kind": "Event", "apiVersion": "v1",
		"metadata": {"name": "web.17a", "namespace": "shop", "uid": "u-1", "resourceVersion": "42",
			"creationTimestamp": "2026-12-09T10:00:00Z",
			"managedFields": [{"manager": "kubelet", "operation": "Update"}]},
		"involvedObject": {"kind": "Pod", "namespace": "shop", "name": "web", "uid": "p-1",
			"apiVersion": "v1", "resourceVersion": "40", "fieldPath": "spec.containers{web}"},
		"reason": "BackOff", "message": "Back-off restarting failed container",
		"source": {"component": "kubelet", "host": "node-1"},
		"firstTimestamp": "2026-12-09T10:00:00Z", "lastTimestamp": "2026-12-09T10:05:00Z",
		"count": 7, "type": "Warning", "eventTime": null,
		"reportingComponent": "kubelet", "reportingInstance": "node-1"}`
	row := convertRow(tableRow([]any{"5m", "Warning"}, raw), TableRequest{Key: "events", IncludeObject: true})
	if row.UID != "u-1" || row.Name != "web.17a" || row.Namespace != "shop" || row.rv != "42" || row.Created != "2026-12-09T10:00:00Z" {
		t.Fatalf("wrong metadata: %+v", row)
	}
	b, err := json.Marshal(row.Object)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"metadata", "kind", "apiVersion", "reportingInstance", "eventTime"} {
		if _, ok := got[k]; ok {
			t.Errorf("the event view must not have %q: %s", k, b)
		}
	}
	if got["type"] != "Warning" || got["reason"] != "BackOff" || got["count"] != float64(7) || got["lastTimestamp"] != "2026-12-09T10:05:00Z" {
		t.Errorf("wrong view: %s", b)
	}
	io := got["involvedObject"].(map[string]any)
	if io["kind"] != "Pod" || io["name"] != "web" || io["fieldPath"] != "spec.containers{web}" || io["apiVersion"] != "v1" {
		t.Errorf("wrong involvedObject: %s", b)
	}
	if got["source"].(map[string]any)["component"] != "kubelet" {
		t.Errorf("wrong source: %s", b)
	}
	if len(b) > 420 {
		t.Errorf("the event view has %d bytes, which is more than expected: %s", len(b), b)
	}

	// The page of one event shows the full object and its YAML.
	full := convertRow(tableRow(nil, raw), TableRequest{Key: "events", IncludeObject: true, YAML: true})
	obj, ok := full.Object.(map[string]any)
	if !ok || obj["reportingInstance"] != "node-1" || full.YAML == "" {
		t.Errorf("the event page needs the full object, got %T", full.Object)
	}
}

func TestConvertRowObjectMetadata(t *testing.T) {
	raw := `{
		"kind": "ReplicaSet", "apiVersion": "apps/v1",
		"metadata": {"name": "web-5d9", "namespace": "shop", "uid": "rs-1", "resourceVersion": "9",
			"creationTimestamp": "2026-12-01T00:00:00Z", "deletionTimestamp": "2026-12-09T00:00:00Z",
			"labels": {"app": "web", "pod-template-hash": "5d9"},
			"ownerReferences": [{"apiVersion": "apps/v1", "kind": "Deployment", "name": "web", "uid": "d-1", "controller": true}],
			"managedFields": [{"manager": "x"}]},
		"spec": {"replicas": 3}}`
	withObject := convertRow(tableRow([]any{"web-5d9"}, raw), TableRequest{Key: "replicasets.apps", IncludeObject: true})
	plain := convertRow(tableRow([]any{"web-5d9"}, raw), TableRequest{Key: "replicasets.apps"})
	for name, row := range map[string]Row{"with object": withObject, "metadata only": plain} {
		if row.UID != "rs-1" || row.Name != "web-5d9" || row.Namespace != "shop" || row.rv != "9" || !row.Deleting || row.Created != "2026-12-01T00:00:00Z" {
			t.Errorf("%s: wrong metadata: %+v", name, row)
		}
		if row.Labels["app"] != "web" || len(row.Labels) != 2 {
			t.Errorf("%s: wrong labels: %v", name, row.Labels)
		}
		if len(row.Owners) != 1 || row.Owners[0] != (OwnerRef{APIVersion: "apps/v1", Kind: "Deployment", Name: "web", UID: "d-1", Controller: true}) {
			t.Errorf("%s: wrong owners: %+v", name, row.Owners)
		}
	}
	obj := withObject.Object.(map[string]any)
	if _, ok := obj["metadata"].(map[string]any)["managedFields"]; ok {
		t.Error("managedFields must not be in the object")
	}
	if plain.Object != nil {
		t.Error("a row without includeObject must not have an object")
	}
}

func TestConvertRowSecretStaysMasked(t *testing.T) {
	raw := `{"kind": "Secret", "apiVersion": "v1", "metadata": {"name": "s", "namespace": "n", "uid": "u"}, "data": {"password": "aHVudGVyMg=="}}`
	row := convertRow(tableRow(nil, raw), TableRequest{Key: "secrets", IncludeObject: true, YAML: true})
	b, _ := json.Marshal(row.Object)
	if got := string(b) + row.YAML; strings.Contains(got, "aHVudGVyMg") {
		t.Fatalf("the secret value must be masked: %s", got)
	}
}

// The page of an object tells who manages each label and annotation. The
// object and its YAML stay without managedFields.
func TestConvertRowFieldManagers(t *testing.T) {
	raw := `{
		"kind": "Deployment", "apiVersion": "apps/v1",
		"metadata": {"name": "web", "namespace": "shop", "uid": "d-1",
			"labels": {"app": "web", "team": "shop", "old": "1"},
			"annotations": {"deployment.kubernetes.io/revision": "7", "note": "x"},
			"managedFields": [
				{"manager": "helm", "operation": "Update", "apiVersion": "apps/v1", "time": "2026-12-01T10:00:00Z", "fieldsType": "FieldsV1",
					"fieldsV1": {"f:metadata": {"f:labels": {".": {}, "f:app": {}, "f:team": {}}, "f:annotations": {".": {}, "f:note": {}}}, "f:spec": {"f:replicas": {}}}},
				{"manager": "kubelet", "operation": "Update", "time": "2026-12-02T10:00:00Z",
					"fieldsV1": {"f:status": {"f:replicas": {}}}},
				{"manager": "argocd-controller", "operation": "Apply", "time": "2026-12-03T10:00:00Z",
					"fieldsV1": {"f:metadata": {"f:labels": {"f:team": {}}}}},
				{"manager": "kube-controller-manager", "operation": "Update", "subresource": "status", "time": "2026-12-04T10:00:00Z",
					"fieldsV1": {"f:metadata": {"f:annotations": {"f:deployment.kubernetes.io/revision": {}}}}}
			]},
		"spec": {"replicas": 3}}`
	row := convertRow(tableRow([]any{"web"}, raw), TableRequest{Key: "deployments.apps", IncludeObject: true, YAML: true})
	m := row.Managed
	if m == nil {
		t.Fatal("the page of an object needs the field managers")
	}
	// kubelet owns no label and no annotation, so it is not in the result.
	want := []FieldManager{
		{Manager: "helm", Operation: "Update", Time: "2026-12-01T10:00:00Z"},
		{Manager: "argocd-controller", Operation: "Apply", Time: "2026-12-03T10:00:00Z"},
		{Manager: "kube-controller-manager", Operation: "Update", Subresource: "status", Time: "2026-12-04T10:00:00Z"},
	}
	if len(m.Managers) != len(want) {
		t.Fatalf("managers: %+v", m.Managers)
	}
	for i, w := range want {
		if m.Managers[i] != w {
			t.Errorf("manager %d: got %+v, want %+v", i, m.Managers[i], w)
		}
	}
	owners := func(got []int, want ...int) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}
	// Two managers own "team". No manager owns "old".
	if !owners(m.Labels["app"], 0) || !owners(m.Labels["team"], 0, 1) || len(m.Labels) != 2 {
		t.Errorf("labels: %v", m.Labels)
	}
	if !owners(m.Annotations["note"], 0) || !owners(m.Annotations["deployment.kubernetes.io/revision"], 2) || len(m.Annotations) != 2 {
		t.Errorf("annotations: %v", m.Annotations)
	}
	if _, ok := row.Object.(map[string]any)["metadata"].(map[string]any)["managedFields"]; ok || strings.Contains(row.YAML, "managedFields") {
		t.Error("managedFields must not be in the object or in its YAML")
	}

	// A row of a list does not carry the managers.
	if list := convertRow(tableRow([]any{"web"}, raw), TableRequest{Key: "deployments.apps", IncludeObject: true}); list.Managed != nil {
		t.Error("a row of a list must not have the field managers")
	}
	// An object without managedFields has none.
	bare := `{"kind": "ConfigMap", "apiVersion": "v1", "metadata": {"name": "c", "namespace": "n", "uid": "u", "labels": {"a": "b"}}}`
	if row := convertRow(tableRow(nil, bare), TableRequest{Key: "configmaps", IncludeObject: true, YAML: true}); row.Managed != nil {
		t.Errorf("got %+v for an object without managedFields", row.Managed)
	}
}

// fakeCluster returns an App that talks to an HTTP test server.
func fakeCluster(t *testing.T, h http.Handler) (*App, chan any) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	// The same limits as the app (see restConfig in contexts.go). With the
	// defaults of client-go, a list of many pages waits for the rate limiter.
	cfg := &rest.Config{Host: srv.URL, QPS: 50, Burst: 100}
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
	a := NewApp()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	a.ctx = ctx
	events := make(chan any, 1000)
	a.onEmit = func(name string, data any) { events <- data }
	pods := Kind{Key: "pods", Version: "v1", Resource: "pods", Kind: "Pod", Namespaced: true}
	a.clusters["test"] = &Cluster{name: "test", cfg: cfg, raw: raw, cs: cs, info: &ClusterInfo{Context: "test"}, kinds: map[string]Kind{"pods": pods}}
	return a, events
}

func podTable(rv, cont string, from, to int) string {
	rows := ""
	for i := from; i < to; i++ {
		if rows != "" {
			rows += ","
		}
		rows += fmt.Sprintf(`{"cells":["pod-%d","Running"],"object":{"kind":"PartialObjectMetadata","apiVersion":"meta.k8s.io/v1","metadata":{"name":"pod-%d","namespace":"default","uid":"u-%d","resourceVersion":"%d","creationTimestamp":"2026-12-09T00:00:00Z"}}}`, i, i, i, i+1)
	}
	return fmt.Sprintf(`{"kind":"Table","apiVersion":"meta.k8s.io/v1","metadata":{"resourceVersion":%q,"continue":%q},"columnDefinitions":[{"name":"Name","type":"string","format":"name","description":"","priority":0},{"name":"Status","type":"string","format":"","description":"","priority":0}],"rows":[%s]}`, rv, cont, rows)
}

func nextSub(t *testing.T, events chan any) SubEvent {
	t.Helper()
	select {
	case e := <-events:
		return e.(SubEvent)
	case <-time.After(5 * time.Second):
		t.Fatal("no event from the subscription")
		return SubEvent{}
	}
}

// A long list returns its first page at once. The other pages and then the
// changes of the watch follow as events, in this order.
func TestSubscribeSendsPagesThenChanges(t *testing.T) {
	const total, page = 1250, 500
	var watchRV string
	a, events := fakeCluster(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/api/v1/pods" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if q.Get("watch") == "true" {
			watchRV = q.Get("resourceVersion")
			fl := w.(http.Flusher)
			fmt.Fprintf(w, `{"type":"MODIFIED","object":%s}`+"\n", podTable("2000", "", 3, 4))
			fmt.Fprintf(w, `{"type":"DELETED","object":%s}`+"\n", podTable("2001", "", 7, 8))
			fl.Flush()
			<-r.Context().Done()
			return
		}
		if q.Get("limit") != strconv.Itoa(page) {
			t.Errorf("limit = %q", q.Get("limit"))
		}
		from, _ := strconv.Atoi(q.Get("continue"))
		to := min(from+page, total)
		cont := ""
		if to < total {
			cont = strconv.Itoa(to)
		}
		fmt.Fprint(w, podTable("1000", cont, from, to))
	}))

	res, err := a.Subscribe(TableRequest{Context: "test", Key: "pods"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Unsubscribe(res.ID)
	if !res.Partial || len(res.Table.Rows) != page || res.Table.Rows[0].Name != "pod-0" || len(res.Table.Columns) != 2 {
		t.Fatalf("first page: partial=%v rows=%d", res.Partial, len(res.Table.Rows))
	}

	seen := map[string]bool{}
	for _, r := range res.Table.Rows {
		seen[r.UID] = true
	}
	complete := false
	for !complete {
		e := nextSub(t, events)
		if e.ID != res.ID {
			t.Fatalf("event for %q", e.ID)
		}
		for _, r := range e.Upserts {
			seen[r.UID] = true
		}
		if len(e.Deletes) > 0 {
			t.Fatal("a delete arrived before the list was complete")
		}
		complete = e.Complete
	}
	if len(seen) != total {
		t.Fatalf("got %d rows before Complete, want %d", len(seen), total)
	}

	var changed, deleted bool
	for !(changed && deleted) {
		e := nextSub(t, events)
		for _, r := range e.Upserts {
			changed = changed || r.UID == "u-3"
		}
		for _, uid := range e.Deletes {
			deleted = deleted || uid == "u-7"
		}
	}
	if watchRV != "1000" {
		t.Errorf("the watch started at version %q, want the version of the list", watchRV)
	}
}

// A short list is complete in the result of Subscribe.
func TestSubscribeShortListIsComplete(t *testing.T) {
	a, _ := fakeCluster(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("watch") == "true" {
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		fmt.Fprint(w, podTable("10", "", 0, 3))
	}))
	res, err := a.Subscribe(TableRequest{Context: "test", Key: "pods"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Unsubscribe(res.ID)
	if res.Partial || len(res.Table.Rows) != 3 {
		t.Fatalf("partial=%v rows=%d", res.Partial, len(res.Table.Rows))
	}
}

// When a later page fails, the subscription lists again and replaces all
// rows, so the UI never keeps a list with a hole.
func TestSubscribeListsAgainWhenAPageFails(t *testing.T) {
	failed := false
	a, events := fakeCluster(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		if q.Get("watch") == "true" {
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		from, _ := strconv.Atoi(q.Get("continue"))
		if from > 0 && !failed {
			failed = true
			w.WriteHeader(http.StatusGone)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Expired","code":410,"message":"The provided continue parameter is too old"}`)
			return
		}
		to := min(from+500, 800)
		cont := ""
		if to < 800 {
			cont = strconv.Itoa(to)
		}
		fmt.Fprint(w, podTable("50", cont, from, to))
	}))
	res, err := a.Subscribe(TableRequest{Context: "test", Key: "pods"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Unsubscribe(res.ID)
	for {
		e := nextSub(t, events)
		if e.Reset != nil {
			if len(e.Reset.Rows) != 800 || !e.Complete || e.Status != "live" {
				t.Fatalf("reset: rows=%d complete=%v status=%q", len(e.Reset.Rows), e.Complete, e.Status)
			}
			return
		}
	}
}

// A bookmark gives the watch the current version of the server. The next
// connection starts there, and not at the version of the last change.
func TestWatchContinuesFromBookmark(t *testing.T) {
	versions := make(chan string, 10)
	a, _ := fakeCluster(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		if q.Get("watch") != "true" {
			fmt.Fprint(w, podTable("10", "", 0, 3))
			return
		}
		if q.Get("allowWatchBookmarks") != "true" {
			t.Error("the watch did not ask for bookmarks")
		}
		versions <- q.Get("resourceVersion")
		if q.Get("resourceVersion") == "10" {
			// The first connection: one bookmark, then the server closes it.
			fmt.Fprintln(w, `{"type":"BOOKMARK","object":{"kind":"Table","apiVersion":"meta.k8s.io/v1","metadata":{"resourceVersion":"55"},"columnDefinitions":[],"rows":[]}}`)
			return
		}
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	res, err := a.Subscribe(TableRequest{Context: "test", Key: "pods"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Unsubscribe(res.ID)
	for _, want := range []string{"10", "55"} {
		select {
		case got := <-versions:
			if got != want {
				t.Fatalf("the watch started at version %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no watch request at version %s", want)
		}
	}
}

// A watch that fails and connects again tells it, also when no object
// changes after that.
func TestWatchTellsThatItIsConnectedAgain(t *testing.T) {
	var watches atomic.Int32
	a, events := fakeCluster(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("watch") != "true" {
			fmt.Fprint(w, podTable("10", "", 0, 3))
			return
		}
		w.(http.Flusher).Flush()
		if watches.Add(1) == 1 {
			// The connection breaks in the middle of the stream.
			panic(http.ErrAbortHandler)
		}
		<-r.Context().Done()
	}))
	res, err := a.Subscribe(TableRequest{Context: "test", Key: "pods"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Unsubscribe(res.ID)
	if e := nextSub(t, events); e.Status != "reconnecting" || e.Error == "" {
		t.Fatalf("first event: %+v, want the status reconnecting with an error", e)
	}
	if e := nextSub(t, events); e.Status != "live" || e.Error != "" || e.Reset != nil {
		t.Fatalf("second event: %+v, want only the status live", e)
	}
	// A watch that works sends the status one time only.
	select {
	case e := <-events:
		t.Fatalf("event without a change: %+v", e)
	case <-time.After(300 * time.Millisecond):
	}
}

// When the version of the watch is too old and the new list fails, the next
// try lists again. A watch from the old version would open and tell "live",
// although it cannot work.
func TestWatchIsNotLiveBeforeTheNewList(t *testing.T) {
	var watches, lists atomic.Int32
	a, events := fakeCluster(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		if q.Get("watch") == "true" {
			watches.Add(1)
			if q.Get("resourceVersion") == "10" {
				fmt.Fprintln(w, `{"type":"ERROR","object":{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Expired","code":410,"message":"too old resource version"}}`)
				return
			}
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		switch lists.Add(1) {
		case 1:
			fmt.Fprint(w, podTable("10", "", 0, 3))
		case 2:
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"InternalError","code":500,"message":"no leader"}`)
		default:
			fmt.Fprint(w, podTable("20", "", 0, 4))
		}
	}))
	res, err := a.Subscribe(TableRequest{Context: "test", Key: "pods"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Unsubscribe(res.ID)
	if e := nextSub(t, events); e.Status != "reconnecting" {
		t.Fatalf("first event: %+v, want the status reconnecting", e)
	}
	if e := nextSub(t, events); e.Status != "live" || e.Reset == nil || len(e.Reset.Rows) != 4 {
		t.Fatalf("second event: %+v, want the new list", e)
	}
	if n := watches.Load(); n > 2 {
		t.Errorf("%d watch requests, want one from the old version and one from the new version", n)
	}
}

// A list stops at maxRows rows. Both ways to read a list then tell that the
// cluster has more objects, so that the window can show a note.
func TestLongListIsMarkedTruncated(t *testing.T) {
	const total, page = maxRows + 5000, 500
	a, events := fakeCluster(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		if q.Get("watch") == "true" {
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		from, _ := strconv.Atoi(q.Get("continue"))
		to := min(from+page, total)
		cont := ""
		if to < total {
			cont = strconv.Itoa(to)
		}
		fmt.Fprint(w, podTable("1000", cont, from, to))
	}))

	res, err := a.Subscribe(TableRequest{Context: "test", Key: "pods"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Unsubscribe(res.ID)
	rows := len(res.Table.Rows)
	for {
		e := nextSub(t, events)
		rows += len(e.Upserts)
		if e.Complete {
			if !e.Truncated {
				t.Error("the last event of a cut list does not have Truncated")
			}
			break
		}
	}
	if rows != maxRows {
		t.Errorf("the subscription sent %d rows, want %d", rows, maxRows)
	}

	once, err := a.ListTable(TableRequest{Context: "test", Key: "pods"})
	if err != nil {
		t.Fatal(err)
	}
	if !once.Truncated || len(once.Rows) != maxRows {
		t.Errorf("ListTable: truncated=%v rows=%d", once.Truncated, len(once.Rows))
	}
}
