package main

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Amount holds one resource in base units: cores for CPU, bytes for memory.
type Amount struct {
	Capacity    float64 `json:"capacity"`
	Allocatable float64 `json:"allocatable"`
	Requests    float64 `json:"requests"`
	Limits      float64 `json:"limits"`
	Usage       float64 `json:"usage"`
}

type NodeSummary struct {
	Name   string `json:"name"`
	Ready  bool   `json:"ready"`
	Roles  string `json:"roles"`
	CPU    Amount `json:"cpu"`
	Memory Amount `json:"memory"`
	Pods   Amount `json:"pods"`
}

type HotContainer struct {
	Namespace string  `json:"namespace"`
	Pod       string  `json:"pod"`
	Container string  `json:"container"`
	Resource  string  `json:"resource"`
	Usage     float64 `json:"usage"`
	Limit     float64 `json:"limit"`
}

// Summary is the cluster capacity view.
type Summary struct {
	Nodes            []NodeSummary  `json:"nodes"`
	CPU              Amount         `json:"cpu"`
	Memory           Amount         `json:"memory"`
	Pods             Amount         `json:"pods"`
	MetricsAvailable bool           `json:"metricsAvailable"`
	MetricsError     string         `json:"metricsError"`
	Hot              []HotContainer `json:"hot"`
}

