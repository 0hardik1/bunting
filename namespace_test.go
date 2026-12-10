package main

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// nsTable is a Table with n rows. cont and remaining are the fields that a
// server sets when the list has more pages.
func nsTable(prefix string, n int, cont string, remaining int) string {
	rows := make([]string, n)
	for i := range rows {
		rows[i] = fmt.Sprintf(`{"cells":["%s-%d"],"object":{"kind":"PartialObjectMetadata","apiVersion":"meta.k8s.io/v1","metadata":{"name":"%s-%d","namespace":"shop","uid":"%s-u-%d","creationTimestamp":"2026-12-09T00:00:00Z"}}}`, prefix, i, prefix, i, prefix, i)
	}
	meta := fmt.Sprintf(`"resourceVersion":"1","continue":%q`, cont)
	if remaining > 0 {
		meta += fmt.Sprintf(`,"remainingItemCount":%d`, remaining)
	}
	return fmt.Sprintf(`{"kind":"Table","apiVersion":"meta.k8s.io/v1","metadata":{%s},"columnDefinitions":[{"name":"Name","type":"string","format":"name","description":"","priority":0}],"rows":[%s]}`, meta, strings.Join(rows, ","))
}

// The scan of a namespace returns the kinds that have objects, with their
// number. A kind that the user cannot list does not stop the scan.
func TestNamespaceObjects(t *testing.T) {
	var eventLists, clusterLists atomic.Int32
	a, _ := fakeCluster(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !strings.Contains(r.URL.Path, "/namespaces/shop/") {
			clusterLists.Add(1)
		}
		switch r.URL.Path {
		case "/api/v1/namespaces/shop/pods":
			// The first page of a long list. The server tells the rest.
			fmt.Fprint(w, nsTable("pod", 500, "next", 730))
		case "/apis/apps/v1/namespaces/shop/deployments":
			fmt.Fprint(w, nsTable("deploy", 3, "", 0))
		case "/api/v1/namespaces/shop/configmaps":
			// A list with more pages and no number for the rest.
			fmt.Fprint(w, nsTable("cm", 500, "next", 0))
		case "/api/v1/namespaces/shop/secrets":
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,"message":"secrets is forbidden: User \"dev\" cannot list resource \"secrets\" in API group \"\" in the namespace \"shop\""}`)
		case "/api/v1/namespaces/shop/services":
			fmt.Fprint(w, nsTable("svc", 0, "", 0))
		case "/apis/coordination.k8s.io/v1/namespaces/shop/leases":
			fmt.Fprint(w, nsTable("lease", 1, "", 0))
		case "/apis/example.com/v1/namespaces/shop/widgets":
			fmt.Fprint(w, nsTable("widget", 2, "", 0))
		case "/api/v1/namespaces/shop/events":
			eventLists.Add(1)
			fmt.Fprint(w, nsTable("ev", 2, "", 0))
		default:
			http.NotFound(w, r)
		}
	}))
	cl := a.clusters["test"]
	kinds := []Kind{
		{Key: "nodes", Version: "v1", Resource: "nodes", Kind: "Node", Section: "Cluster"},
		{Key: "events", Version: "v1", Resource: "events", Kind: "Event", Namespaced: true, Section: "Cluster", Order: 2},
		{Key: "leases.coordination.k8s.io", Group: "coordination.k8s.io", Version: "v1", Resource: "leases", Kind: "Lease", Namespaced: true, Section: "Cluster", Order: 3},
		{Key: "pods", Version: "v1", Resource: "pods", Kind: "Pod", Namespaced: true, Section: "Workloads", Order: 4},
		{Key: "deployments.apps", Group: "apps", Version: "v1", Resource: "deployments", Kind: "Deployment", Namespaced: true, Section: "Workloads", Order: 5},
		{Key: "services", Version: "v1", Resource: "services", Kind: "Service", Namespaced: true, Section: "Networking", Order: 13},
		{Key: "configmaps", Version: "v1", Resource: "configmaps", Kind: "ConfigMap", Namespaced: true, Section: "Configuration", Order: 25},
		{Key: "secrets", Version: "v1", Resource: "secrets", Kind: "Secret", Namespaced: true, Section: "Configuration", Order: 26},
		{Key: "pods.metrics.k8s.io", Group: "metrics.k8s.io", Version: "v1beta1", Resource: "pods", Kind: "PodMetrics", Namespaced: true, Section: "Administration", Order: 900},
		{Key: "widgets.example.com", Group: "example.com", Version: "v1", Resource: "widgets", Kind: "Widget", Namespaced: true, Section: "example.com", Custom: true, Order: 1000},
	}
	cl.info.Kinds = kinds
	for _, k := range kinds {
		cl.kinds[k.Key] = k
	}

	res, err := a.NamespaceObjects("test", "shop")
	if err != nil {
		t.Fatal(err)
	}
	// Not the node (no namespace), the events and the metrics.
	if res.Namespace != "shop" || res.Scanned != 7 {
		t.Fatalf("namespace=%q scanned=%d", res.Namespace, res.Scanned)
	}
	if eventLists.Load() != 0 || clusterLists.Load() != 0 {
		t.Errorf("the scan listed events %d times and made %d requests outside the namespace", eventLists.Load(), clusterLists.Load())
	}
	// The kinds keep the order of the sidebar, but the workloads come first:
	// the lease goes after the kinds that have a section, and before the
	// custom kind. Services has no objects.
	var keys []string
	by := map[string]NamespaceKind{}
	for _, k := range res.Kinds {
		keys = append(keys, k.Key)
		by[k.Key] = k
	}
	if got := strings.Join(keys, " "); got != "pods deployments.apps configmaps secrets leases.coordination.k8s.io widgets.example.com" {
		t.Fatalf("kinds: %s", got)
	}
	if p := by["pods"]; p.Count != 1230 || p.More || len(p.Rows) != 500 || p.Rows[0].Name != "pod-0" || p.Rows[0].Namespace != "shop" || len(p.Columns) != 1 {
		t.Errorf("pods: count=%d more=%v rows=%d", p.Count, p.More, len(p.Rows))
	}
	if d := by["deployments.apps"]; d.Count != 3 || d.More || d.Error != "" {
		t.Errorf("deployments: %+v", d)
	}
	if c := by["configmaps"]; c.Count != 500 || !c.More {
		t.Errorf("configmaps: count=%d more=%v", c.Count, c.More)
	}
	if s := by["secrets"]; !strings.HasPrefix(s.Error, "Access denied") || len(s.Rows) != 0 {
		t.Errorf("secrets: %+v", s)
	}
}

// A cluster without namespaced kinds gives an empty result, not an error.
func TestNamespaceObjectsWithoutKinds(t *testing.T) {
	a, _ := fakeCluster(t, http.NotFoundHandler())
	a.clusters["test"].info.Kinds = []Kind{{Key: "nodes", Version: "v1", Resource: "nodes", Kind: "Node"}}
	res, err := a.NamespaceObjects("test", "shop")
	if err != nil || res.Scanned != 0 || res.Kinds == nil || len(res.Kinds) != 0 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}
