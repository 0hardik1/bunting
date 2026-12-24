package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	admissionv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The sources that the checks read. The text is also the name of the source
// in the reason of a skipped check.
const (
	srcNodes           = "nodes"
	srcPods            = "pods"
	srcNamespaces      = "namespaces"
	srcDeployments     = "deployments"
	srcStatefulSets    = "statefulsets"
	srcDaemonSets      = "daemonsets"
	srcReplicaSets     = "replicasets"
	srcJobs            = "jobs"
	srcCronJobs        = "cronjobs"
	srcServices        = "services"
	srcClaims          = "persistentvolumeclaims"
	srcStorageClasses  = "storageclasses"
	srcEvents          = "events"
	srcCerts           = "secrets"
	srcValidating      = "validatingwebhookconfigurations"
	srcMutating        = "mutatingwebhookconfigurations"
	srcAPIServices     = "apiservices"
	srcClusterRoles    = "clusterroles"
	srcRoles           = "roles"
	srcClusterBindings = "clusterrolebindings"
	srcBindings        = "rolebindings"
	srcNetworkPolicies = "networkpolicies"
	srcAutoscalers     = "horizontalpodautoscalers"
	srcQuotas          = "resourcequotas"
	srcBudgets         = "poddisruptionbudgets"
	srcNodeMetrics     = "node metrics"
	srcPodMetrics      = "pod metrics"
	srcDeprecated      = "API server metrics"
)

// baseSources are always read: stats() needs them.
var baseSources = []string{
	srcNodes, srcPods, srcNamespaces, srcDeployments, srcStatefulSets, srcDaemonSets, srcNodeMetrics,
}

// snapshot is what the checks know about the cluster. It does not change
// after collectSnapshot, so that some packs can use it at the same time.
//
// It has no secret data: the values of environment variables, the arguments
// of commands and the "last applied" annotations are removed (see scrubPod).
type snapshot struct {
	version string
	// kubeSystemUID identifies the cluster.
	kubeSystemUID string
	// kindKeys finds the key of a custom kind: "argoproj.io/Rollout" gives
	// "rollouts.argoproj.io".
	kindKeys map[string]string

	// read has the sources that were read. failed has the reason for the
	// others.
	read   map[string]bool
	failed map[string]string
	// unsure has the sources that failed for another reason than the access
	// rights. The next run can probably read them.
	unsure map[string]bool

	nodes          []corev1.Node
	pods           []corev1.Pod // without the pods that finished well
	namespaces     []corev1.Namespace
	deployments    []appsv1.Deployment
	statefulSets   []appsv1.StatefulSet
	daemonSets     []appsv1.DaemonSet
	replicaSets    []replicaSet
	jobs           []batchv1.Job
	cronJobs       []batchv1.CronJob
	services       []corev1.Service
	claims         []corev1.PersistentVolumeClaim
	storageClasses []storagev1.StorageClass
	events         []warningEvent
	certs          []tlsCert
	validating     []webhook
	mutating       []webhook
	apiServices    []apiService

	clusterRoles    []rbacv1.ClusterRole
	roles           []rbacv1.Role
	clusterBindings []rbacv1.ClusterRoleBinding
	bindings        []rbacv1.RoleBinding
	networkPolicies []networkingv1.NetworkPolicy
	// otherPolicies has the namespaces with policies of Cilium or Calico.
	// "" means that there is a policy for the whole cluster.
	otherPolicies map[string]bool

	autoscalers []autoscalingv2.HorizontalPodAutoscaler
	quotas      []corev1.ResourceQuota
	budgets     []policyv1.PodDisruptionBudget
	nodeUsage   map[string]usage            // by node name
	podUsage    map[string]map[string]usage // by "namespace/pod", then by container

	deprecated []deprecatedAPI
}

// usage is the live use of CPU (cores) and memory (bytes).
type usage struct{ cpu, mem float64 }

// replicaSet is the small part of a ReplicaSet that the checks use. A large
// cluster has ten old ReplicaSets for each Deployment.
type replicaSet struct {
	namespace, name string
	owner           *metav1.OwnerReference
	revision        int64
	created         time.Time
}

type warningEvent struct {
	apiVersion, kind, namespace, name string // the object of the event
	reason, message                   string
	count                             int
	last                              time.Time
}

// tlsCert describes the certificate of a Secret. The key is never kept.
type tlsCert struct {
	namespace, name     string
	subject             string
	names               []string
	notBefore, notAfter time.Time
	// certManager is the name of the cert-manager Certificate that renews it.
	certManager string
	// renewAt is the time at which cert-manager renews it, if it is known.
	renewAt time.Time
}

// webhook is a group of webhooks of one configuration that call the same
// Service and that block requests when it does not answer.
type webhook struct {
	config                    string
	serviceNamespace, service string
	names                     []string
	blocks                    []string // "CREATE pods"
}

