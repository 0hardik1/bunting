package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	apiversion "k8s.io/apimachinery/pkg/version"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"
)

// Kind is one listable API resource.
type Kind struct {
	Key        string   `json:"key"`
	Group      string   `json:"group"`
	Version    string   `json:"version"`
	Resource   string   `json:"resource"`
	Kind       string   `json:"kind"`
	Label      string   `json:"label"`
	Namespaced bool     `json:"namespaced"`
	Section    string   `json:"section"`
	Custom     bool     `json:"custom"`
	ShortNames []string `json:"shortNames"`
	Order      int      `json:"order"`
}

func (k Kind) gvr() schema.GroupVersionResource {
	return schema.GroupVersionResource{Group: k.Group, Version: k.Version, Resource: k.Resource}
}

func (k Kind) basePath(ns string) string {
	var p string
	if k.Group == "" {
		p = "/api/" + k.Version
	} else {
		p = "/apis/" + k.Group + "/" + k.Version
	}
	if k.Namespaced && ns != "" {
		p += "/namespaces/" + ns
	}
	return p + "/" + k.Resource
}

// ClusterInfo is returned by Connect.
type ClusterInfo struct {
	Context          string `json:"context"`
	Version          string `json:"version"`
	Kinds            []Kind `json:"kinds"`
	DefaultNamespace string `json:"defaultNamespace"`
	DiscoveryWarning string `json:"discoveryWarning"`
}

// Cluster keeps the clients of one context. The app keeps clusters in memory
// so that a switch back to a context is instant.
type Cluster struct {
	name      string
	cfg       *rest.Config
	raw       rest.Interface
	cs        *kubernetes.Clientset
	dyn       dynamic.Interface
	meta      metadata.Interface
	info      *ClusterInfo
	kinds     map[string]Kind
	mu        sync.Mutex
	searchAt  time.Time
	searchIdx []SearchItem
}

func (a *App) cluster(name string) (*Cluster, error) {
	a.mu.Lock()
	cl := a.clusters[name]
	a.mu.Unlock()
	if cl == nil || cl.info == nil {
		return nil, fmt.Errorf("not connected to %s", name)
	}
	return cl, nil
}

// Connect creates the clients for a context and reads its API resources.
// When the context is already connected, the cached result returns at once
// unless refresh is true.
func (a *App) Connect(name string, refresh bool) (*ClusterInfo, error) {
	<-a.envReady
	a.mu.Lock()
	cl := a.clusters[name]
	a.mu.Unlock()
	if cl != nil && cl.info != nil && !refresh {
		return cl.info, nil
	}

	cfg, ns, err := a.restConfigFor(name)
	if err != nil {
		return nil, fmt.Errorf("%s", friendlyError(err))
	}
	rawCfg := rest.CopyConfig(cfg)
	rawCfg.GroupVersion = &schema.GroupVersion{}
	rawCfg.APIPath = "/"
	rawCfg.NegotiatedSerializer = scheme.Codecs.WithoutConversion()
	raw, err := rest.UnversionedRESTClientFor(rawCfg)
	if err != nil {
		return nil, err
	}
	// The typed client reads only built-in kinds (pods, nodes), and all
	// API servers can send these as protobuf. A list of all pods of a large
	// cluster is some times smaller as protobuf than as JSON, and Go
	// decodes it much faster. The other clients keep JSON: they read
	// tables and custom resources.
	pcfg := rest.CopyConfig(cfg)
	pcfg.ContentType = "application/vnd.kubernetes.protobuf"
	pcfg.AcceptContentTypes = "application/vnd.kubernetes.protobuf,application/json"
	cs, err := kubernetes.NewForConfig(pcfg)
	if err != nil {
		return nil, err
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	meta, err := metadata.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}

	dcfg := rest.CopyConfig(cfg)
	dcfg.Timeout = 20 * time.Second
	dc, err := discovery.NewDiscoveryClientForConfig(dcfg)
	if err != nil {
		return nil, err
	}
	// The version and the API resources are two requests that do not depend
	// on each other: send them at the same time.
	var ver *apiversion.Info
	var verr error
	verDone := make(chan struct{})
	go func() {
		defer close(verDone)
		ver, verr = dc.ServerVersion()
	}()
	lists, derr := dc.ServerPreferredResources()
	<-verDone
	if verr != nil {
		return nil, fmt.Errorf("%s", friendlyError(verr))
	}
	if derr != nil && len(lists) == 0 {
		return nil, fmt.Errorf("%s", friendlyError(derr))
	}
	kinds := buildKinds(lists)
	info := &ClusterInfo{
		Context:          name,
		Version:          ver.GitVersion,
		DefaultNamespace: ns,
	}
	if derr != nil {
		info.DiscoveryWarning = "Some API groups did not answer: " + lastPart(derr.Error())
	}
	km := map[string]Kind{}
	for _, k := range kinds {
		km[k.Key] = k
	}
	info.Kinds = kinds

	cl = &Cluster{name: name, cfg: cfg, raw: raw, cs: cs, dyn: dyn, meta: meta, info: info, kinds: km}
	a.mu.Lock()
	a.clusters[name] = cl
	a.mu.Unlock()
	return info, nil
}