type metricsList struct {
	Items []struct {
		Metadata struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"metadata"`
		Usage      map[string]string `json:"usage"`
		Containers []struct {
			Name  string            `json:"name"`
			Usage map[string]string `json:"usage"`
		} `json:"containers"`
	} `json:"items"`
}

func qty(s string, cpu bool) float64 {
	q, err := resource.ParseQuantity(s)
	if err != nil {
		return 0
	}
	if cpu {
		return float64(q.MilliValue()) / 1000
	}
	return float64(q.Value())
}

func rl(list corev1.ResourceList, name corev1.ResourceName, cpu bool) float64 {
	q, ok := list[name]
	if !ok {
		return 0
	}
	if cpu {
		return float64(q.MilliValue()) / 1000
	}
	return float64(q.Value())
}

// ResourceSummary returns capacity, requests, limits and, when the metrics
// API is installed, the live usage of the cluster.
func (a *App) ResourceSummary(ctxName string) (*Summary, error) {
	cl, err := a.cluster(ctxName)
	if err != nil {
		return nil, err
	}
	ctx, cancel := withTimeout(30 * time.Second)
	defer cancel()

	var (
		nodes      *corev1.NodeList
		pods       *corev1.PodList
		nodeM      metricsList
		podM       metricsList
		nErr, pErr error
		mErr       error
		wg         sync.WaitGroup
	)
	// Resource version "0" lets the API server answer from its cache. The
	// data can be a few seconds old, which is good for this page, and the
	// server does not read all pods from etcd for each refresh.
	wg.Add(3)
	go func() {
		defer wg.Done()
		nodes, nErr = cl.cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{ResourceVersion: "0"})
	}()
	go func() {
		defer wg.Done()
		pods, pErr = cl.cs.CoreV1().Pods("").List(ctx, metav1.ListOptions{ResourceVersion: "0", FieldSelector: "status.phase!=Succeeded,status.phase!=Failed"})
	}()
	go func() {
		defer wg.Done()
		b, err := cl.raw.Get().AbsPath("/apis/metrics.k8s.io/v1beta1/nodes").Do(ctx).Raw()
		if err != nil {
			mErr = err
			return
		}
		if err := json.Unmarshal(b, &nodeM); err != nil {
			mErr = err
			return
		}
		b, err = cl.raw.Get().AbsPath("/apis/metrics.k8s.io/v1beta1/pods").Do(ctx).Raw()
		if err != nil {
			mErr = err
			return
		}
		mErr = json.Unmarshal(b, &podM)
	}()
	wg.Wait()
	if nErr != nil {
		return nil, errors.New(apiErrorText(nErr))
	}
	if pErr != nil {
		return nil, errors.New(apiErrorText(pErr))
	}

	s := &Summary{Nodes: []NodeSummary{}, Hot: []HotContainer{}}
	idx := map[string]*NodeSummary{}
	for _, n := range nodes.Items {
		ns := NodeSummary{Name: n.Name}
		for _, c := range n.Status.Conditions {
			if c.Type == corev1.NodeReady && c.Status == corev1.ConditionTrue {
				ns.Ready = true
			}
		}
		var roles []string
		for l := range n.Labels {
			if strings.HasPrefix(l, "node-role.kubernetes.io/") {
				roles = append(roles, strings.TrimPrefix(l, "node-role.kubernetes.io/"))
			}
		}
		sort.Strings(roles)
		ns.Roles = strings.Join(roles, ", ")
		ns.CPU.Capacity = rl(n.Status.Capacity, corev1.ResourceCPU, true)
		ns.CPU.Allocatable = rl(n.Status.Allocatable, corev1.ResourceCPU, true)
		ns.Memory.Capacity = rl(n.Status.Capacity, corev1.ResourceMemory, false)
		ns.Memory.Allocatable = rl(n.Status.Allocatable, corev1.ResourceMemory, false)
		ns.Pods.Capacity = rl(n.Status.Capacity, corev1.ResourcePods, false)
		ns.Pods.Allocatable = rl(n.Status.Allocatable, corev1.ResourcePods, false)
		s.Nodes = append(s.Nodes, ns)
	}
	for i := range s.Nodes {
		idx[s.Nodes[i].Name] = &s.Nodes[i]
	}

	limits := map[string]corev1.ResourceList{}
	for _, p := range pods.Items {
		n := idx[p.Spec.NodeName]
		var cpuR, cpuL, memR, memL float64
		for _, c := range p.Spec.Containers {
			cpuR += rl(c.Resources.Requests, corev1.ResourceCPU, true)
			cpuL += rl(c.Resources.Limits, corev1.ResourceCPU, true)
			memR += rl(c.Resources.Requests, corev1.ResourceMemory, false)
			memL += rl(c.Resources.Limits, corev1.ResourceMemory, false)
			limits[p.Namespace+"/"+p.Name+"/"+c.Name] = c.Resources.Limits
		}
		s.CPU.Requests += cpuR
		s.CPU.Limits += cpuL
		s.Memory.Requests += memR
		s.Memory.Limits += memL
		s.Pods.Requests++
		if n != nil {
			n.CPU.Requests += cpuR
			n.CPU.Limits += cpuL
			n.Memory.Requests += memR
			n.Memory.Limits += memL
			n.Pods.Requests++
		}
	}
	for _, n := range s.Nodes {
		s.CPU.Capacity += n.CPU.Capacity
		s.CPU.Allocatable += n.CPU.Allocatable
		s.Memory.Capacity += n.Memory.Capacity
		s.Memory.Allocatable += n.Memory.Allocatable
		s.Pods.Capacity += n.Pods.Capacity
		s.Pods.Allocatable += n.Pods.Allocatable
	}

	if mErr == nil {
		s.MetricsAvailable = true
		for _, m := range nodeM.Items {
			cpu := qty(m.Usage["cpu"], true)
			mem := qty(m.Usage["memory"], false)
			s.CPU.Usage += cpu
			s.Memory.Usage += mem
			if n := idx[m.Metadata.Name]; n != nil {
				n.CPU.Usage = cpu
				n.Memory.Usage = mem
			}
		}
		for _, p := range podM.Items {
			for _, c := range p.Containers {
				lim := limits[p.Metadata.Namespace+"/"+p.Metadata.Name+"/"+c.Name]
				if lim == nil {
					continue
				}
				if l := rl(lim, corev1.ResourceCPU, true); l > 0 {
					if u := qty(c.Usage["cpu"], true); u/l >= 0.95 {
						s.Hot = append(s.Hot, HotContainer{p.Metadata.Namespace, p.Metadata.Name, c.Name, "cpu", u, l})
					}
				}
				if l := rl(lim, corev1.ResourceMemory, false); l > 0 {
					if u := qty(c.Usage["memory"], false); u/l >= 0.95 {
						s.Hot = append(s.Hot, HotContainer{p.Metadata.Namespace, p.Metadata.Name, c.Name, "memory", u, l})
					}
				}
			}
		}
	} else {
		s.MetricsError = "The metrics API is not available. Install metrics-server to see live usage."
	}
	return s, nil
}

// SearchItem is one object in the quick search index.
type SearchItem struct {
	Key       string `json:"key"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

var searchKinds = []string{
	"pods", "deployments.apps", "statefulsets.apps", "daemonsets.apps", "replicasets.apps",
	"jobs.batch", "cronjobs.batch", "services", "ingresses.networking.k8s.io",
	"configmaps", "secrets", "serviceaccounts", "persistentvolumeclaims", "persistentvolumes",
	"nodes", "namespaces", "roles.rbac.authorization.k8s.io", "rolebindings.rbac.authorization.k8s.io",
	"clusterroles.rbac.authorization.k8s.io", "clusterrolebindings.rbac.authorization.k8s.io",
	"networkpolicies.networking.k8s.io", "customresourcedefinitions.apiextensions.k8s.io",
	"storageclasses.storage.k8s.io", "horizontalpodautoscalers.autoscaling",
}

// SearchIndex returns the names of common objects for quick search. It
// reads metadata only and keeps the result for 20 seconds.
func (a *App) SearchIndex(ctxName string) ([]SearchItem, error) {
	cl, err := a.cluster(ctxName)
	if err != nil {
		return nil, err
	}
	cl.mu.Lock()
	if time.Since(cl.searchAt) < 20*time.Second && cl.searchIdx != nil {
		idx := cl.searchIdx
		cl.mu.Unlock()
		return idx, nil
	}
	cl.mu.Unlock()

	ctx, cancel := withTimeout(20 * time.Second)
	defer cancel()
	var mu sync.Mutex
	var out []SearchItem
	var wg sync.WaitGroup
	for _, key := range searchKinds {
		k, ok := cl.kinds[key]
		if !ok {
			continue
		}
		wg.Add(1)
		go func(k Kind) {
			defer wg.Done()
			l, err := cl.meta.Resource(k.gvr()).List(ctx, metav1.ListOptions{Limit: 5000})
			if err != nil {
				return
			}
			items := make([]SearchItem, 0, len(l.Items))
			for _, it := range l.Items {
				items = append(items, SearchItem{Key: k.Key, Namespace: it.Namespace, Name: it.Name})
			}
			mu.Lock()
			out = append(out, items...)
			mu.Unlock()
		}(k)
	}
	wg.Wait()
	if out == nil {
		out = []SearchItem{}
	}
	cl.mu.Lock()
	cl.searchIdx = out
	cl.searchAt = time.Now()
	cl.mu.Unlock()
	return out, nil
}