type apiService struct {
	name                      string
	serviceNamespace, service string
	available                 bool
	reason, message           string
	since                     time.Time
}

// deprecatedAPI is an API that a client used, and that a later version of
// Kubernetes does not have.
type deprecatedAPI struct {
	group, version, resource, subresource, removed string
}

// ok tells if a source was read.
func (s *snapshot) ok(src string) bool { return s.read[src] }

func (s *snapshot) clusterUID() string { return s.kubeSystemUID }

// fromCache lets the API server answer from its memory (see ResourceSummary).
var fromCache = metav1.ListOptions{ResourceVersion: "0"}

// readers has one function for each source. Each function writes only its
// own fields of the snapshot, so that they can run at the same time.
var readers = map[string]func(context.Context, *Cluster, *snapshot) error{
	srcNodes: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.CoreV1().Nodes().List(ctx, fromCache)
		if err != nil {
			return err
		}
		for i := range l.Items {
			scrubMeta(&l.Items[i].ObjectMeta)
			l.Items[i].Status.Images = nil
		}
		s.nodes = l.Items
		return nil
	},
	srcPods: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		o := fromCache
		// A cluster can have thousands of finished pods of Jobs.
		o.FieldSelector = "status.phase!=Succeeded"
		l, err := cl.cs.CoreV1().Pods("").List(ctx, o)
		if err != nil {
			return err
		}
		for i := range l.Items {
			scrubMeta(&l.Items[i].ObjectMeta)
			scrubPod(&l.Items[i].Spec)
			scrubStatus(&l.Items[i].Status)
		}
		s.pods = l.Items
		return nil
	},
	srcNamespaces: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.CoreV1().Namespaces().List(ctx, fromCache)
		if err != nil {
			// A user without the list can often read one namespace.
			if ns, gerr := cl.cs.CoreV1().Namespaces().Get(ctx, "kube-system", metav1.GetOptions{}); gerr == nil {
				s.kubeSystemUID = string(ns.UID)
			}
			return err
		}
		for i := range l.Items {
			scrubMeta(&l.Items[i].ObjectMeta)
			if l.Items[i].Name == "kube-system" {
				s.kubeSystemUID = string(l.Items[i].UID)
			}
		}
		s.namespaces = l.Items
		return nil
	},
	srcDeployments: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.AppsV1().Deployments("").List(ctx, fromCache)
		if err != nil {
			return err
		}
		for i := range l.Items {
			scrubMeta(&l.Items[i].ObjectMeta)
			scrubTemplate(&l.Items[i].Spec.Template)
		}
		s.deployments = l.Items
		return nil
	},
	srcStatefulSets: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.AppsV1().StatefulSets("").List(ctx, fromCache)
		if err != nil {
			return err
		}
		for i := range l.Items {
			scrubMeta(&l.Items[i].ObjectMeta)
			scrubTemplate(&l.Items[i].Spec.Template)
		}
		s.statefulSets = l.Items
		return nil
	},
	srcDaemonSets: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.AppsV1().DaemonSets("").List(ctx, fromCache)
		if err != nil {
			return err
		}
		for i := range l.Items {
			scrubMeta(&l.Items[i].ObjectMeta)
			scrubTemplate(&l.Items[i].Spec.Template)
		}
		s.daemonSets = l.Items
		return nil
	},
	srcReplicaSets: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.AppsV1().ReplicaSets("").List(ctx, fromCache)
		if err != nil {
			return err
		}
		for i := range l.Items {
			r := &l.Items[i]
			rev, _ := strconv.ParseInt(r.Annotations[revisionAnnotation], 10, 64)
			s.replicaSets = append(s.replicaSets, replicaSet{
				namespace: r.Namespace, name: r.Name, owner: metav1.GetControllerOfNoCopy(r),
				revision: rev, created: r.CreationTimestamp.Time,
			})
		}
		return nil
	},
	srcJobs: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.BatchV1().Jobs("").List(ctx, fromCache)
		if err != nil {
			return err
		}
		for i := range l.Items {
			scrubMeta(&l.Items[i].ObjectMeta)
			scrubTemplate(&l.Items[i].Spec.Template)
		}
		s.jobs = l.Items
		return nil
	},
	srcCronJobs: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.BatchV1().CronJobs("").List(ctx, fromCache)
		if err != nil {
			return err
		}
		for i := range l.Items {
			scrubMeta(&l.Items[i].ObjectMeta)
			scrubTemplate(&l.Items[i].Spec.JobTemplate.Spec.Template)
		}
		s.cronJobs = l.Items
		return nil
	},
	srcServices: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.CoreV1().Services("").List(ctx, fromCache)
		if err != nil {
			return err
		}
		for i := range l.Items {
			scrubMeta(&l.Items[i].ObjectMeta)
		}
		s.services = l.Items
		return nil
	},
	srcClaims: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.CoreV1().PersistentVolumeClaims("").List(ctx, fromCache)
		if err != nil {
			return err
		}
		for i := range l.Items {
			scrubMeta(&l.Items[i].ObjectMeta)
		}
		s.claims = l.Items
		return nil
	},
	srcStorageClasses: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.StorageV1().StorageClasses().List(ctx, fromCache)
		if err != nil {
			return err
		}
		for i := range l.Items {
			scrubMeta(&l.Items[i].ObjectMeta)
		}
		s.storageClasses = l.Items
		return nil
	},
	srcEvents: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		o := fromCache
		o.FieldSelector = "type=" + corev1.EventTypeWarning
		l, err := cl.cs.CoreV1().Events("").List(ctx, o)
		if err != nil {
			return err
		}
		for i := range l.Items {
			s.events = append(s.events, toWarning(&l.Items[i]))
		}
		return nil
	},
	srcCerts: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		o := fromCache
		o.FieldSelector = "type=" + string(corev1.SecretTypeTLS)
		l, err := cl.cs.CoreV1().Secrets("").List(ctx, o)
		if err != nil {
			return err
		}
		for i := range l.Items {
			sec := &l.Items[i]
			// Do not trust the server to apply the selector: other Secrets
			// are not for this check.
			if sec.Type == corev1.SecretTypeTLS {
				if c, ok := parseCert(sec); ok {
					s.certs = append(s.certs, c)
				}
			}
			for _, v := range sec.Data {
				clear(v)
			}
		}
		cl.readRenewals(ctx, s.certs)
		return nil
	},
	srcValidating: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.AdmissionregistrationV1().ValidatingWebhookConfigurations().List(ctx, fromCache)
		if err != nil {
			return err
		}
		for _, cfg := range l.Items {
			g := webhookGroup{config: cfg.Name}
			for _, w := range cfg.Webhooks {
				g.add(w.Name, w.FailurePolicy, w.ClientConfig, w.Rules)
			}
			s.validating = append(s.validating, g.hooks...)
		}
		return nil
	},
	srcMutating: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.AdmissionregistrationV1().MutatingWebhookConfigurations().List(ctx, fromCache)
		if err != nil {
			return err
		}
		for _, cfg := range l.Items {
			g := webhookGroup{config: cfg.Name}
			for _, w := range cfg.Webhooks {
				g.add(w.Name, w.FailurePolicy, w.ClientConfig, w.Rules)
			}
			s.mutating = append(s.mutating, g.hooks...)
		}
		return nil
	},
	srcAPIServices: readAPIServices,
	srcClusterRoles: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.RbacV1().ClusterRoles().List(ctx, fromCache)
		if err != nil {
			return err
		}
		for i := range l.Items {
			scrubMeta(&l.Items[i].ObjectMeta)
		}
		s.clusterRoles = l.Items
		return nil
	},
	srcRoles: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.RbacV1().Roles("").List(ctx, fromCache)
		if err != nil {
			return err
		}
		for i := range l.Items {
			scrubMeta(&l.Items[i].ObjectMeta)
		}
		s.roles = l.Items
		return nil
	},
	srcClusterBindings: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.RbacV1().ClusterRoleBindings().List(ctx, fromCache)
		if err != nil {
			return err
		}
		for i := range l.Items {
			scrubMeta(&l.Items[i].ObjectMeta)
		}
		s.clusterBindings = l.Items
		return nil
	},
	srcBindings: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.RbacV1().RoleBindings("").List(ctx, fromCache)
		if err != nil {
			return err
		}
		for i := range l.Items {
			scrubMeta(&l.Items[i].ObjectMeta)
		}
		s.bindings = l.Items
		return nil
	},
	srcNetworkPolicies: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.NetworkingV1().NetworkPolicies("").List(ctx, fromCache)
		if err != nil {
			return err
		}
		for i := range l.Items {
			scrubMeta(&l.Items[i].ObjectMeta)
		}
		s.networkPolicies = l.Items
		return readOtherPolicies(ctx, cl, s)
	},
	srcAutoscalers: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.AutoscalingV2().HorizontalPodAutoscalers("").List(ctx, fromCache)
		if err != nil {
			return err
		}
		for i := range l.Items {
			scrubMeta(&l.Items[i].ObjectMeta)
		}
		s.autoscalers = l.Items
		return nil
	},
	srcQuotas: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.CoreV1().ResourceQuotas("").List(ctx, fromCache)
		if err != nil {
			return err
		}
		for i := range l.Items {
			scrubMeta(&l.Items[i].ObjectMeta)
		}
		s.quotas = l.Items
		return nil
	},
	srcBudgets: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.cs.PolicyV1().PodDisruptionBudgets("").List(ctx, fromCache)
		if err != nil {
			return err
		}
		for i := range l.Items {
			scrubMeta(&l.Items[i].ObjectMeta)
		}
		s.budgets = l.Items
		return nil
	},
	srcNodeMetrics: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.readMetrics(ctx, "nodes")
		if err != nil {
			return err
		}
		s.nodeUsage = map[string]usage{}
		for _, m := range l.Items {
			s.nodeUsage[m.Metadata.Name] = usage{qty(m.Usage["cpu"], true), qty(m.Usage["memory"], false)}
		}
		return nil
	},
	srcPodMetrics: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		l, err := cl.readMetrics(ctx, "pods")
		if err != nil {
			return err
		}
		s.podUsage = map[string]map[string]usage{}
		for _, m := range l.Items {
			u := map[string]usage{}
			for _, c := range m.Containers {
				u[c.Name] = usage{qty(c.Usage["cpu"], true), qty(c.Usage["memory"], false)}
			}
			s.podUsage[m.Metadata.Namespace+"/"+m.Metadata.Name] = u
		}
		return nil
	},
	srcDeprecated: func(ctx context.Context, cl *Cluster, s *snapshot) error {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		r, err := cl.raw.Get().AbsPath("/metrics").SetHeader("Accept", "text/plain").Stream(ctx)
		if err != nil {
			return err
		}
		defer r.Close()
		s.deprecated, err = readDeprecatedAPIs(r, maxMetricsBytes)
		return err
	},
}