// Disconnect stops all streams of a context and drops its clients.
func (a *App) Disconnect(name string) {
	a.mu.Lock()
	delete(a.clusters, name)
	for id, s := range a.subs {
		if s.context == name {
			s.cancel()
			delete(a.subs, id)
		}
	}
	a.mu.Unlock()
}

type navEntry struct {
	section string
	label   string
}

// builtinNav decides where the built-in kinds appear in the sidebar, in
// this order.
var builtinOrder = []struct {
	key, section, label string
}{
	{"nodes", "Cluster", "Nodes"},
	{"namespaces", "Cluster", "Namespaces"},
	{"events", "Cluster", "Events"},
	{"leases.coordination.k8s.io", "Cluster", "Leases"},

	{"pods", "Workloads", "Pods"},
	{"deployments.apps", "Workloads", "Deployments"},
	{"replicasets.apps", "Workloads", "ReplicaSets"},
	{"daemonsets.apps", "Workloads", "DaemonSets"},
	{"statefulsets.apps", "Workloads", "StatefulSets"},
	{"jobs.batch", "Workloads", "Jobs"},
	{"cronjobs.batch", "Workloads", "CronJobs"},
	{"replicationcontrollers", "Workloads", "ReplicationControllers"},

	{"services", "Networking", "Services"},
	{"ingresses.networking.k8s.io", "Networking", "Ingresses"},
	{"networkpolicies.networking.k8s.io", "Networking", "Network Policies"},
	{"endpointslices.discovery.k8s.io", "Networking", "Endpoint Slices"},
	{"ingressclasses.networking.k8s.io", "Networking", "Ingress Classes"},
	{"gateways.gateway.networking.k8s.io", "Networking", "Gateways"},
	{"httproutes.gateway.networking.k8s.io", "Networking", "HTTP Routes"},
	{"gatewayclasses.gateway.networking.k8s.io", "Networking", "Gateway Classes"},
	{"endpoints", "Networking", "Endpoints"},
	{"servicecidrs.networking.k8s.io", "Networking", "Service CIDRs"},
	{"ipaddresses.networking.k8s.io", "Networking", "IP Addresses"},

	{"configmaps", "Configuration", "ConfigMaps"},
	{"secrets", "Configuration", "Secrets"},
	{"horizontalpodautoscalers.autoscaling", "Configuration", "Horizontal Pod Autoscalers"},
	{"poddisruptionbudgets.policy", "Configuration", "Pod Disruption Budgets"},
	{"resourcequotas", "Configuration", "Resource Quotas"},
	{"limitranges", "Configuration", "Limit Ranges"},
	{"podtemplates", "Configuration", "Pod Templates"},

	{"persistentvolumeclaims", "Storage", "Persistent Volume Claims"},
	{"persistentvolumes", "Storage", "Persistent Volumes"},
	{"storageclasses.storage.k8s.io", "Storage", "Storage Classes"},
	{"volumeattachments.storage.k8s.io", "Storage", "Volume Attachments"},
	{"volumeattributesclasses.storage.k8s.io", "Storage", "Volume Attributes Classes"},
	{"csidrivers.storage.k8s.io", "Storage", "CSI Drivers"},
	{"csinodes.storage.k8s.io", "Storage", "CSI Nodes"},
	{"csistoragecapacities.storage.k8s.io", "Storage", "CSI Storage Capacities"},

	{"serviceaccounts", "Access control", "Service Accounts"},
	{"roles.rbac.authorization.k8s.io", "Access control", "Roles"},
	{"rolebindings.rbac.authorization.k8s.io", "Access control", "Role Bindings"},
	{"clusterroles.rbac.authorization.k8s.io", "Access control", "Cluster Roles"},
	{"clusterrolebindings.rbac.authorization.k8s.io", "Access control", "Cluster Role Bindings"},

	{"customresourcedefinitions.apiextensions.k8s.io", "Administration", "CRDs"},
	{"priorityclasses.scheduling.k8s.io", "Administration", "Priority Classes"},
	{"runtimeclasses.node.k8s.io", "Administration", "Runtime Classes"},
	{"mutatingwebhookconfigurations.admissionregistration.k8s.io", "Administration", "Mutating Webhooks"},
	{"validatingwebhookconfigurations.admissionregistration.k8s.io", "Administration", "Validating Webhooks"},
	{"validatingadmissionpolicies.admissionregistration.k8s.io", "Administration", "Validating Admission Policies"},
	{"validatingadmissionpolicybindings.admissionregistration.k8s.io", "Administration", "Validating Policy Bindings"},
	{"mutatingadmissionpolicies.admissionregistration.k8s.io", "Administration", "Mutating Admission Policies"},
	{"mutatingadmissionpolicybindings.admissionregistration.k8s.io", "Administration", "Mutating Policy Bindings"},
	{"apiservices.apiregistration.k8s.io", "Administration", "API Services"},
	{"certificatesigningrequests.certificates.k8s.io", "Administration", "Certificate Signing Requests"},
	{"flowschemas.flowcontrol.apiserver.k8s.io", "Administration", "Flow Schemas"},
	{"prioritylevelconfigurations.flowcontrol.apiserver.k8s.io", "Administration", "Priority Levels"},
}

