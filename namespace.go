package main

import (
	"context"
	"sync"
	"time"
)

// NamespaceKind is the objects of one kind in one namespace.
type NamespaceKind struct {
	Key     string   `json:"key"`
	Columns []Column `json:"columns"`
	// Rows is the first page of the list.
	Rows []Row `json:"rows"`
	// Count is the number of objects of this kind in the namespace. When
	// More is true, the namespace has more objects than that: the list has
	// more pages, and the server did not tell how many objects they have.
	Count int  `json:"count"`
	More  bool `json:"more,omitempty"`
	// Error tells why the kind could not be listed. Rows is then empty.
	Error string `json:"error,omitempty"`
}

// NamespaceObjects is returned by NamespaceObjects.
type NamespaceObjects struct {
	Namespace string `json:"namespace"`
	// Kinds has the kinds that have objects in the namespace and the kinds
	// with an error, in the order of namespaceScanKinds.
	Kinds []NamespaceKind `json:"kinds"`
	// Scanned is the number of kinds that the scan asked for.
	Scanned int `json:"scanned"`
}

const (
	// The number of lists that a scan of a namespace reads at the same time.
	namespaceScanWorkers = 10
	namespaceKindTimeout = 20 * time.Second
	namespaceScanTimeout = 60 * time.Second

	// The section of the sidebar that has the kinds of the cluster.
	clusterSection = "Cluster"
	// buildKinds gives this order, or a higher one, to the kinds that
	// builtinOrder does not have.
	otherKindsOrder = 900
)

// inNamespaceScan tells if the scan of a namespace lists a kind. Events
// have their own views and there are many of them. The metrics API has no
// objects of its own: it repeats the pods.
func inNamespaceScan(k Kind) bool {
	return k.Namespaced && k.Key != eventsKey && k.Group != "metrics.k8s.io"
}

// namespaceScanKinds gives the kinds that the scan of a namespace lists, in
// the order of the page. The order is that of the sidebar, with one change:
// the sidebar starts with the kinds of the cluster (leases are there), and
// the page of a namespace starts with the workloads. The kinds of the
// cluster come after the other kinds that have a section of their own.
func namespaceScanKinds(all []Kind) []Kind {
	var first, cluster, last []Kind
	for _, k := range all {
		switch {
		case !inNamespaceScan(k):
		case k.Section == clusterSection:
			cluster = append(cluster, k)
		case k.Order >= otherKindsOrder:
			last = append(last, k)
		default:
			first = append(first, k)
		}
	}
	return append(append(first, cluster...), last...)
}

// NamespaceObjects lists what a namespace contains: for each kind, the
// first page of its objects and their number. A cluster can have more than
// a hundred kinds, so the lists run a few at a time. A kind that fails (for
// example the user cannot list it) does not stop the scan: its entry has
// the error.
func (a *App) NamespaceObjects(ctxName, namespace string) (*NamespaceObjects, error) {
	cl, err := a.cluster(ctxName)
	if err != nil {
		return nil, err
	}
	kinds := namespaceScanKinds(cl.info.Kinds)
	ctx, cancel := withTimeout(namespaceScanTimeout)
	defer cancel()

	results := make([]NamespaceKind, len(kinds))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(namespaceScanWorkers, len(kinds)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				results[i] = cl.namespaceKind(ctx, kinds[i], ctxName, namespace)
			}
		}()
	}
	for i := range kinds {
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	out := &NamespaceObjects{Namespace: namespace, Kinds: []NamespaceKind{}, Scanned: len(kinds)}
	for _, r := range results {
		if len(r.Rows) > 0 || r.Error != "" {
			out.Kinds = append(out.Kinds, r)
		}
	}
	return out, nil
}

// namespaceKind reads the first page of one kind in a namespace.
func (cl *Cluster) namespaceKind(ctx context.Context, k Kind, ctxName, namespace string) NamespaceKind {
	kctx, cancel := context.WithTimeout(ctx, namespaceKindTimeout)
	defer cancel()
	res := NamespaceKind{Key: k.Key}
	page, cont, err := cl.listPage(kctx, k, TableRequest{Context: ctxName, Key: k.Key, Namespace: namespace}, "")
	if err != nil {
		res.Error = apiErrorText(err)
		return res
	}
	res.Columns = page.Columns
	res.Rows = page.Rows
	// The server tells the number of objects on the other pages for most
	// lists. Without it, the count is only the first page.
	res.Count = len(page.Rows) + int(page.remaining)
	res.More = cont != "" && page.remaining == 0
	return res
}