const revisionAnnotation = "deployment.kubernetes.io/revision"

// maxParallelLists limits the load on the API server.
const maxParallelLists = 8

// collectSnapshot reads from the cluster what the packs need. A list that
// fails does not fail the snapshot: the checks that need it are skipped. The
// error is a *collectError. It is returned only when nothing could be read.
func (cl *Cluster) collectSnapshot(ctx context.Context, packs []string) (*snapshot, error) {
	s := &snapshot{read: map[string]bool{}, failed: map[string]string{}, unsure: map[string]bool{}, kindKeys: map[string]string{}}
	for _, k := range cl.kinds {
		if k.Custom {
			s.kindKeys[k.Group+"/"+k.Kind] = k.Key
		}
	}
	if cl.info != nil {
		s.version = cl.info.Version
	}

	// The first request goes alone. An auth plugin that fails runs again for
	// each request, and it can open a browser each time. This way it runs
	// only once.
	b, err := cl.raw.Get().AbsPath("/version").Do(ctx).Raw()
	if err != nil {
		var st apierrors.APIStatus
		if authFailed(err) || !errors.As(err, &st) {
			return nil, newCollectError(err)
		}
	}
	var v struct {
		GitVersion string `json:"gitVersion"`
	}
	if json.Unmarshal(b, &v) == nil && v.GitVersion != "" {
		s.version = v.GitVersion
	}

	lctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		authErr  error
		firstErr error
		answered bool
		slots    = make(chan struct{}, maxParallelLists)
	)
	for _, src := range sourcesFor(packs) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			err := readers[src](lctx, cl, s)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				s.read[src] = true
				answered = true
				return
			case sourceIsOptional(src) && apierrors.IsNotFound(err):
				// The API is not installed: there can be no such objects.
				s.read[src] = true
				return
			}
			s.failed[src] = failReason(src, err)
			// The server works, but the user has no access.
			if apierrors.IsForbidden(err) || apierrors.IsNotFound(err) {
				answered = true
			} else {
				s.unsure[src] = true
			}
			if firstErr == nil {
				firstErr = err
			}
			// The metrics server is not the API server. It can reject a
			// request when the credentials are good.
			if authFailed(err) && !(isMetricsSource(src) && apierrors.IsUnauthorized(err)) && authErr == nil {
				authErr = err
				cancel()
			}
		}()
	}
	wg.Wait()
	if authErr != nil {
		return nil, newCollectError(authErr)
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, newCollectError(ctx.Err())
	}
	if !answered {
		return nil, newCollectError(firstErr)
	}
	return s, nil
}