// Kinds that the sidebar leaves out: duplicates or deprecated APIs.
var hiddenKinds = map[string]bool{
	"events.events.k8s.io": true,
	"componentstatuses":    true,
	"bindings":             true,
}

func isBuiltinGroup(g string) bool {
	return g == "" || !strings.Contains(g, ".") || strings.HasSuffix(g, ".k8s.io") ||
		g == "gateway.networking.k8s.io"
}

func buildKinds(lists []*metav1.APIResourceList) []Kind {
	order := map[string]int{}
	known := map[string]navEntry{}
	for i, e := range builtinOrder {
		order[e.key] = i
		known[e.key] = navEntry{section: e.section, label: e.label}
	}
	var out []Kind
	seen := map[string]bool{}
	for _, l := range lists {
		gv, err := schema.ParseGroupVersion(l.GroupVersion)
		if err != nil {
			continue
		}
		for _, r := range l.APIResources {
			if strings.Contains(r.Name, "/") || !hasVerb(r.Verbs, "list") {
				continue
			}
			key := r.Name
			if gv.Group != "" {
				key = r.Name + "." + gv.Group
			}
			if hiddenKinds[key] || seen[key] {
				continue
			}
			seen[key] = true
			k := Kind{
				Key:        key,
				Group:      gv.Group,
				Version:    gv.Version,
				Resource:   r.Name,
				Kind:       r.Kind,
				Namespaced: r.Namespaced,
				ShortNames: r.ShortNames,
				Order:      1000,
			}
			if e, ok := known[key]; ok {
				k.Section = e.section
				k.Label = e.label
				k.Order = order[key]
			} else if isBuiltinGroup(gv.Group) {
				k.Section = "Administration"
				k.Label = splitWords(pluralKind(r.Kind))
				k.Order = 900
			} else {
				k.Section = gv.Group
				k.Label = pluralKind(r.Kind)
				k.Custom = true
			}
			if k.ShortNames == nil {
				k.ShortNames = []string{}
			}
			out = append(out, k)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		if out[i].Section != out[j].Section {
			return out[i].Section < out[j].Section
		}
		return out[i].Label < out[j].Label
	})
	return out
}

func hasVerb(verbs []string, v string) bool {
	for _, x := range verbs {
		if x == v {
			return true
		}
	}
	return false
}

func pluralKind(kind string) string {
	l := strings.ToLower(kind)
	switch {
	case strings.HasSuffix(l, "y") && len(l) > 1 && !strings.ContainsRune("aeiou", rune(l[len(l)-2])):
		return kind[:len(kind)-1] + "ies"
	case strings.HasSuffix(l, "s") || strings.HasSuffix(l, "x") || strings.HasSuffix(l, "ch") || strings.HasSuffix(l, "sh"):
		return kind + "es"
	}
	return kind + "s"
}

func splitWords(s string) string {
	var b strings.Builder
	rs := []rune(s)
	for i, r := range rs {
		if i > 0 && unicode.IsUpper(r) && (unicode.IsLower(rs[i-1]) || (i+1 < len(rs) && unicode.IsLower(rs[i+1]))) {
			b.WriteRune(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (cl *Cluster) kind(key string) (Kind, error) {
	k, ok := cl.kinds[key]
	if !ok {
		return k, fmt.Errorf("the cluster has no resource %q", key)
	}
	return k, nil
}

func withTimeout(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d)
}