// sourcesFor returns the base sources and the sources of the checks of the
// packs, in a stable order.
func sourcesFor(packs []string) []string {
	want := map[string]bool{}
	for _, src := range baseSources {
		want[src] = true
	}
	for _, p := range packs {
		for _, ch := range packChecks[p] {
			for _, src := range slices.Concat(ch.needs, ch.uses) {
				want[src] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(want))
}

func isMetricsSource(src string) bool { return src == srcNodeMetrics || src == srcPodMetrics }

// sourceIsOptional tells if a 404 answer means that there are no objects. The
// metrics are different: without them the checks cannot say anything.
func sourceIsOptional(src string) bool { return !isMetricsSource(src) && src != srcDeprecated }

// authFailed tells if the credentials were rejected, or if the auth plugin of
// the kubeconfig could not give any.
func authFailed(err error) bool {
	if apierrors.IsUnauthorized(err) {
		return true
	}
	msg := err.Error()
	for _, part := range []string{
		"getting credentials: ", // exec plugins
		"No valid id-token",     // the old OIDC provider
		"failed to refresh token",
	} {
		if strings.Contains(msg, part) {
			return true
		}
	}
	return false
}

func newCollectError(err error) *collectError {
	switch {
	case err == nil:
		return &collectError{Msg: "The cluster gave no answer"}
	case errors.Is(err, context.Canceled):
		return &collectError{Msg: "The read of the cluster was stopped"}
	case apierrors.IsUnauthorized(err):
		return &collectError{Auth: true, Msg: "The API server rejected the credentials"}
	case authFailed(err):
		return &collectError{Auth: true, Msg: "Auth plugin failed: " + lastPart(err.Error())}
	}
	return &collectError{Msg: apiErrorText(err)}
}

// failReason tells the user why a source could not be read.
func failReason(src string, err error) string {
	switch {
	case isMetricsSource(src) && apierrors.IsNotFound(err):
		return "The metrics API is not installed. Install metrics-server to see live usage."
	case isMetricsSource(src) && apierrors.IsServiceUnavailable(err):
		return "The metrics API does not answer. Look at the metrics-server pods."
	case src == srcDeprecated && apierrors.IsForbidden(err):
		return "Your user cannot read the metrics of the API server (/metrics)."
	case apierrors.IsForbidden(err):
		return "Your user cannot list the " + src + " of the whole cluster."
	}
	return "Could not read the " + src + ": " + apiErrorText(err)
}

func (cl *Cluster) readMetrics(ctx context.Context, resource string) (*metricsList, error) {
	// A metrics server that is down can keep the request open for a long
	// time.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	b, err := cl.raw.Get().AbsPath("/apis/metrics.k8s.io/v1beta1/" + resource).Do(ctx).Raw()
	if err != nil {
		return nil, err
	}
	var l metricsList
	return &l, json.Unmarshal(b, &l)
}

// readAPIServices uses the raw client: client-go has no typed client for
// this API.
func readAPIServices(ctx context.Context, cl *Cluster, s *snapshot) error {
	b, err := cl.raw.Get().AbsPath("/apis/apiregistration.k8s.io/v1/apiservices").Param("resourceVersion", "0").Do(ctx).Raw()
	if err != nil {
		return err
	}
	var l struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Spec struct {
				Service *struct {
					Namespace string `json:"namespace"`
					Name      string `json:"name"`
				} `json:"service"`
			} `json:"spec"`
			Status struct {
				Conditions []metav1.Condition `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(b, &l); err != nil {
		return err
	}
	for _, it := range l.Items {
		if it.Spec.Service == nil {
			continue // the API server itself serves this API
		}
		a := apiService{name: it.Metadata.Name, serviceNamespace: it.Spec.Service.Namespace, service: it.Spec.Service.Name}
		for _, c := range it.Status.Conditions {
			if c.Type == "Available" {
				a.available = c.Status == metav1.ConditionTrue
				a.reason, a.message, a.since = c.Reason, c.Message, c.LastTransitionTime.Time
			}
		}
		s.apiServices = append(s.apiServices, a)
	}
	return nil
}

// Policies of these kinds also protect a namespace. The value tells if the
// kind is for the whole cluster.
var otherPolicyKinds = map[string]bool{
	"ciliumnetworkpolicies.cilium.io":                 false,
	"ciliumclusterwidenetworkpolicies.cilium.io":      true,
	"networkpolicies.crd.projectcalico.org":           false,
	"globalnetworkpolicies.crd.projectcalico.org":     true,
	"adminnetworkpolicies.policy.networking.k8s.io":   true,
	"clusternetworkpolicies.policy.networking.k8s.io": true,
}

func readOtherPolicies(ctx context.Context, cl *Cluster, s *snapshot) error {
	s.otherPolicies = map[string]bool{}
	if cl.meta == nil {
		return nil
	}
	for key, clusterWide := range otherPolicyKinds {
		k, ok := cl.kinds[key]
		if !ok {
			continue
		}
		l, err := cl.meta.Resource(k.gvr()).List(ctx, fromCache)
		if err != nil {
			return err
		}
		for _, it := range l.Items {
			if clusterWide {
				s.otherPolicies[""] = true
			} else {
				s.otherPolicies[it.Namespace] = true
			}
		}
	}
	return nil
}

// keptAnnotations are the annotations that the checks read. All others are
// removed: "last-applied-configuration" has the values of the environment.
var keptAnnotations = []string{
	revisionAnnotation,
	"argocd.argoproj.io/tracking-id",
	"meta.helm.sh/release-name",
	"storageclass.kubernetes.io/is-default-class",
	"volume.kubernetes.io/selected-node",
	"service.beta.kubernetes.io/aws-load-balancer-internal",
	"service.beta.kubernetes.io/aws-load-balancer-scheme",
	"service.beta.kubernetes.io/azure-load-balancer-internal",
	"networking.gke.io/load-balancer-type",
	"cloud.google.com/load-balancer-type",
}

func scrubMeta(m *metav1.ObjectMeta) {
	m.ManagedFields = nil
	var kept map[string]string
	for _, a := range keptAnnotations {
		if v, ok := m.Annotations[a]; ok {
			if kept == nil {
				kept = map[string]string{}
			}
			kept[a] = v
		}
	}
	m.Annotations = kept
}

// The snapshot replaces the value of an environment variable with one of
// these texts, or with "" when the value is not interesting.
const (
	envLiteral     = "(literal value)"
	envURLPassword = "(URL with a password)"
)

func scrubTemplate(t *corev1.PodTemplateSpec) {
	scrubMeta(&t.ObjectMeta)
	scrubPod(&t.Spec)
}

// scrubPod removes everything from a pod that can have a secret value: the
// environment, the commands and the HTTP headers of the probes.
func scrubPod(spec *corev1.PodSpec) {
	container := func(c *corev1.Container) {
		c.Command, c.Args, c.Lifecycle = nil, nil, nil
		for i := range c.Env {
			c.Env[i].Value = envMarker(c.Env[i].Value)
		}
		for _, p := range []*corev1.Probe{c.LivenessProbe, c.ReadinessProbe, c.StartupProbe} {
			if p != nil {
				p.ProbeHandler = corev1.ProbeHandler{}
			}
		}
	}
	for i := range spec.InitContainers {
		container(&spec.InitContainers[i])
	}
	for i := range spec.Containers {
		container(&spec.Containers[i])
	}
	// The user cannot change ephemeral containers: no check uses them.
	spec.EphemeralContainers = nil
}

// scrubStatus removes the termination messages. A container can write
// anything there, and Kubernetes can put the end of the log there.
func scrubStatus(st *corev1.PodStatus) {
	st.EphemeralContainerStatuses = nil
	for _, list := range [][]corev1.ContainerStatus{st.InitContainerStatuses, st.ContainerStatuses} {
		for i := range list {
			if t := list[i].State.Terminated; t != nil && !runtimeMessage(t.Reason) {
				t.Message = ""
			}
			if t := list[i].LastTerminationState.Terminated; t != nil && !runtimeMessage(t.Reason) {
				t.Message = ""
			}
		}
	}
}

// runtimeMessage tells if the container did not start. Then the message comes
// from the container runtime, and not from the app.
func runtimeMessage(reason string) bool {
	return reason == "StartError" || reason == "ContainerCannotRun"
}

var (
	plainValue = regexp.MustCompile(`^(?i:true|false|yes|no|on|off|none|null|[0-9.]+(ms|s|m|h|d)?)$`)
	// References that another tool replaces with the real value.
	secretReference = regexp.MustCompile(`^(vault:|ref\+|arn:|op://|sm://|projects/|secretref:)`)
)

// envMarker looks at the value of an environment variable once, and returns
// what the checks may know about it.
func envMarker(v string) string {
	v = strings.TrimSpace(v)
	switch {
	case v == "", plainValue.MatchString(v), secretReference.MatchString(v):
		return ""
	case strings.HasPrefix(v, "/"), strings.HasPrefix(v, "./"):
		return "" // the path of a file
	}
	if u, err := url.Parse(v); err == nil && u.Host != "" {
		if pw, ok := u.User.Password(); ok && pw != "" && !strings.Contains(v, "$(") {
			return envURLPassword
		}
		return ""
	}
	if strings.Contains(v, "$(") {
		return "" // made from other variables
	}
	return envLiteral
}

func toWarning(e *corev1.Event) warningEvent {
	w := warningEvent{
		apiVersion: e.InvolvedObject.APIVersion, kind: e.InvolvedObject.Kind,
		namespace: e.InvolvedObject.Namespace, name: e.InvolvedObject.Name,
		reason: e.Reason, message: e.Message,
		count: max(int(e.Count), 1), last: e.CreationTimestamp.Time,
	}
	times := []time.Time{e.LastTimestamp.Time, e.EventTime.Time}
	if e.Series != nil {
		w.count = max(w.count, int(e.Series.Count))
		times = append(times, e.Series.LastObservedTime.Time)
	}
	for _, t := range times {
		if t.After(w.last) {
			w.last = t
		}
	}
	return w
}

// parseCert reads the first certificate of a TLS Secret: the one of the
// server. The rest is the chain of the issuer.
func parseCert(sec *corev1.Secret) (tlsCert, bool) {
	block, _ := pem.Decode(sec.Data[corev1.TLSCertKey])
	if block == nil {
		return tlsCert{}, false
	}
	crt, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return tlsCert{}, false
	}
	c := tlsCert{
		namespace: sec.Namespace, name: sec.Name,
		subject: crt.Subject.CommonName, names: slices.Clone(crt.DNSNames),
		notBefore: crt.NotBefore, notAfter: crt.NotAfter,
	}
	// Each person who can write the Secret can write any text here, and the
	// name comes into a command.
	if name := sec.Annotations["cert-manager.io/certificate-name"]; objectName.MatchString(name) {
		c.certManager = name
	}
	if c.subject == "" && len(c.names) > 0 {
		c.subject = c.names[0]
	}
	return c, true
}

// objectName matches the name of an object that has the usual rules.
var objectName = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)

// readRenewals finds out when cert-manager renews the certificates that end
// soon. A user can select this time, so the age alone does not tell if a
// renewal is late. Without an answer, the check uses a rule of thumb.
func (cl *Cluster) readRenewals(ctx context.Context, certs []tlsCert) {
	soon := func(c *tlsCert) bool { return c.certManager != "" && time.Until(c.notAfter) <= certWarning }
	if !slices.ContainsFunc(certs, func(c tlsCert) bool { return soon(&c) }) {
		return
	}
	b, err := cl.raw.Get().AbsPath("/apis/cert-manager.io/v1/certificates").Param("resourceVersion", "0").Do(ctx).Raw()
	if err != nil {
		return
	}
	var list struct {
		Items []struct {
			Metadata struct{ Namespace, Name string }
			Status   struct{ RenewalTime time.Time }
		}
	}
	if json.Unmarshal(b, &list) != nil {
		return
	}
	at := map[string]time.Time{}
	for _, c := range list.Items {
		at[c.Metadata.Namespace+"/"+c.Metadata.Name] = c.Status.RenewalTime
	}
	for i := range certs {
		if soon(&certs[i]) {
			certs[i].renewAt = at[certs[i].namespace+"/"+certs[i].certManager]
		}
	}
}

// webhookGroup puts the webhooks of one configuration that call the same
// Service together.
type webhookGroup struct {
	config string
	hooks  []webhook
}

func (g *webhookGroup) add(name string, policy *admissionv1.FailurePolicyType, cc admissionv1.WebhookClientConfig, rules []admissionv1.RuleWithOperations) {
	// The API server sets Fail when the policy is empty.
	if cc.Service == nil || (policy != nil && *policy != admissionv1.Fail) {
		return
	}
	var h *webhook
	for i := range g.hooks {
		if g.hooks[i].serviceNamespace == cc.Service.Namespace && g.hooks[i].service == cc.Service.Name {
			h = &g.hooks[i]
		}
	}
	if h == nil {
		g.hooks = append(g.hooks, webhook{config: g.config, serviceNamespace: cc.Service.Namespace, service: cc.Service.Name})
		h = &g.hooks[len(g.hooks)-1]
	}
	h.names = append(h.names, name)
	for _, r := range rules {
		ops := make([]string, len(r.Operations))
		for i, o := range r.Operations {
			ops[i] = string(o)
		}
		text := strings.Join(ops, "/") + " " + strings.Join(r.Resources, ", ")
		if !slices.Contains(h.blocks, text) {
			h.blocks = append(h.blocks, text)
		}
	}
}

// maxMetricsBytes limits the read of /metrics. A large cluster has some tens
// of megabytes.
const maxMetricsBytes = 128 << 20

const deprecatedMetric = "apiserver_requested_deprecated_apis"

var errMetricsTooLarge = errors.New("the answer is too large")

// readDeprecatedAPIs finds the deprecated APIs in the metrics of the API
// server. The metrics are sorted by name, so it stops after the right one.
func readDeprecatedAPIs(r io.Reader, limit int64) ([]deprecatedAPI, error) {
	lr := &io.LimitedReader{R: r, N: limit}
	sc := bufio.NewScanner(lr)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	var out []deprecatedAPI
	for sc.Scan() {
		line := sc.Bytes()
		if rest, ok := bytes.CutPrefix(line, []byte("# TYPE ")); ok {
			if name, _, _ := bytes.Cut(rest, []byte(" ")); string(name) > deprecatedMetric {
				return out, nil
			}
			continue
		}
		if !bytes.HasPrefix(line, []byte(deprecatedMetric+"{")) {
			continue
		}
		l := metricLabels(string(line[len(deprecatedMetric):]))
		// Some APIs are deprecated, but no version is planned to remove them.
		if l["removed_release"] == "" {
			continue
		}
		out = append(out, deprecatedAPI{l["group"], l["version"], l["resource"], l["subresource"], l["removed_release"]})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if lr.N <= 0 {
		return nil, errMetricsTooLarge
	}
	return out, nil
}

var metricLabel = regexp.MustCompile(`([a-zA-Z_][a-zA-Z0-9_]*)="((?:[^"\\]|\\.)*)"`)

func metricLabels(s string) map[string]string {
	out := map[string]string{}
	for _, m := range metricLabel.FindAllStringSubmatch(s, -1) {
		out[m[1]] = m[2]
	}
	return out
}

// stats returns the numbers at the top of the page. A list that could not be
// read counts as empty.
func (s *snapshot) stats() ClusterStats {
	st := ClusterStats{
		Version:          s.version,
		Nodes:            len(s.nodes),
		Namespaces:       len(s.namespaces),
		MetricsAvailable: s.ok(srcNodeMetrics),
	}
	for i := range s.nodes {
		n := &s.nodes[i]
		if nodeReady(n) == corev1.ConditionTrue {
			st.NodesReady++
		}
		st.CPUAllocatable += rl(n.Status.Allocatable, corev1.ResourceCPU, true)
		st.MemAllocatable += rl(n.Status.Allocatable, corev1.ResourceMemory, false)
	}
	for i := range s.pods {
		p := &s.pods[i]
		if podFinished(p) {
			continue
		}
		st.Pods++
		if podReady(p) {
			st.PodsReady++
		}
		// A pod without a node reserves nothing yet.
		if p.Spec.NodeName != "" {
			r := podRequests(&p.Spec)
			st.CPURequests += r.cpu
			st.MemRequests += r.mem
		}
	}
	count := func(ready, wanted int32) {
		st.Workloads++
		if ready >= wanted {
			st.WorkloadsReady++
		}
	}
	for i := range s.deployments {
		count(s.deployments[i].Status.ReadyReplicas, replicas(s.deployments[i].Spec.Replicas))
	}
	for i := range s.statefulSets {
		count(s.statefulSets[i].Status.ReadyReplicas, replicas(s.statefulSets[i].Spec.Replicas))
	}
	for i := range s.daemonSets {
		count(s.daemonSets[i].Status.NumberReady, s.daemonSets[i].Status.DesiredNumberScheduled)
	}
	for _, u := range s.nodeUsage {
		st.CPUUsage += u.cpu
		st.MemUsage += u.mem
	}
	return st
}

// replicas returns the wanted number of pods. The default of the API is 1.
func replicas(n *int32) int32 {
	if n == nil {
		return 1
	}
	return *n
}

func podFinished(p *corev1.Pod) bool {
	return p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed
}

func podReady(p *corev1.Pod) bool {
	c := podCondition(p, corev1.PodReady)
	return c != nil && c.Status == corev1.ConditionTrue
}

func podCondition(p *corev1.Pod, t corev1.PodConditionType) *corev1.PodCondition {
	for i := range p.Status.Conditions {
		if p.Status.Conditions[i].Type == t {
			return &p.Status.Conditions[i]
		}
	}
	return nil
}

// nodeReady returns the status of the Ready condition. Unknown means that
// the kubelet does not report any more.
func nodeReady(n *corev1.Node) corev1.ConditionStatus {
	for _, c := range n.Status.Conditions {
		if c.Type == corev1.NodeReady {
			return c.Status
		}
	}
	return corev1.ConditionUnknown
}

// podRequests returns what the scheduler reserves for a pod: the sum of the
// containers and the sidecars, or the largest init container if it is more.
func podRequests(spec *corev1.PodSpec) usage {
	get := func(l corev1.ResourceList) usage {
		return usage{rl(l, corev1.ResourceCPU, true), rl(l, corev1.ResourceMemory, false)}
	}
	var sum, sidecars, peak usage
	for i := range spec.InitContainers {
		c := &spec.InitContainers[i]
		r := get(c.Resources.Requests)
		if isSidecar(c) {
			sidecars.cpu += r.cpu
			sidecars.mem += r.mem
			r = usage{}
		}
		peak.cpu = max(peak.cpu, sidecars.cpu+r.cpu)
		peak.mem = max(peak.mem, sidecars.mem+r.mem)
	}
	for i := range spec.Containers {
		r := get(spec.Containers[i].Resources.Requests)
		sum.cpu += r.cpu
		sum.mem += r.mem
	}
	out := usage{max(sum.cpu+sidecars.cpu, peak.cpu), max(sum.mem+sidecars.mem, peak.mem)}
	// The resources of the whole pod win over the ones of its containers.
	if spec.Resources != nil {
		r := get(spec.Resources.Requests)
		if r.cpu > 0 {
			out.cpu = r.cpu
		}
		if r.mem > 0 {
			out.mem = r.mem
		}
	}
	o := get(spec.Overhead)
	return usage{out.cpu + o.cpu, out.mem + o.mem}
}

// isSidecar tells if an init container runs as long as the pod.
func isSidecar(c *corev1.Container) bool {
	return c.RestartPolicy != nil && *c.RestartPolicy == corev1.ContainerRestartPolicyAlways
}
