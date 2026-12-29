package main

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

// A check looks for one kind of problem. It only reads the snapshot: it
// sends no request and it uses no AI.
type check struct {
	id    string
	title string
	// The check is skipped when one of the needed sources could not be read.
	needs []string
	// These sources make the findings better, but are not necessary.
	uses []string
	run  func(*checker) []Finding
}

var podSources = []string{srcReplicaSets, srcJobs, srcEvents}

// packChecks has the checks of each pack, in the order of the page. The
// order is important for "repeated-warnings": it must be the last one,
// because it reports only what no other check found.
var packChecks = map[string][]check{
	packOps: {
		{"node-not-ready", "Nodes that are not ready", []string{srcNodes}, []string{srcPods}, (*checker).nodeNotReady},
		{"node-pressure", "Nodes under pressure", []string{srcNodes}, nil, (*checker).nodePressure},
		{"pod-oom", "Out of memory", []string{srcPods}, podSources, (*checker).podOOM},
		{"pod-crashloop", "Crash loops", []string{srcPods}, podSources, (*checker).podCrashLoop},
		{"pod-image-pull", "Images that cannot be pulled", []string{srcPods}, podSources, (*checker).podImagePull},
		{"pod-config-error", "Containers that cannot start", []string{srcPods}, podSources, (*checker).podConfigError},
		{"pod-pending", "Pending pods", []string{srcPods}, append([]string{srcClaims, srcStorageClasses}, podSources...), (*checker).podPending},
		{"pod-not-ready", "Pods that are not ready", []string{srcPods}, podSources, (*checker).podNotReady},
		{"pod-restarts", "Pods that restart often", []string{srcPods}, podSources, (*checker).podRestarts},
		{"workload-unavailable", "Workloads with missing pods", []string{srcPods, srcDeployments, srcStatefulSets, srcDaemonSets}, podSources, (*checker).workloadUnavailable},
		{"pvc-pending", "Pending volume claims", []string{srcClaims, srcPods}, []string{srcStorageClasses, srcEvents, srcReplicaSets, srcJobs}, (*checker).claimPending},
		{"job-failed", "Failed jobs", []string{srcJobs}, []string{srcPods, srcEvents}, (*checker).jobFailed},
		{"service-no-endpoints", "Services without ready pods", []string{srcServices, srcPods, srcDeployments, srcStatefulSets, srcDaemonSets}, podSources, (*checker).serviceNoEndpoints},
		{"stuck-terminating", "Objects that are stuck in deletion", []string{srcPods, srcNamespaces}, []string{srcReplicaSets, srcJobs}, (*checker).stuckTerminating},
		{"cert-expiry", "TLS certificates that expire", []string{srcCerts}, nil, (*checker).certExpiry},
		{"webhook-down", "Admission webhooks that do not answer", []string{srcValidating, srcMutating, srcServices, srcPods}, nil, (*checker).webhookDown},
		{"apiservice-down", "Extension APIs that do not answer", []string{srcAPIServices}, nil, (*checker).apiServiceDown},
		{"repeated-warnings", "Repeated warning events", []string{srcEvents, srcPods}, []string{srcReplicaSets, srcJobs}, (*checker).repeatedWarnings},
	},
	packSecurity: {
		{"cluster-admin", "Accounts with full access", []string{srcClusterBindings}, []string{srcPods}, (*checker).clusterAdmin},
		{"privileged", "Privileged containers", templateSources, rootSources, (*checker).privileged},
		{"host-access", "Pods with access to the node", templateSources, rootSources, (*checker).hostAccess},
		{"env-secret", "Passwords in environment variables", templateSources, rootSources, (*checker).envSecret},
		{"exposed-service", "Services that are open to the outside", []string{srcServices}, nil, (*checker).exposedService},
		{"wildcard-role", "Roles with all permissions", []string{srcClusterRoles, srcRoles, srcClusterBindings, srcBindings}, nil, (*checker).wildcardRole},
		{"run-as-root", "Containers that can run as root", templateSources, rootSources, (*checker).runAsRoot},
		{"image-latest", "Images without a fixed version", templateSources, rootSources, (*checker).imageLatest},
		{"no-network-policy", "Namespaces without a network policy", []string{srcNetworkPolicies, srcPods}, nil, (*checker).noNetworkPolicy},
	},
	packCapacity: {
		{"near-memory-limit", "Containers near the memory limit", []string{srcPodMetrics, srcPods}, rootSources, (*checker).nearMemoryLimit},
		{"node-full", "Nodes that are almost full", []string{srcNodes, srcPods}, nil, (*checker).nodeFull},
		{"no-spare-node", "No room when a node fails", []string{srcNodes, srcPods}, nil, (*checker).noSpareNode},
		{"hpa-at-max", "Autoscalers at the maximum", []string{srcAutoscalers}, nil, (*checker).autoscalerAtMax},
		{"quota-near-limit", "Quotas that are almost full", []string{srcQuotas}, nil, (*checker).quotaNearLimit},
		{"cpu-at-limit", "Containers at the CPU limit", []string{srcPodMetrics, srcPods}, rootSources, (*checker).cpuAtLimit},
		{"over-requested", "Workloads that request too much", []string{srcPodMetrics, srcPods}, rootSources, (*checker).overRequested},
		{"no-memory-limit", "Containers without a memory limit", templateSources, append([]string{srcPodMetrics}, rootSources...), (*checker).noMemoryLimit},
		{"no-requests", "Containers without requests", templateSources, append([]string{srcPodMetrics}, rootSources...), (*checker).noRequests},
		{"no-probes", "Workloads without a readiness probe", append([]string{srcServices}, templateSources...), rootSources, (*checker).noProbes},
	},
	packUpgrade: {
		{"version-support", "Support of the Kubernetes version", nil, nil, (*checker).versionSupport},
		{"version-skew", "Versions of the nodes", []string{srcNodes}, nil, (*checker).versionSkew},
		{"removed-apis", "Use of APIs that go away", []string{srcDeprecated}, nil, (*checker).removedAPIs},
		{"pdb-blocks-drain", "Disruption budgets that block a drain", []string{srcBudgets}, nil, (*checker).budgetBlocksDrain},
		{"single-replica", "Workloads with one replica", []string{srcDeployments, srcStatefulSets, srcServices}, nil, (*checker).singleReplica},
	},
}

var (
	// templateSources have the settings of the workloads.
	templateSources = []string{srcPods, srcDeployments, srcStatefulSets, srcDaemonSets, srcCronJobs}
	// rootSources connect a pod with its Deployment or CronJob.
	rootSources = []string{srcReplicaSets, srcJobs}
)

// runChecks runs the checks of one pack. It is a pure function: the same
// snapshot and options give the same result, in the same order.
func runChecks(s *snapshot, pack string, opts checkOptions) checkResult {
	res := checkResult{Findings: []Finding{}}
	c := newChecker(s, opts)
	for _, ch := range packChecks[pack] {
		if reason := c.missing(ch); reason != "" {
			res.Skipped = append(res.Skipped, SkippedCheck{Check: ch.id, Title: ch.title, Reason: reason})
			continue
		}
		res.Done = append(res.Done, ch.id)
		for _, f := range ch.run(c) {
			f.Check, f.Pack = ch.id, pack
			for _, o := range f.Objects {
				c.seen[objKey(o)] = true
			}
			if len(f.Objects) > 0 && c.ownerUnsure(ch, f.Objects[0].Kind) {
				continue
			}
			f.Fixes = slices.DeleteFunc(f.Fixes, func(x Fix) bool { return !safeToCopy(x) })
			f.Count = len(f.Objects)
			if f.Count > maxFindingObjects {
				f.Objects = f.Objects[:maxFindingObjects]
			}
			res.Findings = append(res.Findings, f)
		}
	}
	// A finding belongs to the top owner of the pods. If the owners could not
	// be read this time, the same problem would get another ID. So the old
	// findings stay until the next run.
	for _, src := range rootSources {
		if s.unsure[src] {
			res.Skipped = append(res.Skipped, SkippedCheck{Check: "owners/" + src, Title: "Owners of some pods", Reason: s.failed[src]})
		}
	}
	res.Unknown = func(f *Finding) bool {
		i := slices.IndexFunc(packChecks[pack], func(ch check) bool { return ch.id == f.Check })
		return i >= 0 && slices.ContainsFunc(packChecks[pack][i].uses, func(src string) bool { return s.unsure[src] && slices.Contains(rootSources, src) })
	}
	// The order of the checks decides between findings of one severity.
	slices.SortStableFunc(res.Findings, func(a, b Finding) int { return cmp.Compare(sevRank(b.Severity), sevRank(a.Severity)) })
	return res
}

// ownerUnsure tells if an object is perhaps not the top owner of its pods,
// because the list with the owners could not be read.
func (c *checker) ownerUnsure(ch check, kind string) bool {
	switch kind {
	case "ReplicaSet":
		return c.s.unsure[srcReplicaSets] && slices.Contains(ch.uses, srcReplicaSets)
	case "Job":
		return c.s.unsure[srcJobs] && slices.Contains(ch.uses, srcJobs)
	}
	return false
}

// missing returns the reason why a check cannot run.
func (c *checker) missing(ch check) string {
	for _, src := range ch.needs {
		if c.s.ok(src) {
			continue
		}
		if r := c.s.failed[src]; r != "" {
			return r
		}
		return "The " + src + " were not read."
	}
	if ch.id == "version-support" || ch.id == "version-skew" {
		if _, _, ok := parseVersion(c.s.version); !ok {
			return "The version of the API server is not known."
		}
	}
	return ""
}

// workload is the top owner of some pods: the object that a person would
// change to repair them.
type workload struct {
	ref    ObjectRef
	labels map[string]string // of its pods
	spec   *corev1.PodSpec
	// template: the spec comes from the workload, not from one of its pods.
	template bool
	// wanted is -1 when the number of pods is not known.
	wanted, ready int32
	created       time.Time
	// managed is the tool that writes the workload, for example "Helm".
	managed string
	pods    []*corev1.Pod // without finished pods, by name
	// notes has the messages of failed conditions, for example of a quota.
	notes []string
	// unavailableSince is the time of a condition that says that pods are
	// missing.
	unavailableSince time.Time
	paused           bool // a suspended CronJob
}

func (w *workload) title() string { return objTitle(w.ref) }

// objTitle writes an object for a title: "Deployment shop/api".
func objTitle(r ObjectRef) string {
	if r.Namespace == "" {
		return r.Kind + " " + r.Name
	}
	return r.Kind + " " + r.Namespace + "/" + r.Name
}

func objKey(r ObjectRef) string { return r.Key + "\x00" + r.Namespace + "\x00" + r.Name }

// checker has the snapshot and the indexes that more than one check uses.
type checker struct {
	s       *snapshot
	opts    checkOptions
	now     time.Time
	ignored map[string]bool

	workloads []*workload // sorted
	byRoot    map[string]*workload
	podRoot   map[string]*workload // by "namespace/pod"
	podsIn    map[string][]*corev1.Pod
	failed    map[string][]*corev1.Pod // failed pods of a Job, by "namespace/job"
	revisions map[string][]replicaSet  // of a Deployment, the newest first
	events    map[string][]*warningEvent
	badNodes  map[string]bool

	issues map[string][]podGroup // by check
	broken map[string]string     // by workload: "is in a crash loop"
	// claims are the claims that pvc-pending reports, by "namespace/claim".
	claimGroups []claimGroup
	claims      map[string]bool
	// seen has the objects of all findings until now.
	seen map[string]bool
}

const (
	// eventAge: older events say nothing about the state of now.
	eventAge = time.Hour
	// rolloutEvidenceAge: a change in this time can be the cause.
	rolloutEvidenceAge = 24 * time.Hour
)

func newChecker(s *snapshot, opts checkOptions) *checker {
	c := &checker{
		s: s, opts: opts, now: opts.Now,
		ignored:   map[string]bool{},
		byRoot:    map[string]*workload{},
		podRoot:   map[string]*workload{},
		podsIn:    map[string][]*corev1.Pod{},
		failed:    map[string][]*corev1.Pod{},
		revisions: map[string][]replicaSet{},
		events:    map[string][]*warningEvent{},
		badNodes:  map[string]bool{},
		broken:    map[string]string{},
		claims:    map[string]bool{},
		seen:      map[string]bool{},
	}
	for _, ns := range opts.IgnoredNamespaces {
		c.ignored[ns] = true
	}
	for i := range s.nodes {
		if nodeReady(&s.nodes[i]) != corev1.ConditionTrue {
			c.badNodes[s.nodes[i].Name] = true
		}
	}
	for i := range s.events {
		e := &s.events[i]
		if e.kind != "" && e.name != "" && c.since(e.last) <= eventAge {
			k := objKey(c.refFor(e.apiVersion, e.kind, e.namespace, e.name))
			c.events[k] = append(c.events[k], e)
		}
	}
	c.addWorkloads()
	c.addPods()
	c.findClaims()
	c.classifyPods()
	return c
}

func (c *checker) since(t time.Time) time.Duration { return c.now.Sub(t) }

func (c *checker) addWorkloads() {
	add := func(kind string, m *metav1.ObjectMeta, t *corev1.PodTemplateSpec, wanted, ready int32) *workload {
		w := &workload{
			ref: builtinRef(kind, m.Namespace, m.Name), labels: t.Labels, spec: &t.Spec, template: true,
			wanted: wanted, ready: ready, created: m.CreationTimestamp.Time, managed: managedBy(m),
		}
		c.workloads = append(c.workloads, w)
		c.byRoot[objKey(w.ref)] = w
		return w
	}
	for i := range c.s.deployments {
		d := &c.s.deployments[i]
		w := add("Deployment", &d.ObjectMeta, &d.Spec.Template, replicas(d.Spec.Replicas), d.Status.ReadyReplicas)
		for _, cond := range d.Status.Conditions {
			switch {
			case cond.Type == "ReplicaFailure" && cond.Status == corev1.ConditionTrue:
				w.notes = append(w.notes, cond.Message)
				w.unavailableSince = cond.LastTransitionTime.Time
			case cond.Type == "Progressing" && cond.Reason == "ProgressDeadlineExceeded":
				// The deadline itself is the wait time.
				w.unavailableSince = c.now.Add(-24 * time.Hour)
			case cond.Type == "Available" && cond.Status == corev1.ConditionFalse && w.unavailableSince.IsZero():
				w.unavailableSince = cond.LastTransitionTime.Time
			}
		}
	}
	for i := range c.s.statefulSets {
		d := &c.s.statefulSets[i]
		add("StatefulSet", &d.ObjectMeta, &d.Spec.Template, replicas(d.Spec.Replicas), d.Status.ReadyReplicas)
	}
	for i := range c.s.daemonSets {
		d := &c.s.daemonSets[i]
		add("DaemonSet", &d.ObjectMeta, &d.Spec.Template, d.Status.DesiredNumberScheduled, d.Status.NumberReady)
	}
	for i := range c.s.cronJobs {
		d := &c.s.cronJobs[i]
		w := add("CronJob", &d.ObjectMeta, &d.Spec.JobTemplate.Spec.Template, -1, 0)
		w.paused = d.Spec.Suspend != nil && *d.Spec.Suspend
	}
	for _, r := range c.s.replicaSets {
		if r.owner != nil && r.owner.Kind == "Deployment" {
			k := objKey(builtinRef("Deployment", r.namespace, r.owner.Name))
			c.revisions[k] = append(c.revisions[k], r)
		}
	}
	for _, list := range c.revisions {
		slices.SortFunc(list, func(a, b replicaSet) int { return cmp.Compare(b.revision, a.revision) })
	}
}

func (c *checker) addPods() {
	replicaSets := map[string]*metav1.OwnerReference{}
	for i := range c.s.replicaSets {
		r := &c.s.replicaSets[i]
		if r.owner != nil {
			replicaSets[r.namespace+"/"+r.name] = r.owner
		}
	}
	jobs := map[string]*metav1.OwnerReference{}
	for i := range c.s.jobs {
		j := &c.s.jobs[i]
		if o := metav1.GetControllerOfNoCopy(j); o != nil {
			jobs[j.Namespace+"/"+j.Name] = o
		}
	}
	root := func(p *corev1.Pod) ObjectRef {
		o := metav1.GetControllerOfNoCopy(p)
		if o == nil || o.Kind == "Node" {
			return builtinRef("Pod", p.Namespace, p.Name)
		}
		up := map[string]map[string]*metav1.OwnerReference{"ReplicaSet": replicaSets, "Job": jobs}[o.Kind][p.Namespace+"/"+o.Name]
		if up != nil {
			o = up
		} else if hash := p.Labels["pod-template-hash"]; o.Kind == "ReplicaSet" && hash != "" {
			// The ReplicaSets could not be read. A Deployment adds the hash
			// of the template to its own name.
			if name, ok := strings.CutSuffix(o.Name, "-"+hash); ok {
				return builtinRef("Deployment", p.Namespace, name)
			}
		}
		return c.refFor(o.APIVersion, o.Kind, p.Namespace, o.Name)
	}
	for i := range c.s.pods {
		p := &c.s.pods[i]
		if podFinished(p) {
			if o := metav1.GetControllerOfNoCopy(p); o != nil && o.Kind == "Job" {
				k := p.Namespace + "/" + o.Name
				c.failed[k] = append(c.failed[k], p)
			}
			continue
		}
		r := root(p)
		w := c.byRoot[objKey(r)]
		if w == nil {
			w = &workload{ref: r, labels: p.Labels, spec: &p.Spec, wanted: -1, created: p.CreationTimestamp.Time, managed: managedBy(&p.ObjectMeta)}
			c.workloads = append(c.workloads, w)
			c.byRoot[objKey(r)] = w
		}
		w.pods = append(w.pods, p)
		c.podRoot[p.Namespace+"/"+p.Name] = w
		c.podsIn[p.Namespace] = append(c.podsIn[p.Namespace], p)
	}
	byName := func(a, b *corev1.Pod) int { return strings.Compare(a.Name, b.Name) }
	for _, w := range c.workloads {
		slices.SortFunc(w.pods, byName)
	}
	for _, list := range c.failed {
		slices.SortFunc(list, byName)
	}
	slices.SortFunc(c.workloads, func(a, b *workload) int { return compareRefs(a.ref, b.ref) })
}

func compareRefs(a, b ObjectRef) int {
	return cmp.Or(strings.Compare(a.Namespace, b.Namespace), strings.Compare(a.Key, b.Key), strings.Compare(a.Name, b.Name))
}

// managedBy finds the tool that would overwrite a manual change.
func managedBy(m *metav1.ObjectMeta) string {
	l := m.Labels
	switch {
	case m.Annotations["argocd.argoproj.io/tracking-id"] != "" || l["argocd.argoproj.io/instance"] != "":
		return "Argo CD"
	case l["helm.toolkit.fluxcd.io/name"] != "" || l["kustomize.toolkit.fluxcd.io/name"] != "":
		return "Flux"
	case m.Annotations["meta.helm.sh/release-name"] != "" || l["app.kubernetes.io/managed-by"] == "Helm":
		return "Helm"
	}
	if o := metav1.GetControllerOfNoCopy(m); o != nil && o.Kind != "ReplicaSet" && o.Kind != "Job" && o.Kind != "Node" {
		return "The " + o.Kind + " " + o.Name
	}
	return ""
}

// builtinKeys has the key of the built-in kinds that a finding can show.
var builtinKeys = map[string]string{
	"Pod": "pods", "Node": "nodes", "Namespace": "namespaces", "Service": "services", "Secret": "secrets",
	"ConfigMap": "configmaps", "ServiceAccount": "serviceaccounts", "ResourceQuota": "resourcequotas",
	"PersistentVolumeClaim": "persistentvolumeclaims", "PersistentVolume": "persistentvolumes",
	"Endpoints": "endpoints", "ReplicationController": "replicationcontrollers",
	"Deployment": "deployments.apps", "ReplicaSet": "replicasets.apps", "StatefulSet": "statefulsets.apps", "DaemonSet": "daemonsets.apps",
	"Job": "jobs.batch", "CronJob": "cronjobs.batch",
	"Ingress":                        "ingresses.networking.k8s.io",
	"HorizontalPodAutoscaler":        "horizontalpodautoscalers.autoscaling",
	"PodDisruptionBudget":            "poddisruptionbudgets.policy",
	"StorageClass":                   "storageclasses.storage.k8s.io",
	"ClusterRole":                    "clusterroles.rbac.authorization.k8s.io",
	"ClusterRoleBinding":             "clusterrolebindings.rbac.authorization.k8s.io",
	"Role":                           "roles.rbac.authorization.k8s.io",
	"RoleBinding":                    "rolebindings.rbac.authorization.k8s.io",
	"ValidatingWebhookConfiguration": "validatingwebhookconfigurations.admissionregistration.k8s.io",
	"MutatingWebhookConfiguration":   "mutatingwebhookconfigurations.admissionregistration.k8s.io",
	"APIService":                     "apiservices.apiregistration.k8s.io",
}

func builtinRef(kind, ns, name string) ObjectRef {
	return ObjectRef{Key: builtinKeys[kind], Kind: kind, Namespace: ns, Name: name}
}

// refFor makes the reference of an object that another object names.
func (c *checker) refFor(apiVersion, kind, ns, name string) ObjectRef {
	group, _, ok := strings.Cut(apiVersion, "/")
	if !ok {
		group = ""
	}
	r := builtinRef(kind, ns, name)
	if kind == "Node" || kind == "Namespace" || kind == "PersistentVolume" {
		r.Namespace = "" // some components write their events with a namespace
	}
	if key := c.s.kindKeys[group+"/"+kind]; key != "" {
		r.Key = key
	} else if r.Key == "" || !isBuiltinGroup(group) {
		r.Key = strings.ToLower(pluralKind(kind))
		if group != "" {
			r.Key += "." + group
		}
	}
	return r
}

func withNote(r ObjectRef, note string) ObjectRef {
	r.Note = note
	return r
}

// --- Texts ---

// ageText writes a duration with one unit: "3 min", "2 h", "5 days".
func ageText(d time.Duration) string {
	d = max(d, 0)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < 2*time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h", int(d.Hours()))
	}
	return fmt.Sprintf("%d days", int(d.Hours()/24))
}

func (c *checker) ago(t time.Time) string {
	if t.IsZero() {
		return "at an unknown time"
	}
	return ageText(c.since(t)) + " ago"
}

// plural writes a number with its word: "1 pod", "3 pods".
func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	if strings.HasSuffix(word, "s") || strings.HasSuffix(word, "x") {
		return strconv.Itoa(n) + " " + word + "es"
	}
	if strings.HasSuffix(word, "y") {
		return strconv.Itoa(n) + " " + strings.TrimSuffix(word, "y") + "ies"
	}
	return strconv.Itoa(n) + " " + word + "s"
}

// choose returns the singular or the plural form of a verb.
func choose(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

const maxMessage = 300

// oneLine makes a message of the cluster short enough for a list.
func oneLine(msg string) string {
	return redactAndCut(strings.Join(strings.Fields(msg), " "), maxMessage, false)
}

// firstNames joins some names and tells how many more there are.
func firstNames(names []string, limit int) string {
	if len(names) <= limit {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:limit], ", "), len(names)-limit)
}

// eventLines returns at most 3 warnings of the last hour: the newest event of
// each reason. Skip has the reasons and messages that the finding already
// shows.
func (c *checker) eventLines(refs []ObjectRef, skip ...string) []string {
	newest := map[string]*warningEvent{}
	for _, r := range refs {
		for _, e := range c.events[objKey(r)] {
			if slices.Contains(skip, e.reason) || slices.Contains(skip, oneLine(e.message)) {
				continue
			}
			if old := newest[e.reason]; old == nil || e.last.After(old.last) || (e.last.Equal(old.last) && e.message < old.message) {
				newest[e.reason] = e
			}
		}
	}
	list := slices.Collect(maps.Values(newest))
	slices.SortFunc(list, func(a, b *warningEvent) int {
		return cmp.Or(b.last.Compare(a.last), strings.Compare(a.reason, b.reason))
	})
	var out []string
	for _, e := range list[:min(len(list), 3)] {
		out = append(out, c.eventText(e))
	}
	return out
}

func (c *checker) eventText(e *warningEvent) string {
	times := ""
	if e.count > 1 {
		times = fmt.Sprintf("%d times, ", e.count)
	}
	return fmt.Sprintf("Event %s (%s%s): %s", e.reason, times, c.ago(e.last), oneLine(e.message))
}

// rootEvidence adds what is known about the workload: its ready pods, its
// last change and its warnings.
func (c *checker) rootEvidence(w *workload, skip ...string) []string {
	var out []string
	if w.wanted > 0 {
		out = append(out, fmt.Sprintf("%d of %d pods are ready", w.ready, w.wanted))
	}
	for _, n := range w.notes {
		out = append(out, oneLine(n))
	}
	refs := []ObjectRef{w.ref}
	rs := c.revisions[objKey(w.ref)]
	if len(rs) > 0 && c.since(rs[0].created) <= rolloutEvidenceAge {
		out = append(out, fmt.Sprintf("Revision %d rolled out %s", rs[0].revision, c.ago(rs[0].created)))
	}
	for _, r := range rs {
		refs = append(refs, builtinRef("ReplicaSet", r.namespace, r.name))
	}
	for _, p := range w.pods {
		refs = append(refs, builtinRef("Pod", p.Namespace, p.Name))
	}
	return append(out, c.eventLines(refs, append(skip, w.notes...)...)...)
}

// --- Pods ---

const (
	recentCrash     = 10 * time.Minute
	pendingGrace    = 5 * time.Minute
	pendingCritical = 30 * time.Minute
	notReadyGrace   = 10 * time.Minute
	recentStop      = 24 * time.Hour
)

// podIssue is the main problem of one pod.
type podIssue struct {
	check     string
	pod       *corev1.Pod
	container string // empty when the problem is the whole pod
	image     string
	reason    string
	message   string
	restarts  int32
	stop      *corev1.ContainerStateTerminated
	loop      bool // the container starts and stops again and again
	since     time.Time
}

// podGroup has the pods of one workload with the same problem.
type podGroup struct {
	w      *workload
	issues []podIssue
}

// issueRank decides which problem of a pod is reported.
var issueRank = map[string]int{
	"pod-image-pull": 7, "pod-config-error": 6, "pod-oom": 5, "pod-crashloop": 4, "pod-pending": 3, "pod-not-ready": 2, "pod-restarts": 1,
}

// issueText completes "Deployment shop/api ...".
var issueText = map[string]string{
	"pod-image-pull":   "cannot pull its image",
	"pod-config-error": "has a container that cannot start",
	"pod-oom":          "runs out of memory",
	"pod-crashloop":    "is in a crash loop",
	"pod-pending":      "has pending pods",
	"pod-not-ready":    "has pods that are not ready",
	"pod-restarts":     "restarts often",
}

// classifyPods finds the main problem of each pod and groups the pods by
// workload.
func (c *checker) classifyPods() {
	c.issues = map[string][]podGroup{}
	for _, w := range c.workloads {
		found := map[string][]podIssue{}
		for _, p := range w.pods {
			if is := c.podProblem(w, p); is != nil {
				found[is.check] = append(found[is.check], *is)
			}
		}
		// A container that uses too much memory can also stop with another
		// exit code. It is still one problem.
		if oom := found["pod-oom"]; len(oom) > 0 {
			found["pod-crashloop"] = slices.DeleteFunc(found["pod-crashloop"], func(i podIssue) bool {
				return i.container == oom[0].container
			})
		}
		// Pods that are not ready are a result of a bigger problem.
		for _, main := range []string{"pod-image-pull", "pod-config-error", "pod-oom", "pod-crashloop"} {
			if len(found[main]) > 0 {
				delete(found, "pod-not-ready")
				delete(found, "pod-restarts")
			}
		}
		best := 0
		for id, issues := range found {
			if len(issues) == 0 {
				continue
			}
			c.issues[id] = append(c.issues[id], podGroup{w, issues})
			if issueRank[id] > best {
				best = issueRank[id]
				c.broken[objKey(w.ref)] = issueText[id]
			}
		}
	}
}

func (c *checker) podProblem(w *workload, p *corev1.Pod) *podIssue {
	if p.DeletionTimestamp != nil {
		return nil // see stuck-terminating
	}
	var worst *podIssue
	for _, list := range []struct {
		init   bool
		states []corev1.ContainerStatus
	}{{true, p.Status.InitContainerStatuses}, {false, p.Status.ContainerStatuses}} {
		for i := range list.states {
			is := c.containerProblem(p, &list.states[i], list.init)
			if is != nil && (worst == nil || issueRank[is.check] > issueRank[worst.check] || (is.loop && !worst.loop && is.check == worst.check)) {
				worst = is
			}
		}
	}
	if worst != nil && worst.check != "pod-restarts" {
		return worst
	}
	if p.Status.Phase == corev1.PodPending {
		if is := c.pendingProblem(p); is != nil {
			return is
		}
		return worst
	}
	// The containers of a Job stop one after the other: this is normal. And
	// when the node is down, the node is the problem.
	if p.Spec.RestartPolicy != corev1.RestartPolicyAlways && p.Spec.RestartPolicy != "" || c.badNodes[p.Spec.NodeName] {
		return worst
	}
	r := podCondition(p, corev1.PodReady)
	if p.Status.Phase == corev1.PodRunning && r != nil && r.Status != corev1.ConditionTrue && c.since(r.LastTransitionTime.Time) > notReadyGrace {
		is := &podIssue{check: "pod-not-ready", pod: p, reason: r.Reason, message: r.Message, since: r.LastTransitionTime.Time}
		for _, st := range p.Status.ContainerStatuses {
			if !st.Ready {
				is.container, is.image = st.Name, st.Image
				break
			}
		}
		return is
	}
	return worst
}

// lastStop returns the last time that a container stopped.
func lastStop(st *corev1.ContainerStatus) *corev1.ContainerStateTerminated {
	if st.State.Terminated != nil {
		return st.State.Terminated
	}
	return st.LastTerminationState.Terminated
}

// startFailed tells if the runtime could not start the process, for example
// because the command does not exist.
func startFailed(t *corev1.ContainerStateTerminated) bool {
	return t.Reason == "StartError" || t.Reason == "ContainerCannotRun"
}

func (c *checker) containerProblem(p *corev1.Pod, st *corev1.ContainerStatus, init bool) *podIssue {
	is := &podIssue{pod: p, container: st.Name, image: st.Image, restarts: st.RestartCount, stop: lastStop(st), since: p.CreationTimestamp.Time}
	// This container did its work.
	if t := st.State.Terminated; t != nil && t.ExitCode == 0 && (init || p.Spec.RestartPolicy != corev1.RestartPolicyAlways) {
		return nil
	}
	waiting := ""
	if w := st.State.Waiting; w != nil {
		waiting = w.Reason
		is.reason, is.message = w.Reason, w.Message
		switch w.Reason {
		case "ImagePullBackOff", "ErrImagePull", "InvalidImageName", "ErrImageNeverPull", "ImageInspectError", "RegistryUnavailable":
			is.check = "pod-image-pull"
			return is
		case "CreateContainerConfigError", "CreateContainerError", "RunContainerError":
			is.check = "pod-config-error"
			return is
		}
	}
	t := is.stop
	if t != nil && startFailed(t) && (waiting != "" || c.since(t.FinishedAt.Time) < recentCrash) {
		is.check, is.reason, is.message = "pod-config-error", t.Reason, t.Message
		return is
	}
	// Between two crashes the container runs for a short time. It must not
	// look healthy then, so also look at the last stop. A container that ran
	// for a long time before the stop is not in a loop.
	is.loop = waiting == "CrashLoopBackOff" || (st.RestartCount >= 3 && t != nil &&
		c.since(t.FinishedAt.Time) < recentCrash && t.FinishedAt.Sub(t.StartedAt.Time) < recentCrash)
	recent := t != nil && c.since(t.FinishedAt.Time) < recentStop
	switch {
	case t != nil && t.Reason == "OOMKilled" && (is.loop || recent):
		is.check = "pod-oom"
	case is.loop:
		is.check = "pod-crashloop"
	// "Unknown" means that the node restarted: that is not a problem of the
	// container.
	case st.RestartCount >= 5 && recent && t.Reason != "Unknown" && t.Reason != "ContainerStatusUnknown":
		is.check = "pod-restarts"
	default:
		return nil
	}
	return is
}

func (c *checker) pendingProblem(p *corev1.Pod) *podIssue {
	age := c.since(p.CreationTimestamp.Time)
	if age <= pendingGrace {
		return nil
	}
	is := &podIssue{check: "pod-pending", pod: p, since: p.CreationTimestamp.Time}
	if s := podCondition(p, corev1.PodScheduled); s != nil && s.Status != corev1.ConditionTrue {
		// Another controller keeps the pod back until it is its turn.
		if s.Reason == corev1.PodReasonSchedulingGated {
			return nil
		}
		// The end of the message tells about other pods that could stop.
		msg, _, _ := strings.Cut(s.Message, " preemption: ")
		is.reason, is.message = s.Reason, msg
		return is
	}
	// The pod has a node, but its containers do not start.
	for _, list := range [][]corev1.ContainerStatus{p.Status.InitContainerStatuses, p.Status.ContainerStatuses} {
		for _, st := range list {
			if st.State.Running != nil || st.State.Waiting != nil {
				is.container, is.image = st.Name, st.Image
				if st.State.Waiting != nil {
					is.reason, is.message = st.State.Waiting.Reason, st.State.Waiting.Message
				}
				return is
			}
		}
	}
	return is
}

// podFinding makes the common part of a finding about pods.
func (c *checker) podFinding(g podGroup, id, sev, title, detail string, evidence []string, skip []string, fixes []Fix) Finding {
	r := g.w.ref
	f := Finding{
		ID: findingID(id, r.Key, r.Namespace, r.Name), Severity: sev, Title: title, Detail: detail,
		Namespace: r.Namespace, Fixes: fixes,
	}
	if r.Kind != "Pod" {
		f.Objects = append(f.Objects, r)
	}
	for _, is := range g.issues {
		note := ""
		if is.container != "" {
			note = "container " + is.container
		}
		f.Objects = append(f.Objects, withNote(builtinRef("Pod", is.pod.Namespace, is.pod.Name), note))
	}
	f.Evidence = append(evidence, c.rootEvidence(g.w, skip...)...)
	return f
}

// exitMeaning explains the exit codes that have a fixed meaning.
var exitMeaning = map[int32]string{
	0:   "the process ended without an error, but Kubernetes expects it to run all the time",
	1:   "an error in the app",
	2:   "an error in the app or in its arguments",
	126: "the command is not executable",
	127: "the command does not exist in the image",
	134: "the process stopped itself (abort)",
	137: "the process was killed, for example because a liveness probe failed",
	139: "the process used memory that is not its own (segmentation fault)",
	143: "the process was asked to stop",
}

// stopLines has one line for each container and exit code of a group.
func (c *checker) stopLines(issues []podIssue) []string {
	type line struct {
		text     string
		restarts int32
		last     time.Time
		pods     int
	}
	var keys []string
	lines := map[string]*line{}
	for _, is := range issues {
		if is.stop == nil {
			continue
		}
		text := fmt.Sprintf("Container %s: exit code %d", is.container, is.stop.ExitCode)
		if r := is.stop.Reason; r != "" && r != "Error" && r != "Completed" {
			text += " (" + r + ")"
		}
		l := lines[text]
		if l == nil {
			l = &line{text: text}
			lines[text] = l
			keys = append(keys, text)
		}
		l.pods++
		l.restarts = max(l.restarts, is.restarts)
		if is.stop.FinishedAt.After(l.last) {
			l.last = is.stop.FinishedAt.Time
		}
	}
	slices.Sort(keys)
	var out []string
	for _, k := range keys[:min(len(keys), 3)] {
		l := lines[k]
		text := l.text + ", " + plural(int(l.restarts), "restart")
		if l.pods > 1 {
			text = fmt.Sprintf("%s in %d pods, up to %s", l.text, l.pods, plural(int(l.restarts), "restart"))
		}
		out = append(out, text+", last stop "+c.ago(l.last))
	}
	return out
}

func (c *checker) podCrashLoop() []Finding {
	var out []Finding
	for _, g := range c.issues["pod-crashloop"] {
		is := g.issues[0]
		detail := fmt.Sprintf("The container %s starts and stops again and again.", is.container)
		if is.stop != nil {
			detail += fmt.Sprintf(" The last exit code was %d", is.stop.ExitCode)
			if m := exitMeaning[is.stop.ExitCode]; m != "" {
				detail += ": " + m
			}
			detail += "."
		}
		detail += " The log before the last stop usually has the reason."
		fixes := []Fix{c.previousLogFix(is.pod.Namespace, is.pod.Name, is.container), c.describeFix(podRef(is.pod))}
		fixes = append(fixes, c.rollbackFix(g.w)...)
		out = append(out, c.podFinding(g, "pod-crashloop", sevCritical, g.w.title()+" is in a crash loop", detail,
			c.stopLines(g.issues), []string{"BackOff"}, fixes))
	}
	return out
}

func podRef(p *corev1.Pod) ObjectRef { return builtinRef("Pod", p.Namespace, p.Name) }

func (c *checker) podOOM() []Finding {
	var out []Finding
	for _, g := range c.issues["pod-oom"] {
		sev, is := sevWarning, g.issues[0]
		for _, x := range g.issues {
			if x.loop {
				sev, is = sevCritical, x
				break
			}
		}
		var limit float64
		if ct := findContainer(&is.pod.Spec, is.container); ct != nil {
			limit = rl(ct.Resources.Limits, corev1.ResourceMemory, false)
		}
		ownLimit := limit > 0
		if !ownLimit && is.pod.Spec.Resources != nil {
			limit = rl(is.pod.Spec.Resources.Limits, corev1.ResourceMemory, false)
		}
		title := g.w.title() + " runs out of memory"
		detail := fmt.Sprintf("The container %s used more memory than its limit of %s, and Kubernetes stopped it.", is.container, memText(limit))
		if limit == 0 {
			detail = fmt.Sprintf("The container %s has no memory limit. The node had no free memory left and stopped it.", is.container)
		}
		if sev == sevCritical {
			detail += " It stops again after each start."
		} else {
			detail += " It runs again now, but this can come back."
		}
		fixes := []Fix{c.previousLogFix(is.pod.Namespace, is.pod.Name, is.container), c.describeFix(podRef(is.pod))}
		if ownLimit && canSetResources(g.w.ref.Kind) {
			next := memQuantity(2 * limit)
			fixes = append(fixes, c.setResourcesFix("Double the memory limit to "+next, g.w, is.container, "", "memory="+next,
				"This starts new pods. If the memory grows without end, a higher limit only gives you more time."))
		}
		fixes = append(fixes, c.rollbackFix(g.w)...)
		out = append(out, c.podFinding(g, "pod-oom", sev, title, detail, c.stopLines(g.issues), []string{"BackOff"}, fixes))
	}
	return out
}

func findContainer(spec *corev1.PodSpec, name string) *corev1.Container {
	for _, list := range [][]corev1.Container{spec.Containers, spec.InitContainers} {
		for i := range list {
			if list[i].Name == name {
				return &list[i]
			}
		}
	}
	return nil
}

// issueMessages returns the different messages of a group, at most 3.
func issueMessages(issues []podIssue) []string {
	var out []string
	for _, is := range issues {
		text := oneLine(is.message)
		if is.reason != "" && !strings.Contains(text, is.reason) {
			text = strings.TrimSuffix(is.reason+": "+text, ": ")
		}
		if text != "" && len(out) < 3 && !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	return out
}

// pullError returns the answer of the registry. Between two tries, older
// versions of Kubernetes show only "Back-off pulling image": then the answer
// is in an event.
func (c *checker) pullError(is *podIssue) string {
	if _, msg, ok := strings.Cut(is.message, "ErrImagePull: "); ok {
		return msg
	}
	if is.reason != "ImagePullBackOff" {
		return is.message
	}
	var newest *warningEvent
	for _, e := range c.events[objKey(podRef(is.pod))] {
		if strings.HasPrefix(e.message, "Failed to pull image") && (newest == nil || e.last.After(newest.last)) {
			newest = e
		}
	}
	if newest == nil {
		return is.message
	}
	return newest.message
}

func (c *checker) podImagePull() []Finding {
	var out []Finding
	for _, g := range c.issues["pod-image-pull"] {
		for i := range g.issues {
			g.issues[i].message = c.pullError(&g.issues[i])
		}
		is := g.issues[0]
		image := is.image
		if ct := findContainer(&is.pod.Spec, is.container); ct != nil {
			image = ct.Image
		}
		detail := fmt.Sprintf("The node cannot get the image %s of the container %s, so the container does not start.", image, is.container)
		msg := strings.ToLower(is.message)
		switch {
		case is.reason == "InvalidImageName":
			detail += " The name of the image is not valid."
		case strings.Contains(msg, "toomanyrequests") || strings.Contains(msg, "429"):
			detail += " The registry limits the number of downloads."
		case strings.Contains(msg, "unauthorized") || strings.Contains(msg, "denied") || strings.Contains(msg, "forbidden") || strings.Contains(msg, "401") || strings.Contains(msg, "403"):
			detail += " The registry refused the access: check the pull secret, and that the image exists."
		case strings.Contains(msg, "not found") || strings.Contains(msg, "manifest unknown"):
			detail += " The registry does not have this image or tag: check the name."
		case strings.Contains(msg, "no such host") || strings.Contains(msg, "timeout") || strings.Contains(msg, "connection refused"):
			detail += " The node cannot connect to the registry."
		}
		fixes := []Fix{c.describeFix(podRef(is.pod))}
		fixes = append(fixes, c.rollbackFix(g.w)...)
		// The events only repeat the message of the container.
		out = append(out, c.podFinding(g, "pod-image-pull", sevCritical, g.w.title()+" cannot pull its image", detail,
			issueMessages(g.issues), []string{"BackOff", "Failed"}, fixes))
	}
	return out
}

func (c *checker) podConfigError() []Finding {
	var out []Finding
	for _, g := range c.issues["pod-config-error"] {
		is := g.issues[0]
		detail := fmt.Sprintf("The node cannot start the container %s.", is.container)
		msg := is.message
		fixes := []Fix{c.describeFix(podRef(is.pod))}
		switch {
		case is.reason == "CreateContainerConfigError":
			detail += " The pod uses a Secret, a ConfigMap or a setting that does not exist or is not valid."
			fixes = append(fixes, readFix("List the ConfigMaps and the names of the Secrets", c.kubectl(is.pod.Namespace, "get", "configmaps,secrets")))
		case strings.Contains(msg, "executable file not found") || strings.Contains(msg, "no such file or directory"):
			detail += " The command does not exist in the image."
		case strings.Contains(msg, "permission denied"):
			detail += " The command in the image is not executable."
		}
		fixes = append(fixes, c.rollbackFix(g.w)...)
		out = append(out, c.podFinding(g, "pod-config-error", sevCritical, g.w.title()+" has a container that cannot start", detail,
			issueMessages(g.issues), []string{"BackOff", "Failed"}, fixes))
	}
	return out
}

func (c *checker) podPending() []Finding {
	var out []Finding
	for _, g := range c.issues["pod-pending"] {
		oldest := g.issues[0]
		for _, is := range g.issues {
			if is.since.Before(oldest.since) {
				oldest = is
			}
		}
		sev := sevWarning
		if c.since(oldest.since) > pendingCritical {
			sev = sevCritical
		}
		p := oldest.pod
		n := len(g.issues)
		title := fmt.Sprintf("%s has %s", g.w.title(), plural(n, "pending pod"))
		if g.w.ref.Kind == "Pod" {
			title = g.w.title() + " is pending"
		}
		detail := "The pod has a node, but its containers do not start."
		evidence := []string{fmt.Sprintf("%s for %s", choose(n, "Pending", "The oldest one is pending"), ageText(c.since(oldest.since)))}
		if p.Spec.NodeName == "" {
			var more []string
			detail, more = c.scheduleText(oldest)
			evidence = append(evidence, more...)
		} else if ct := oldest.container; ct != "" && oldest.reason == "" {
			detail = fmt.Sprintf("The init container %s runs, but does not end. The other containers start after it.", ct)
		}
		messages := issueMessages(g.issues)
		evidence = append(evidence, messages...)
		skip := []string{"BackOff"}
		if p.Spec.NodeName == "" {
			skip = append(skip, "FailedScheduling") // the same as the message
		}
		for _, name := range podClaims(p) {
			if c.claims[p.Namespace+"/"+name] {
				// The claim is the problem, and it has its own finding.
				sev = sevWarning
				evidence = append(evidence, fmt.Sprintf("The pod waits for the volume claim %s: see the finding about this claim", name))
			}
		}
		fixes := []Fix{c.describeFix(podRef(p))}
		if strings.Contains(oldest.message, "Insufficient") || strings.Contains(oldest.message, "Too many pods") {
			fixes = append(fixes, readFix("Show how much of each node is reserved", c.kubectl("", "describe", "nodes")+" | grep -A 10 'Allocated resources'"))
		}
		out = append(out, c.podFinding(g, "pod-pending", sev, title, detail, evidence, skip, fixes))
	}
	return out
}

// scheduleText explains the message of the scheduler.
func (c *checker) scheduleText(is podIssue) (detail string, evidence []string) {
	msg := is.message
	req := podRequests(&is.pod.Spec)
	var largest usage
	for i := range c.s.nodes {
		a := c.s.nodes[i].Status.Allocatable
		largest.cpu = max(largest.cpu, rl(a, corev1.ResourceCPU, true))
		largest.mem = max(largest.mem, rl(a, corev1.ResourceMemory, false))
	}
	known := len(c.s.nodes) > 0
	switch {
	case known && req.mem > largest.mem:
		return fmt.Sprintf("The pod requests %s of memory, but the largest node has only %s. It can never start on these nodes.", memText(req.mem), memText(largest.mem)), nil
	case known && req.cpu > largest.cpu:
		return fmt.Sprintf("The pod requests %s CPU, but the largest node has only %s. It can never start on these nodes.", cpuText(req.cpu), cpuText(largest.cpu)), nil
	case strings.Contains(msg, "Insufficient"):
		return "No node has enough free room for the requests of the pod.",
			[]string{fmt.Sprintf("The pod requests %s CPU and %s of memory", cpuText(req.cpu), memText(req.mem))}
	case strings.Contains(strings.ToLower(msg), "persistentvolumeclaim") || strings.Contains(msg, "storageclass") || strings.Contains(msg, "volume"):
		return "The pod waits for its volume. It starts when the volume claim is bound.", nil
	case strings.Contains(msg, "Too many pods"):
		return "The nodes already run their maximum number of pods.", nil
	case strings.Contains(msg, "taint"):
		return "The free nodes have a taint that the pod does not tolerate.", nil
	case strings.Contains(msg, "affinity") || strings.Contains(msg, "selector") || strings.Contains(msg, "topology"):
		return "No node agrees with the node selector, the affinity or the spread rules of the pod.", nil
	case msg == "":
		return "The scheduler did not look at the pod yet. Check that the scheduler runs.", nil
	}
	return "The scheduler finds no node for the pod.", nil
}

func (c *checker) podNotReady() []Finding {
	var out []Finding
	for _, g := range c.issues["pod-not-ready"] {
		n := len(g.issues)
		is := g.issues[0]
		for _, x := range g.issues {
			if x.since.Before(is.since) {
				is = x
			}
		}
		title := fmt.Sprintf("%s has %s not ready", g.w.title(), plural(n, "pod")+choose(n, " that is", " that are"))
		if g.w.ref.Kind == "Pod" {
			title = g.w.title() + " is not ready"
		}
		cause := "Kubernetes does not see the pod as ready"
		ct := findContainer(&is.pod.Spec, is.container)
		switch {
		case is.reason == "ReadinessGatesNotReady":
			cause = "a readiness gate of the pod is not open"
		case ct != nil && ct.ReadinessProbe != nil:
			cause = "the readiness probe of the container " + ct.Name + " fails"
		case ct != nil && ct.StartupProbe != nil:
			cause = "the startup probe of the container " + ct.Name + " fails"
		}
		detail := "The pod runs, but " + cause + ". Services send no traffic to a pod that is not ready."
		evidence := []string{fmt.Sprintf("Not ready for %s", ageText(c.since(is.since)))}
		evidence = append(evidence, issueMessages(g.issues[:1])...)
		fixes := []Fix{c.describeFix(podRef(is.pod))}
		if is.container != "" {
			fixes = append(fixes, readFix("Show the log", c.kubectl(is.pod.Namespace, "logs", is.pod.Name, "-c", is.container, "--tail=100")))
		}
		out = append(out, c.podFinding(g, "pod-not-ready", sevWarning, title, detail, evidence, nil, append(fixes, c.rollbackFix(g.w)...)))
	}
	return out
}

func (c *checker) podRestarts() []Finding {
	var out []Finding
	for _, g := range c.issues["pod-restarts"] {
		is := g.issues[0]
		for _, x := range g.issues {
			if x.restarts > is.restarts {
				is = x
			}
		}
		detail := fmt.Sprintf("The container %s runs now, but it stopped in the last 24 hours and it has %s.", is.container, plural(int(is.restarts), "restart"))
		if m := exitMeaning[is.stop.ExitCode]; m != "" {
			detail += fmt.Sprintf(" The last exit code was %d: %s.", is.stop.ExitCode, m)
		}
		fixes := []Fix{c.previousLogFix(is.pod.Namespace, is.pod.Name, is.container), c.describeFix(podRef(is.pod))}
		out = append(out, c.podFinding(g, "pod-restarts", sevWarning, g.w.title()+" restarts often", detail, c.stopLines(g.issues), []string{"BackOff"}, fixes))
	}
	return out
}

func (c *checker) workloadUnavailable() []Finding {
	var out []Finding
	for _, w := range c.workloads {
		if w.wanted <= 0 || w.ready >= w.wanted || c.broken[objKey(w.ref)] != "" || c.since(w.created) <= notReadyGrace {
			continue
		}
		// A StatefulSet and a DaemonSet have no time for this. A pod that is
		// younger than the limit means that the controller still works on it.
		settled := !w.unavailableSince.IsZero() && c.since(w.unavailableSince) > notReadyGrace
		if !settled {
			settled = w.unavailableSince.IsZero()
			for _, p := range w.pods {
				r := podCondition(p, corev1.PodReady)
				if c.since(p.CreationTimestamp.Time) <= notReadyGrace || (r != nil && c.since(r.LastTransitionTime.Time) <= notReadyGrace) {
					settled = false
				}
			}
		}
		if !settled {
			continue
		}
		sev, detail := sevWarning, "Some pods of the workload are missing or not ready."
		if w.ready == 0 {
			sev, detail = sevCritical, "No pod of the workload is ready, so it does not work now."
		}
		if len(w.notes) > 0 {
			detail += " Kubernetes cannot create the pods: the evidence has the reason."
		} else if len(w.pods) < int(w.wanted) {
			detail += fmt.Sprintf(" Only %d of %d pods exist.", len(w.pods), w.wanted)
		}
		f := Finding{
			ID: findingID("workload-unavailable", w.ref.Key, w.ref.Namespace, w.ref.Name), Severity: sev,
			Title:  fmt.Sprintf("%s has %d of %d pods ready", w.title(), w.ready, w.wanted),
			Detail: detail, Namespace: w.ref.Namespace, Objects: []ObjectRef{w.ref},
			Evidence: c.rootEvidence(w), Fixes: []Fix{c.describeFix(w.ref)},
		}
		down := map[string]bool{}
		for _, p := range w.pods {
			if c.badNodes[p.Spec.NodeName] {
				down[p.Spec.NodeName] = true
			}
		}
		if len(down) > 0 {
			f.Evidence = append(f.Evidence, "Some pods are on a node that is not ready: "+firstNames(slices.Sorted(maps.Keys(down)), 3))
		}
		if len(w.notes) > 0 && strings.Contains(strings.Join(w.notes, " "), "quota") {
			f.Fixes = append(f.Fixes, readFix("Show the quotas of the namespace", c.kubectl(w.ref.Namespace, "describe", "resourcequota")))
		}
		f.Fixes = append(f.Fixes, c.rollbackFix(w)...)
		out = append(out, f)
	}
	return out
}

// --- Nodes ---

// newNodeGrace: a new node needs some time before it is ready.
const newNodeGrace = 5 * time.Minute

func (c *checker) nodeNotReady() []Finding {
	var out []Finding
	for i := range c.s.nodes {
		n := &c.s.nodes[i]
		status := nodeReady(n)
		if status == corev1.ConditionTrue || c.since(n.CreationTimestamp.Time) < newNodeGrace {
			continue
		}
		ref := builtinRef("Node", "", n.Name)
		f := Finding{
			ID: findingID("node-not-ready", n.Name), Severity: sevCritical, Title: "Node " + n.Name + " is not ready",
			Detail:  "The node reports a problem and gets no new pods. The pods on it can stop.",
			Objects: []ObjectRef{ref}, Fixes: []Fix{c.describeFix(ref)},
		}
		if status == corev1.ConditionUnknown {
			f.Detail = "The node does not report any more: it is off, or it has no network. Its pods do not get traffic."
		}
		for _, cond := range n.Status.Conditions {
			if cond.Type == corev1.NodeReady {
				f.Evidence = append(f.Evidence, fmt.Sprintf("Not ready for %s: %s", ageText(c.since(cond.LastTransitionTime.Time)), oneLine(cond.Message)))
			}
		}
		pods, deleting := 0, 0
		for j := range c.s.pods {
			if p := &c.s.pods[j]; p.Spec.NodeName == n.Name && !podFinished(p) {
				pods++
				if p.DeletionTimestamp != nil {
					deleting++
				}
			}
		}
		if pods > 0 {
			f.Evidence = append(f.Evidence, plural(pods, "pod")+choose(pods, " is", " are")+" on this node")
		}
		if deleting > 0 {
			f.Evidence = append(f.Evidence, plural(deleting, "pod")+" cannot finish the deletion until the node is back")
		}
		f.Evidence = append(f.Evidence, c.eventLines([]ObjectRef{ref}, "NodeNotReady")...)
		out = append(out, f)
	}
	return out
}

var pressureText = map[corev1.NodeConditionType]string{
	corev1.NodeMemoryPressure: "has little free memory",
	corev1.NodeDiskPressure:   "has little free disk space",
	corev1.NodePIDPressure:    "has too many processes",
}

func (c *checker) nodePressure() []Finding {
	var out []Finding
	for i := range c.s.nodes {
		n := &c.s.nodes[i]
		var problems, evidence []string
		for _, cond := range n.Status.Conditions {
			if t := pressureText[cond.Type]; t != "" && cond.Status == corev1.ConditionTrue {
				problems = append(problems, t)
				evidence = append(evidence, fmt.Sprintf("%s for %s: %s", cond.Type, ageText(c.since(cond.LastTransitionTime.Time)), oneLine(cond.Message)))
			}
		}
		if len(problems) == 0 {
			continue
		}
		ref := builtinRef("Node", "", n.Name)
		out = append(out, Finding{
			ID: findingID("node-pressure", n.Name), Severity: sevWarning, Title: "Node " + n.Name + " " + strings.Join(problems, " and "),
			Detail:  "The node gets no new pods, and Kubernetes can stop the pods on it to make room.",
			Objects: []ObjectRef{ref}, Evidence: append(evidence, c.eventLines([]ObjectRef{ref})...),
			Fixes: []Fix{
				c.describeFix(ref),
				readFix("List the pods on the node", c.kubectl("", "get", "pods", "--all-namespaces", "-o", "wide", "--field-selector", "spec.nodeName="+n.Name)),
			},
		})
	}
	return out
}

// --- Volumes ---

// claimGroup has the pending claims of one workload, or one claim that no
// pod uses.
type claimGroup struct {
	root    ObjectRef
	claims  []*corev1.PersistentVolumeClaim
	used    bool
	class   string // the storage class of the first claim
	missing bool   // the class does not exist
}

// podClaims returns the names of the volume claims of a pod.
func podClaims(p *corev1.Pod) []string {
	var out []string
	for _, v := range p.Spec.Volumes {
		if v.PersistentVolumeClaim != nil {
			out = append(out, v.PersistentVolumeClaim.ClaimName)
		} else if v.Ephemeral != nil {
			out = append(out, p.Name+"-"+v.Name)
		}
	}
	return out
}

func (c *checker) findClaims() {
	if !c.s.ok(srcClaims) {
		return
	}
	users := map[string][]*corev1.Pod{}
	for i := range c.s.pods {
		if p := &c.s.pods[i]; !podFinished(p) {
			for _, name := range podClaims(p) {
				users[p.Namespace+"/"+name] = append(users[p.Namespace+"/"+name], p)
			}
		}
	}
	classes := map[string]*wantedClass{}
	defaultClass := ""
	for i := range c.s.storageClasses {
		sc := &c.s.storageClasses[i]
		classes[sc.Name] = &wantedClass{waits: sc.VolumeBindingMode != nil && *sc.VolumeBindingMode == "WaitForFirstConsumer"}
		if sc.Annotations["storageclass.kubernetes.io/is-default-class"] == "true" {
			defaultClass = sc.Name
		}
	}
	groups := map[string]*claimGroup{}
	for i := range c.s.claims {
		pvc := &c.s.claims[i]
		if pvc.Status.Phase != corev1.ClaimPending || pvc.DeletionTimestamp != nil || c.since(pvc.CreationTimestamp.Time) <= pendingGrace {
			continue
		}
		key := pvc.Namespace + "/" + pvc.Name
		ref := builtinRef("PersistentVolumeClaim", pvc.Namespace, pvc.Name)
		class := defaultClass
		if pvc.Spec.StorageClassName != nil {
			class = *pvc.Spec.StorageClassName
		}
		sc := classes[class]
		missing := c.s.ok(srcStorageClasses) && class != "" && sc == nil
		if !missing && (sc == nil && !c.s.ok(srcStorageClasses) || sc != nil && sc.waits) {
			// The volume of such a class is made when a pod uses the claim. The
			// claim is a problem only if the storage already had its turn.
			blamed := pvc.Annotations["volume.kubernetes.io/selected-node"] != "" || len(c.events[objKey(ref)]) > 0
			if len(users[key]) == 0 || !blamed {
				continue
			}
		}
		root := ref
		if u := users[key]; len(u) > 0 {
			root = c.podRoot[u[0].Namespace+"/"+u[0].Name].ref
		}
		g := groups[objKey(root)]
		if g == nil {
			g = &claimGroup{root: root, used: len(users[key]) > 0, class: class, missing: missing}
			groups[objKey(root)] = g
		}
		g.claims = append(g.claims, pvc)
		c.claims[key] = true
	}
	for _, g := range groups {
		slices.SortFunc(g.claims, func(a, b *corev1.PersistentVolumeClaim) int { return strings.Compare(a.Name, b.Name) })
		c.claimGroups = append(c.claimGroups, *g)
	}
	slices.SortFunc(c.claimGroups, func(a, b claimGroup) int { return compareRefs(a.root, b.root) })
}

type wantedClass struct{ waits bool }

func (c *checker) claimPending() []Finding {
	var out []Finding
	for _, g := range c.claimGroups {
		first := g.claims[0]
		var refs []ObjectRef
		for _, pvc := range g.claims {
			refs = append(refs, builtinRef("PersistentVolumeClaim", pvc.Namespace, pvc.Name))
		}
		title := fmt.Sprintf("Volume claim %s/%s is pending", first.Namespace, first.Name)
		if len(refs) > 1 {
			title = fmt.Sprintf("%d volume claims of %s are pending", len(refs), objTitle(g.root))
		}
		f := Finding{
			ID: findingID("pvc-pending", g.root.Key, g.root.Namespace, g.root.Name), Severity: sevWarning, Title: title,
			Detail: "The claim has no volume.", Namespace: first.Namespace,
			Fixes: []Fix{c.describeFix(refs[0]), readFix("List the storage classes", c.kubectl("", "get", "storageclasses"))},
		}
		if g.used {
			f.Severity = sevCritical
			f.Detail = "The claim has no volume, so the pods that use it cannot start."
		}
		switch {
		case g.missing:
			f.Detail += fmt.Sprintf(" Its storage class %q does not exist.", g.class)
			var names []string
			for i := range c.s.storageClasses {
				names = append(names, c.s.storageClasses[i].Name)
			}
			slices.Sort(names)
			if len(names) > 0 {
				f.Evidence = append(f.Evidence, "The cluster has these storage classes: "+firstNames(names, 5))
			} else {
				f.Evidence = append(f.Evidence, "The cluster has no storage class")
			}
			f.Fixes = append(f.Fixes, c.storageClassFix(g.class)...)
		case g.class == "" && c.s.ok(srcStorageClasses):
			f.Detail += " It has no storage class: a person must make a PersistentVolume that fits, or the claim must name a class."
		case g.class != "":
			f.Evidence = append(f.Evidence, "Storage class: "+g.class)
		}
		f.Evidence = append(f.Evidence, "Pending for "+ageText(c.since(first.CreationTimestamp.Time)))
		f.Evidence = append(f.Evidence, c.eventLines(refs)...)
		f.Objects = refs
		if g.used {
			f.Objects = append(f.Objects, g.root)
		}
		out = append(out, f)
	}
	return out
}

// storageClassFix makes the missing class from the default class. The class
// of a claim cannot change, so this is the only repair without a new claim.
func (c *checker) storageClassFix(name string) []Fix {
	for i := range c.s.storageClasses {
		sc := &c.s.storageClasses[i]
		if sc.Annotations["storageclass.kubernetes.io/is-default-class"] != "true" {
			continue
		}
		var b strings.Builder
		fmt.Fprintf(&b, "apiVersion: storage.k8s.io/v1\nkind: StorageClass\nmetadata:\n  name: %s\nprovisioner: %s\n", yamlText(name), yamlText(sc.Provisioner))
		if len(sc.Parameters) > 0 {
			b.WriteString("parameters:\n")
			for _, k := range slices.Sorted(maps.Keys(sc.Parameters)) {
				if looksLikeCredential(k) || strings.Contains(strings.ToLower(k), "secret") {
					return nil
				}
				fmt.Fprintf(&b, "  %s: %s\n", yamlText(k), yamlText(sc.Parameters[k]))
			}
		}
		if sc.ReclaimPolicy != nil {
			fmt.Fprintf(&b, "reclaimPolicy: %s\n", *sc.ReclaimPolicy)
		}
		if sc.VolumeBindingMode != nil {
			fmt.Fprintf(&b, "volumeBindingMode: %s\n", *sc.VolumeBindingMode)
		}
		return []Fix{yamlFix(fmt.Sprintf("Make the storage class %q", name), b.String(),
			fmt.Sprintf("This class works like the default class %s. Check first that this storage is good for the workload.", sc.Name))}
	}
	return nil
}

// --- Jobs ---

func (c *checker) jobFailed() []Finding {
	type run struct {
		name     string
		at       time.Time
		failed   bool
		message  string
		finished time.Time
	}
	runs := map[string][]run{}
	roots := map[string]ObjectRef{}
	for i := range c.s.jobs {
		j := &c.s.jobs[i]
		root := builtinRef("Job", j.Namespace, j.Name)
		if o := metav1.GetControllerOfNoCopy(j); o != nil {
			root = c.refFor(o.APIVersion, o.Kind, j.Namespace, o.Name)
		}
		r := run{name: j.Name, at: j.CreationTimestamp.Time}
		for _, cond := range j.Status.Conditions {
			if cond.Status != corev1.ConditionTrue {
				continue
			}
			switch cond.Type {
			case "Failed":
				r.failed, r.finished = true, cond.LastTransitionTime.Time
				r.message = strings.TrimSuffix(cond.Reason+": "+cond.Message, ": ")
			case "Complete":
				r.finished = cond.LastTransitionTime.Time
			}
		}
		if !r.finished.IsZero() {
			roots[objKey(root)] = root
			runs[objKey(root)] = append(runs[objKey(root)], r)
		}
	}
	list := slices.Collect(maps.Values(roots))
	slices.SortFunc(list, compareRefs)
	var out []Finding
	for _, root := range list {
		all := runs[objKey(root)]
		slices.SortFunc(all, func(a, b run) int { return cmp.Or(b.at.Compare(a.at), strings.Compare(a.name, b.name)) })
		var failed []run
		for _, r := range all {
			if r.failed && c.since(r.finished) <= recentStop {
				failed = append(failed, r)
			}
		}
		if len(failed) == 0 {
			continue
		}
		last := failed[0]
		f := Finding{
			ID: findingID("job-failed", root.Key, root.Namespace, root.Name), Severity: sevWarning,
			Title: objTitle(root) + " failed", Namespace: root.Namespace, Objects: []ObjectRef{root},
			Detail:   "The work of this job is not done, and Kubernetes does not try again.",
			Evidence: []string{fmt.Sprintf("Failed %s: %s", c.ago(last.finished), oneLine(last.message))},
		}
		if root.Kind != "Job" {
			f.Title = fmt.Sprintf("%s failed %s in 24 hours", objTitle(root), choose(len(failed), "once", plural(len(failed), "time")))
			f.Detail = "The last run failed. The next run starts at the planned time."
			if !all[0].failed {
				f.Severity = sevInfo
				f.Detail = "The last run was good, but an earlier run failed."
			}
			for _, r := range failed {
				f.Objects = append(f.Objects, builtinRef("Job", root.Namespace, r.name))
			}
		}
		if pods := c.failed[root.Namespace+"/"+last.name]; len(pods) > 0 {
			p := pods[len(pods)-1]
			for i := range p.Status.ContainerStatuses {
				st := &p.Status.ContainerStatuses[i]
				if t := lastStop(st); t != nil && t.ExitCode != 0 {
					text := fmt.Sprintf("Container %s: exit code %d", st.Name, t.ExitCode)
					if t.Reason != "" && t.Reason != "Error" {
						text += " (" + t.Reason + ")"
					}
					f.Evidence = append(f.Evidence, text)
				}
			}
		}
		job := builtinRef("Job", root.Namespace, last.name)
		f.Fixes = []Fix{
			readFix("Show the log of the job", c.kubectl(root.Namespace, "logs", target(job), "--all-containers", "--tail=100")),
			c.describeFix(job),
		}
		if root.Kind == "CronJob" && f.Severity == sevWarning {
			f.Fixes = append(f.Fixes, changeFix("Run the job again now",
				c.kubectl(root.Namespace, "create", "job", rerunName(root.Name), "--from="+target(root)), "Repair the cause first. This starts one more run."))
		}
		out = append(out, f)
	}
	return out
}

// rerunName makes the name of a manual run. The name of a Job can have 63
// characters.
func rerunName(cron string) string {
	return strings.TrimRight(cron[:min(len(cron), 56)], "-.") + "-manual"
}

// --- Services ---

// selects tells if a Service selects pods with these labels.
func selects(svc *corev1.Service, l map[string]string) bool {
	if len(svc.Spec.Selector) == 0 || svc.Spec.Type == corev1.ServiceTypeExternalName {
		return false
	}
	for k, v := range svc.Spec.Selector {
		if have, ok := l[k]; !ok || have != v {
			return false
		}
	}
	return true
}

// readyPods returns the pods of a Service, and how many of them are ready.
func (c *checker) readyPods(svc *corev1.Service) (pods []*corev1.Pod, ready int) {
	for _, p := range c.podsIn[svc.Namespace] {
		if selects(svc, p.Labels) {
			pods = append(pods, p)
			if podReady(p) && p.DeletionTimestamp == nil {
				ready++
			}
		}
	}
	return pods, ready
}

func (c *checker) serviceNoEndpoints() []Finding {
	var out []Finding
	for i := range c.s.services {
		svc := &c.s.services[i]
		if len(svc.Spec.Selector) == 0 || svc.Spec.Type == corev1.ServiceTypeExternalName || c.since(svc.CreationTimestamp.Time) <= pendingGrace {
			continue
		}
		pods, ready := c.readyPods(svc)
		if ready > 0 || (len(pods) > 0 && svc.Spec.PublishNotReadyAddresses) {
			continue
		}
		// Monitoring tools make headless Services for the control plane, and
		// in a managed cluster its pods are not visible. The operator of a
		// database makes a Service for replicas that do not exist.
		if len(pods) == 0 && (svc.Spec.ClusterIP == corev1.ClusterIPNone && c.ignored[svc.Namespace] || metav1.GetControllerOf(svc) != nil) {
			continue
		}
		ref := builtinRef("Service", svc.Namespace, svc.Name)
		selector := labels.SelectorFromSet(svc.Spec.Selector).String()
		var behind []*workload
		off, starting := 0, false
		for _, w := range c.workloads {
			if w.ref.Namespace == svc.Namespace && selects(svc, w.labels) {
				behind = append(behind, w)
				if w.wanted == 0 {
					off++
				}
				for _, p := range w.pods {
					if c.broken[objKey(w.ref)] == "" && c.since(p.CreationTimestamp.Time) <= pendingGrace {
						starting = true
					}
				}
			}
		}
		// Somebody turned the app off, or it starts at this moment.
		if (len(behind) > 0 && off == len(behind)) || starting {
			continue
		}
		f := Finding{
			ID: findingID("service-no-endpoints", svc.Namespace, svc.Name), Severity: sevWarning,
			Title: fmt.Sprintf("Service %s/%s has no ready pods", svc.Namespace, svc.Name), Namespace: svc.Namespace,
			Objects: []ObjectRef{ref},
			Fixes: []Fix{
				readFix("Show the labels of the pods in the namespace", c.kubectl(svc.Namespace, "get", "pods", "--show-labels")),
				c.describeFix(ref),
			},
		}
		if len(behind) == 0 {
			f.Detail = "All connections to this Service fail. Its selector matches no pod and no workload: the labels are wrong, or the app is gone."
			f.Evidence = []string{"Selector: " + selector}
		} else {
			f.Detail = "All connections to this Service fail, because no pod behind it is ready."
			for _, w := range behind {
				f.Objects = append(f.Objects, w.ref)
				if text := c.broken[objKey(w.ref)]; text != "" {
					f.Evidence = append(f.Evidence, fmt.Sprintf("%s %s: see the finding about it", w.title(), text))
				} else if w.wanted > 0 {
					f.Evidence = append(f.Evidence, fmt.Sprintf("%s has %d of %d pods ready", w.title(), w.ready, w.wanted))
				}
			}
			f.Fixes = f.Fixes[1:]
		}
		out = append(out, f)
	}
	return sortFindings(out)
}

// sortFindings orders the findings of one check by their first object.
func sortFindings(list []Finding) []Finding {
	slices.SortStableFunc(list, func(a, b Finding) int { return compareRefs(a.Objects[0], b.Objects[0]) })
	return list
}

// --- Deletion ---

const terminatingGrace = 15 * time.Minute

func (c *checker) stuckTerminating() []Finding {
	var out []Finding
	for _, w := range c.workloads {
		var stuck []*corev1.Pod
		for _, p := range w.pods {
			// On a node that is down, the node is the problem.
			if p.DeletionTimestamp != nil && c.since(p.DeletionTimestamp.Time) > terminatingGrace && !c.badNodes[p.Spec.NodeName] {
				stuck = append(stuck, p)
			}
		}
		if len(stuck) == 0 {
			continue
		}
		p := stuck[0]
		f := Finding{
			ID: findingID("stuck-terminating", w.ref.Key, w.ref.Namespace, w.ref.Name), Severity: sevWarning, Namespace: w.ref.Namespace,
			Title:    fmt.Sprintf("%s of %s cannot finish the deletion", plural(len(stuck), "pod"), w.title()),
			Detail:   "The pod should be gone, but the node or a finalizer still holds it.",
			Evidence: []string{"The deletion should have ended " + c.ago(p.DeletionTimestamp.Time)},
			Fixes: []Fix{
				c.describeFix(podRef(p)),
				changeFix("Remove the pod at once", c.kubectl(p.Namespace, "delete", "pod", p.Name, "--grace-period=0", "--force"),
					"The container can still run on the node after this. Do not use it for a database before you know that the process stopped."),
			},
		}
		if w.ref.Kind == "Pod" {
			f.Title = w.title() + " cannot finish the deletion"
		} else {
			f.Objects = append(f.Objects, w.ref)
		}
		if len(p.Finalizers) > 0 {
			f.Detail = "The pod should be gone, but a finalizer still holds it. The controller of the finalizer must do its work first."
			f.Evidence = append(f.Evidence, "Finalizers: "+firstNames(p.Finalizers, 5))
			f.Fixes = f.Fixes[:1]
		}
		for _, p := range stuck {
			f.Objects = append(f.Objects, podRef(p))
		}
		out = append(out, f)
	}
	for i := range c.s.namespaces {
		ns := &c.s.namespaces[i]
		if ns.DeletionTimestamp == nil || c.since(ns.DeletionTimestamp.Time) <= terminatingGrace {
			continue
		}
		ref := builtinRef("Namespace", "", ns.Name)
		f := Finding{
			ID: findingID("stuck-terminating", "namespaces", ns.Name), Severity: sevWarning, Namespace: ns.Name,
			Title:   "Namespace " + ns.Name + " cannot finish the deletion",
			Detail:  "Some objects in the namespace are still there. The evidence tells which ones. Do not remove the finalizer of the namespace: the objects would stay in the cluster without a namespace.",
			Objects: []ObjectRef{ref}, Evidence: []string{"The deletion started " + c.ago(ns.DeletionTimestamp.Time)},
			Fixes: []Fix{
				c.describeFix(ref),
				readFix("List what is still in the namespace", c.kubectl("", "api-resources", "--verbs=list", "--namespaced", "-o", "name")+
					" | xargs -n 1 "+c.kubectl(ns.Name, "get", "--show-kind", "--ignore-not-found")),
			},
		}
		for _, cond := range ns.Status.Conditions {
			if cond.Status == corev1.ConditionTrue && cond.Message != "" {
				f.Evidence = append(f.Evidence, oneLine(cond.Message))
			}
		}
		out = append(out, f)
	}
	return out
}

// --- Certificates, webhooks and extension APIs ---

// A certificate with a short life ends soon at all times. So the limits are
// also a part of its life.
const (
	certWarning  = 30 * 24 * time.Hour // or a third
	certCritical = 7 * 24 * time.Hour  // or a tenth
)

func (c *checker) certExpiry() []Finding {
	type key struct {
		names    string
		notAfter int64
	}
	groups := map[key][]tlsCert{}
	for _, crt := range c.s.certs {
		left, life := crt.notAfter.Sub(c.now), crt.notAfter.Sub(crt.notBefore)
		if left > min(certWarning, life/3) {
			continue
		}
		// Report only a certificate that cert-manager should have renewed
		// already. A renewal takes some time.
		if crt.certManager != "" && left > 0 {
			if crt.renewAt.IsZero() && left > life/10 || c.now.Before(crt.renewAt.Add(min(time.Hour, life/20))) {
				continue
			}
		}
		k := key{crt.subject + "\x00" + strings.Join(crt.names, "\x00"), crt.notAfter.Unix()}
		groups[k] = append(groups[k], crt)
	}
	var out []Finding
	for _, list := range groups {
		// Some tools copy one certificate to many namespaces.
		slices.SortFunc(list, func(a, b tlsCert) int {
			return cmp.Or(strings.Compare(a.namespace, b.namespace), strings.Compare(a.name, b.name))
		})
		crt := list[0]
		left := crt.notAfter.Sub(c.now)
		f := Finding{
			ID: findingID("cert-expiry", crt.namespace, crt.name), Severity: sevWarning, Namespace: crt.namespace,
			Title:  fmt.Sprintf("The TLS certificate %s/%s expires in %s", crt.namespace, crt.name, ageText(left)),
			Detail: fmt.Sprintf("Clients of %s get an error after this time. Renew the certificate before.", cmp.Or(crt.subject, "this certificate")),
			Fixes: []Fix{readFix("Show the end date of the certificate",
				c.kubectl(crt.namespace, "get", "secret", crt.name, "-o", `jsonpath={.data.tls\.crt}`)+" | base64 -d | openssl x509 -noout -subject -enddate")},
		}
		if left < min(certCritical, crt.notAfter.Sub(crt.notBefore)/10) {
			f.Severity = sevCritical
		}
		if left <= 0 {
			f.Title = fmt.Sprintf("The TLS certificate %s/%s expired %s", crt.namespace, crt.name, c.ago(crt.notAfter))
			f.Detail = fmt.Sprintf("Clients of %s get an error now. Renew the certificate.", cmp.Or(crt.subject, "this certificate"))
		}
		f.Evidence = append(f.Evidence, "End date: "+crt.notAfter.UTC().Format("2006-01-02 15:04 UTC"))
		if len(crt.names) > 0 {
			f.Evidence = append(f.Evidence, "Names: "+firstNames(crt.names, 5))
		}
		if crt.certManager != "" {
			f.Evidence = append(f.Evidence, fmt.Sprintf("cert-manager did not renew it in time (Certificate %s)", crt.certManager))
			f.Fixes = append(f.Fixes, readFix("Show why cert-manager did not renew it",
				c.kubectl(crt.namespace, "describe", "certificates.cert-manager.io/"+crt.certManager)))
		}
		for _, x := range list {
			f.Objects = append(f.Objects, builtinRef("Secret", x.namespace, x.name))
		}
		out = append(out, f)
	}
	return sortFindings(out)
}

func (c *checker) webhookDown() []Finding {
	services := map[string]*corev1.Service{}
	for i := range c.s.services {
		services[c.s.services[i].Namespace+"/"+c.s.services[i].Name] = &c.s.services[i]
	}
	var out []Finding
	for _, kind := range []struct {
		name  string
		hooks []webhook
	}{{"ValidatingWebhookConfiguration", c.s.validating}, {"MutatingWebhookConfiguration", c.s.mutating}} {
		for _, h := range kind.hooks {
			svcRef := builtinRef("Service", h.serviceNamespace, h.service)
			reason := "The Service " + h.serviceNamespace + "/" + h.service + " does not exist"
			if svc := services[h.serviceNamespace+"/"+h.service]; svc != nil {
				// Without a selector, something else writes the endpoints.
				if len(svc.Spec.Selector) == 0 || svc.Spec.Type == corev1.ServiceTypeExternalName {
					continue
				}
				if _, ready := c.readyPods(svc); ready > 0 {
					continue
				}
				reason = "The Service " + h.serviceNamespace + "/" + h.service + " has no ready pods"
			}
			ref := builtinRef(kind.name, "", h.config)
			f := Finding{
				ID: findingID("webhook-down", kind.name, h.config, h.serviceNamespace, h.service), Severity: sevCritical,
				Title:   "The admission webhook " + h.config + " does not answer",
				Detail:  "The API server asks this webhook before some changes. It does not answer, so the API server refuses these changes.",
				Objects: []ObjectRef{ref, svcRef}, Evidence: []string{reason},
				Fixes: []Fix{
					readFix("List the pods of the webhook", c.kubectl(h.serviceNamespace, "get", "pods", "-o", "wide")),
					c.describeFix(ref),
				},
			}
			if len(h.blocks) > 0 {
				f.Evidence = append(f.Evidence, "Refused changes: "+firstNames(h.blocks, 5))
			}
			f.Evidence = append(f.Evidence, "Webhooks: "+firstNames(h.names, 3))
			out = append(out, f)
		}
	}
	return sortFindings(out)
}

// apiServiceGrace: the pods of an extension API can restart.
const apiServiceGrace = 5 * time.Minute

func (c *checker) apiServiceDown() []Finding {
	groups := map[ObjectRef][]apiService{}
	for _, a := range c.s.apiServices {
		if !a.available && c.since(a.since) > apiServiceGrace {
			svc := builtinRef("Service", a.serviceNamespace, a.service)
			groups[svc] = append(groups[svc], a)
		}
	}
	var out []Finding
	for svc, list := range groups {
		slices.SortFunc(list, func(a, b apiService) int { return strings.Compare(a.name, b.name) })
		var names []string
		f := Finding{ID: findingID("apiservice-down", svc.Namespace, svc.Name), Severity: sevWarning}
		for _, a := range list {
			names = append(names, a.name)
			f.Objects = append(f.Objects, builtinRef("APIService", "", a.name))
		}
		f.Title = "The extension API " + firstNames(names, 1) + " does not answer"
		f.Detail = fmt.Sprintf("The Service %s/%s must serve this API, but it does not. Commands and controllers that use the API fail, and the deletion of namespaces can stop.", svc.Namespace, svc.Name)
		f.Evidence = []string{fmt.Sprintf("Down for %s: %s", ageText(c.since(list[0].since)), oneLine(list[0].message))}
		f.Objects = append(f.Objects, svc)
		f.Fixes = []Fix{
			c.describeFix(f.Objects[0]),
			readFix("List the pods in the namespace of the Service", c.kubectl(svc.Namespace, "get", "pods", "-o", "wide")),
		}
		out = append(out, f)
	}
	return sortFindings(out)
}

// --- Events ---

const repeatedCount = 10

func (c *checker) repeatedWarnings() []Finding {
	type group struct {
		ref    ObjectRef
		events []*warningEvent
	}
	groups := map[string]*group{}
	for i := range c.s.events {
		e := &c.s.events[i]
		if e.kind == "" || e.name == "" || e.count < repeatedCount || c.since(e.last) > eventAge {
			continue
		}
		obj := c.refFor(e.apiVersion, e.kind, e.namespace, e.name)
		root := obj
		if e.kind == "Pod" {
			w := c.podRoot[e.namespace+"/"+e.name]
			if w == nil {
				continue // the pod is gone
			}
			root = w.ref
		} else if c.gone(obj) {
			continue
		}
		if c.seen[objKey(obj)] || c.seen[objKey(root)] {
			continue
		}
		g := groups[objKey(root)]
		if g == nil {
			g = &group{ref: root}
			groups[objKey(root)] = g
		}
		g.events = append(g.events, e)
	}
	var out []Finding
	for _, g := range groups {
		slices.SortFunc(g.events, func(a, b *warningEvent) int {
			return cmp.Or(cmp.Compare(b.count, a.count), strings.Compare(a.reason, b.reason), strings.Compare(a.message, b.message))
		})
		f := Finding{
			ID: findingID("repeated-warnings", g.ref.Key, g.ref.Namespace, g.ref.Name), Severity: sevInfo,
			Title:     fmt.Sprintf("%s has repeated warnings (%s)", objTitle(g.ref), g.events[0].reason),
			Detail:    "Kubernetes reports the same warning many times. The object still works, or no other check knows this problem.",
			Namespace: g.ref.Namespace, Objects: []ObjectRef{g.ref},
			Fixes: []Fix{readFix("Show the warnings of the object", c.kubectl(cmp.Or(g.ref.Namespace, "default"), "events", "--for", target(g.ref), "--types=Warning"))},
		}
		for _, e := range g.events[:min(len(g.events), 3)] {
			f.Evidence = append(f.Evidence, c.eventText(e))
		}
		out = append(out, f)
	}
	return sortFindings(out)
}

// gone tells if an object was deleted. Its events stay for one hour.
func (c *checker) gone(r ObjectRef) bool {
	has := func(src string, n int, at func(int) metav1.Object) bool {
		if !c.s.ok(src) {
			return true
		}
		for i := range n {
			if o := at(i); o.GetName() == r.Name && o.GetNamespace() == r.Namespace {
				return true
			}
		}
		return false
	}
	s := c.s
	switch r.Key {
	case "deployments.apps":
		return !has(srcDeployments, len(s.deployments), func(i int) metav1.Object { return &s.deployments[i] })
	case "statefulsets.apps":
		return !has(srcStatefulSets, len(s.statefulSets), func(i int) metav1.Object { return &s.statefulSets[i] })
	case "daemonsets.apps":
		return !has(srcDaemonSets, len(s.daemonSets), func(i int) metav1.Object { return &s.daemonSets[i] })
	case "jobs.batch":
		return !has(srcJobs, len(s.jobs), func(i int) metav1.Object { return &s.jobs[i] })
	case "services":
		return !has(srcServices, len(s.services), func(i int) metav1.Object { return &s.services[i] })
	case "persistentvolumeclaims":
		return !has(srcClaims, len(s.claims), func(i int) metav1.Object { return &s.claims[i] })
	case "nodes":
		return !has(srcNodes, len(s.nodes), func(i int) metav1.Object { return &s.nodes[i] })
	case "replicasets.apps":
		return s.ok(srcReplicaSets) && !slices.ContainsFunc(s.replicaSets, func(x replicaSet) bool { return x.name == r.Name && x.namespace == r.Namespace })
	}
	return false
}

// --- Settings of the workloads ---

// configured returns the workloads that the checks of settings look at:
// without the ignored namespaces, and without the ones that are turned off.
func (c *checker) configured() []*workload {
	var out []*workload
	for _, w := range c.workloads {
		if !c.ignored[w.ref.Namespace] && w.wanted != 0 && !w.paused {
			out = append(out, w)
		}
	}
	return out
}

// flagged is a workload that a check of settings reports.
type flagged struct {
	w    *workload
	note string // what is wrong, for the list of objects
}

// perNamespace makes one finding for each namespace. Bad returns a note for
// a workload with the problem, or "".
func (c *checker) perNamespace(id, sev string, bad func(*workload) string, build func(ns string, list []flagged, f *Finding)) []Finding {
	byNS := map[string][]flagged{}
	for _, w := range c.configured() {
		if note := bad(w); note != "" {
			byNS[w.ref.Namespace] = append(byNS[w.ref.Namespace], flagged{w, note})
		}
	}
	var out []Finding
	for _, ns := range slices.Sorted(maps.Keys(byNS)) {
		f := Finding{ID: findingID(id, ns), Severity: sev, Namespace: ns}
		for _, x := range byNS[ns] {
			f.Objects = append(f.Objects, withNote(x.w.ref, x.note))
		}
		build(ns, byNS[ns], &f)
		out = append(out, f)
	}
	return out
}

// eachContainer returns the names of the containers for which bad is true,
// as a note.
func eachContainer(spec *corev1.PodSpec, init bool, bad func(*corev1.Container) bool) string {
	var names []string
	lists := [][]corev1.Container{spec.Containers}
	if init {
		lists = [][]corev1.Container{spec.InitContainers, spec.Containers}
	}
	for _, l := range lists {
		for i := range l {
			if bad(&l[i]) {
				names = append(names, l[i].Name)
			}
		}
	}
	if len(names) == 0 {
		return ""
	}
	return choose(len(names), "container ", "containers ") + firstNames(names, 4)
}

// inNamespace writes "1 workload in shop" or "3 workloads in shop".
func inNamespace(n int, ns string) string { return plural(n, "workload") + " in " + ns }

func (c *checker) privileged() []Finding {
	return c.perNamespace("privileged", sevWarning, func(w *workload) string {
		return eachContainer(w.spec, true, func(ct *corev1.Container) bool {
			return ct.SecurityContext != nil && ct.SecurityContext.Privileged != nil && *ct.SecurityContext.Privileged
		})
	}, func(ns string, list []flagged, f *Finding) {
		n := len(list)
		f.Title = fmt.Sprintf("%s %s privileged containers", inNamespace(n, ns), choose(n, "has", "have"))
		f.Detail = "A privileged container has the same rights as root on the node. A person who gets into the container controls the node."
		f.Fixes = []Fix{yamlFix("Give only the rights that the container needs",
			"securityContext:\n  privileged: false\n  allowPrivilegeEscalation: false\n  capabilities:\n    drop: [ALL]\n",
			list[0].w.note("Put this in the container. If the app then fails, add only the capability that it needs."))}
	})
}

func (c *checker) hostAccess() []Finding {
	return c.perNamespace("host-access", sevWarning, func(w *workload) string {
		var parts []string
		if w.spec.HostNetwork {
			parts = append(parts, "host network")
		}
		if w.spec.HostPID {
			parts = append(parts, "host processes")
		}
		if w.spec.HostIPC {
			parts = append(parts, "host IPC")
		}
		for _, v := range w.spec.Volumes {
			if v.HostPath != nil {
				parts = append(parts, "path "+v.HostPath.Path)
			}
		}
		return firstNames(parts, 5)
	}, func(ns string, list []flagged, f *Finding) {
		n := len(list)
		f.Title = fmt.Sprintf("%s %s access to the node", inNamespace(n, ns), choose(n, "has", "have"))
		f.Detail = "These pods use the network, the processes or the files of the node. This is normal for agents that watch the node, but not for apps."
		f.Fixes = []Fix{yamlFix("Turn the access off",
			"hostNetwork: false\nhostPID: false\nhostIPC: false\n",
			list[0].w.note("Put this in the pod spec, and replace the hostPath volumes with a volume claim or an emptyDir."))}
	})
}

var (
	camelLower = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	camelUpper = regexp.MustCompile(`([A-Z]+)([A-Z][a-z])`)
	nameSplit  = regexp.MustCompile(`[^A-Za-z0-9]+`)
	// The end of the name tells what the value is: DB_PASSWORD is a password,
	// and DB_PASSWORD_FILE is the path of a file.
	credentialName = regexp.MustCompile(`(PASSWORD|PASSWD|PASSPHRASE|SECRET|TOKEN|APIKEY|CREDENTIAL|` +
		`(^|_)(PASS|API_KEY|ACCESS_KEY|SECRET_KEY|PRIVATE_KEY|ENCRYPTION_KEY|SIGNING_KEY|MASTER_KEY|AUTH_KEY)|._PWD)S?(_BASE|_BASE64|_VALUE|_[0-9]+)?$`)
	// These have the name of a Secret as their value.
	secretObjectName = regexp.MustCompile(`(PULL|TLS)_SECRETS?$`)
)

// looksLikeCredential tells if a variable with this name has a password, a
// token or a key.
func looksLikeCredential(name string) bool {
	n := camelUpper.ReplaceAllString(camelLower.ReplaceAllString(name, "${1}_${2}"), "${1}_${2}")
	n = strings.ToUpper(nameSplit.ReplaceAllString(n, "_"))
	return credentialName.MatchString(n) && !secretObjectName.MatchString(n)
}

func (c *checker) envSecret() []Finding {
	return c.perNamespace("env-secret", sevWarning, func(w *workload) string {
		var parts []string
		for _, list := range [][]corev1.Container{w.spec.InitContainers, w.spec.Containers} {
			for _, ct := range list {
				var names []string
				for _, e := range ct.Env {
					// The snapshot has only a marker, never the value.
					if e.ValueFrom == nil && (e.Value == envURLPassword || (e.Value == envLiteral && looksLikeCredential(e.Name))) {
						names = append(names, e.Name)
					}
				}
				if len(names) > 0 {
					parts = append(parts, "container "+ct.Name+": "+firstNames(names, 4))
				}
			}
		}
		return strings.Join(parts, "; ")
	}, func(ns string, list []flagged, f *Finding) {
		n := len(list)
		f.Title = fmt.Sprintf("%s %s a password or a key in plain text", inNamespace(n, ns), choose(n, "has", "have"))
		f.Detail = "The value is in the workload itself, so each person who can read the workload can read it. Put it in a Secret, and change the password or the key, because it was visible."
		w := list[0].w
		for _, ct := range slices.Concat(w.spec.InitContainers, w.spec.Containers) {
			for _, e := range ct.Env {
				if e.ValueFrom == nil && (e.Value == envURLPassword || (e.Value == envLiteral && looksLikeCredential(e.Name))) {
					f.Fixes = []Fix{yamlFix("Read "+e.Name+" from a Secret", fmt.Sprintf(
						"env:\n  - name: %s\n    valueFrom:\n      secretKeyRef:\n        name: %s\n        key: %s\n", yamlText(e.Name), yamlText(w.ref.Name), yamlText(e.Name)),
						w.note(fmt.Sprintf("Put this in the container %s. First make a Secret with the name %s that has the key %s.", ct.Name, w.ref.Name, e.Name)))}
					return
				}
			}
		}
	})
}

func (c *checker) runAsRoot() []Finding {
	return c.perNamespace("run-as-root", sevInfo, func(w *workload) string {
		if w.spec.OS != nil && w.spec.OS.Name == corev1.Windows {
			return ""
		}
		var podNonRoot *bool
		var podUser *int64
		if sc := w.spec.SecurityContext; sc != nil {
			podNonRoot, podUser = sc.RunAsNonRoot, sc.RunAsUser
		}
		return eachContainer(w.spec, true, func(ct *corev1.Container) bool {
			nonRoot, user := podNonRoot, podUser
			if sc := ct.SecurityContext; sc != nil {
				if sc.RunAsNonRoot != nil {
					nonRoot = sc.RunAsNonRoot
				}
				if sc.RunAsUser != nil {
					user = sc.RunAsUser
				}
			}
			return !(nonRoot != nil && *nonRoot) && !(user != nil && *user > 0)
		})
	}, func(ns string, list []flagged, f *Finding) {
		n := len(list)
		f.Title = fmt.Sprintf("%s can run as root", inNamespace(n, ns))
		f.Detail = "The workload does not forbid root. If the image uses root, a person who gets into the container has more ways to attack the node."
		f.Fixes = []Fix{yamlFix("Forbid root", "securityContext:\n  runAsNonRoot: true\n  runAsUser: 1000\n",
			list[0].w.note("Put this in the pod spec. Check first that the image works with this user and can write its files."))}
	})
}

// unpinned tells if an image has no fixed version.
func unpinned(image string) bool {
	if image == "" || strings.Contains(image, "@") {
		return false
	}
	_, tag, ok := strings.Cut(image[strings.LastIndex(image, "/")+1:], ":")
	return !ok || tag == "latest"
}

func (c *checker) imageLatest() []Finding {
	return c.perNamespace("image-latest", sevInfo, func(w *workload) string {
		var images []string
		for _, ct := range slices.Concat(w.spec.InitContainers, w.spec.Containers) {
			if unpinned(ct.Image) && !slices.Contains(images, ct.Image) {
				images = append(images, ct.Image)
			}
		}
		if len(images) == 0 {
			return ""
		}
		return "image " + firstNames(images, 3)
	}, func(ns string, list []flagged, f *Finding) {
		n := len(list)
		f.Title = fmt.Sprintf("%s %s an image without a fixed version", inNamespace(n, ns), choose(n, "uses", "use"))
		f.Detail = "With the tag latest, a restart can start a different version. Then two pods can have different code, and a rollback does not help. Use a version tag or a digest."
	})
}

// --- Access ---

// installerSubject tells if Kubernetes or its installer made the user or the
// group. Each cluster has these.
func installerSubject(name string) bool {
	return strings.HasPrefix(name, "system:") || strings.HasPrefix(name, "kubeadm:") || strings.HasPrefix(name, "eks:")
}

func (c *checker) clusterAdmin() []Finding {
	used := map[string]bool{}
	for i := range c.s.pods {
		used[c.s.pods[i].Namespace+"/"+cmp.Or(c.s.pods[i].Spec.ServiceAccountName, "default")] = true
	}
	var out []Finding
	for i := range c.s.clusterBindings {
		b := &c.s.clusterBindings[i]
		if b.RoleRef.Kind != "ClusterRole" || b.RoleRef.Name != "cluster-admin" {
			continue
		}
		everyone, allPods := false, false
		// AKS makes these bindings for the admins of the cluster.
		byAzure := b.Name == "aks-cluster-admin-binding" || b.Name == "aks-cluster-admin-binding-aad"
		var evidence, who []string
		for _, sub := range b.Subjects {
			switch {
			case sub.Name == "system:anonymous" || sub.Name == "system:unauthenticated" || sub.Name == "system:authenticated":
				everyone = true
				who = append(who, sub.Kind+" "+sub.Name)
			case sub.Name == "system:serviceaccounts":
				allPods = true
				who = append(who, sub.Kind+" "+sub.Name)
			case strings.HasPrefix(sub.Name, "system:serviceaccounts:"):
				if ns := strings.TrimPrefix(sub.Name, "system:serviceaccounts:"); !c.ignored[ns] {
					who = append(who, "Each ServiceAccount in "+ns)
				}
			case strings.HasPrefix(sub.Name, "system:serviceaccount:"):
				if ns, name, _ := strings.Cut(strings.TrimPrefix(sub.Name, "system:serviceaccount:"), ":"); !c.ignored[ns] {
					who = append(who, "ServiceAccount "+ns+"/"+name)
				}
			case sub.Kind == "ServiceAccount":
				if c.ignored[sub.Namespace] {
					continue
				}
				who = append(who, sub.Kind+" "+sub.Namespace+"/"+sub.Name)
				if c.s.ok(srcPods) && !used[sub.Namespace+"/"+sub.Name] {
					evidence = append(evidence, fmt.Sprintf("No pod uses the ServiceAccount %s/%s now", sub.Namespace, sub.Name))
				}
			case !installerSubject(sub.Name) && !byAzure:
				who = append(who, sub.Kind+" "+sub.Name)
			}
		}
		if len(who) == 0 {
			continue
		}
		ref := builtinRef("ClusterRoleBinding", "", b.Name)
		f := Finding{
			ID: findingID("cluster-admin", b.Name), Severity: sevWarning, Objects: []ObjectRef{ref},
			Title:    firstNames(who, 1) + choose(len(who), " has", " have") + " full access to the cluster",
			Detail:   fmt.Sprintf("The binding %s gives the role cluster-admin: it can read all Secrets and delete everything. Give a smaller role, if this is possible.", b.Name),
			Evidence: append([]string{"Subjects: " + firstNames(who, 10)}, evidence...),
			Fixes:    []Fix{readFix("Show the binding", c.kubectl("", "get", "clusterrolebinding/"+b.Name, "-o", "yaml"))},
		}
		for _, sub := range b.Subjects {
			if sub.Kind == "ServiceAccount" && !c.ignored[sub.Namespace] {
				f.Objects = append(f.Objects, builtinRef("ServiceAccount", sub.Namespace, sub.Name))
			}
		}
		note := "First give the subjects a smaller role that has what they need. Without a role their requests fail."
		if allPods {
			f.Severity = sevCritical
			f.Title = "Each pod has full access to the cluster"
			f.Detail = fmt.Sprintf("The binding %s gives the role cluster-admin to a group with all ServiceAccounts. A person who gets into one container controls the cluster.", b.Name)
		}
		if everyone {
			f.Severity = sevCritical
			f.Title = "Everyone has full access to the cluster"
			f.Detail = fmt.Sprintf("The binding %s gives the role cluster-admin to a group that has every user, or also users without a login. Each person who can connect to the API server controls the cluster.", b.Name)
			note = "Check first that your own access does not come from this binding."
		}
		f.Fixes = append(f.Fixes, changeFix("Remove the binding", c.kubectl("", "delete", "clusterrolebinding/"+b.Name), note))
		out = append(out, f)
	}
	return sortFindings(out)
}

// allowsAll tells if a rule has all verbs on all resources.
func allowsAll(r rbacv1.PolicyRule) bool {
	return slices.Contains(r.Verbs, "*") && slices.Contains(r.Resources, "*")
}

// subjectNames writes the subjects of a binding: "ServiceAccount ns/name".
func subjectNames(subjects []rbacv1.Subject) []string {
	var out []string
	for _, s := range subjects {
		name := s.Name
		if s.Namespace != "" {
			name = s.Namespace + "/" + name
		}
		out = append(out, s.Kind+" "+name)
	}
	return out
}

func (c *checker) wildcardRole() []Finding {
	// The subjects of the bound roles, by the key of the role.
	bound := map[string][]string{}
	bind := func(ns string, ref string, kind string, subjects []string) {
		if kind == "ClusterRole" {
			ns = ""
		}
		k := objKey(builtinRef(kind, ns, ref))
		bound[k] = append(bound[k], subjects...)
	}
	for i := range c.s.clusterBindings {
		b := &c.s.clusterBindings[i]
		bind("", b.RoleRef.Name, b.RoleRef.Kind, subjectNames(b.Subjects))
	}
	for i := range c.s.bindings {
		b := &c.s.bindings[i]
		bind(b.Namespace, b.RoleRef.Name, b.RoleRef.Kind, subjectNames(b.Subjects))
	}
	groups := map[string]*Finding{}
	add := func(ref ObjectRef, evidence string) {
		f := groups[ref.Namespace]
		if f == nil {
			f = &Finding{ID: findingID("wildcard-role", ref.Namespace), Severity: sevInfo, Namespace: ref.Namespace}
			groups[ref.Namespace] = f
		}
		f.Objects = append(f.Objects, ref)
		if len(f.Evidence) < 10 {
			f.Evidence = append(f.Evidence, evidence)
		}
	}
	look := func(ref ObjectRef, l map[string]string, wildcard bool) {
		subjects := bound[objKey(ref)]
		if !wildcard || l["kubernetes.io/bootstrapping"] != "" || strings.HasPrefix(ref.Name, "system:") || c.ignored[ref.Namespace] || len(subjects) == 0 {
			return
		}
		slices.Sort(subjects)
		add(ref, ref.Name+" is given to "+firstNames(slices.Compact(subjects), 3))
	}
	for i := range c.s.clusterRoles {
		r := &c.s.clusterRoles[i]
		look(builtinRef("ClusterRole", "", r.Name), r.Labels, slices.ContainsFunc(r.Rules, allowsAll))
	}
	for i := range c.s.roles {
		r := &c.s.roles[i]
		look(builtinRef("Role", r.Namespace, r.Name), r.Labels, slices.ContainsFunc(r.Rules, allowsAll))
	}
	var out []Finding
	for _, ns := range slices.Sorted(maps.Keys(groups)) {
		f := groups[ns]
		slices.SortFunc(f.Objects, compareRefs)
		slices.Sort(f.Evidence)
		n := len(f.Objects)
		if ns == "" {
			f.Title = plural(n, "ClusterRole") + choose(n, " allows", " allow") + " everything"
		} else {
			f.Title = plural(n, "Role") + " in " + ns + choose(n, " allows", " allow") + " everything"
		}
		f.Detail = "The role has all verbs on all resources. This is almost the same as cluster-admin. List only the resources and the verbs that are necessary."
		f.Fixes = []Fix{readFix("Show the role", c.kubectl(ns, "get", target(f.Objects[0]), "-o", "yaml"))}
		out = append(out, *f)
	}
	return out
}

// --- Network ---

func (c *checker) noNetworkPolicy() []Finding {
	if c.s.otherPolicies[""] {
		return nil // a policy for the whole cluster
	}
	has := maps.Clone(c.s.otherPolicies)
	if has == nil {
		has = map[string]bool{}
	}
	for i := range c.s.networkPolicies {
		has[c.s.networkPolicies[i].Namespace] = true
	}
	f := Finding{ID: findingID("no-network-policy"), Severity: sevInfo}
	for _, ns := range slices.Sorted(maps.Keys(c.podsIn)) {
		if !has[ns] && !c.ignored[ns] {
			f.Objects = append(f.Objects, withNote(builtinRef("Namespace", "", ns), plural(len(c.podsIn[ns]), "pod")))
		}
	}
	n := len(f.Objects)
	if n == 0 {
		return nil
	}
	first := f.Objects[0].Name
	f.Title = plural(n, "namespace") + choose(n, " has", " have") + " no network policy"
	f.Detail = "Each pod in the cluster can connect to each pod in these namespaces. A network policy limits this."
	f.Fixes = []Fix{yamlFix("Allow only traffic from the same namespace, for "+first,
		"apiVersion: networking.k8s.io/v1\nkind: NetworkPolicy\nmetadata:\n  name: allow-same-namespace\n  namespace: "+yamlText(first)+
			"\nspec:\n  podSelector: {}\n  policyTypes: [Ingress]\n  ingress:\n    - from:\n        - podSelector: {}\n",
		"This stops the traffic from other namespaces, for example from an ingress controller or from monitoring. Add rules for them first.")}
	return []Finding{f}
}

// internalLoadBalancer tells if the load balancer has only a private address.
func internalLoadBalancer(a map[string]string) bool {
	v := a["service.beta.kubernetes.io/aws-load-balancer-internal"]
	return (v != "" && v != "false") ||
		a["service.beta.kubernetes.io/aws-load-balancer-scheme"] == "internal" ||
		a["service.beta.kubernetes.io/azure-load-balancer-internal"] == "true" ||
		strings.EqualFold(a["networking.gke.io/load-balancer-type"], "internal") ||
		strings.EqualFold(a["cloud.google.com/load-balancer-type"], "internal")
}

func (c *checker) exposedService() []Finding {
	f := Finding{ID: findingID("exposed-service"), Severity: sevInfo}
	for i := range c.s.services {
		svc := &c.s.services[i]
		if c.ignored[svc.Namespace] {
			continue
		}
		var ports []string
		note := ""
		switch svc.Spec.Type {
		case corev1.ServiceTypeLoadBalancer:
			if len(svc.Spec.LoadBalancerSourceRanges) > 0 || internalLoadBalancer(svc.Annotations) {
				continue
			}
			for _, p := range svc.Spec.Ports {
				ports = append(ports, strconv.Itoa(int(p.Port)))
			}
			note = "load balancer, port "
		case corev1.ServiceTypeNodePort:
			for _, p := range svc.Spec.Ports {
				ports = append(ports, strconv.Itoa(int(p.NodePort)))
			}
			note = "node port "
		default:
			continue
		}
		f.Objects = append(f.Objects, withNote(builtinRef("Service", svc.Namespace, svc.Name), note+firstNames(ports, 4)))
	}
	n := len(f.Objects)
	if n == 0 {
		return nil
	}
	slices.SortFunc(f.Objects, compareRefs)
	f.Title = plural(n, "Service") + choose(n, " is", " are") + " open to the outside of the cluster"
	f.Detail = "These Services accept connections from outside, and Kubernetes does not limit the addresses. Check that each one must be public. A firewall in front of the cluster can still limit the access."
	f.Fixes = []Fix{readFix("List the Services with their addresses", c.kubectl("", "get", "services", "--all-namespaces", "-o", "wide"))}
	return []Finding{f}
}

// --- Capacity ---

func percent(part, all float64) int {
	if all <= 0 {
		return 0
	}
	return int(part / all * 100)
}

// nodeLoad is what the pods of a node reserve.
type nodeLoad struct {
	node      *corev1.Node
	alloc     usage
	requests  usage
	movable   usage // without the pods that belong to this node only
	pods      float64
	podsAlloc float64
}

func (c *checker) nodeLoads() []*nodeLoad {
	byName := map[string]*nodeLoad{}
	var out []*nodeLoad
	for i := range c.s.nodes {
		n := &c.s.nodes[i]
		l := &nodeLoad{
			node:      n,
			alloc:     usage{rl(n.Status.Allocatable, corev1.ResourceCPU, true), rl(n.Status.Allocatable, corev1.ResourceMemory, false)},
			podsAlloc: rl(n.Status.Allocatable, corev1.ResourcePods, false),
		}
		byName[n.Name] = l
		out = append(out, l)
	}
	for i := range c.s.pods {
		p := &c.s.pods[i]
		l := byName[p.Spec.NodeName]
		if l == nil || podFinished(p) {
			continue
		}
		r := podRequests(&p.Spec)
		l.requests.cpu += r.cpu
		l.requests.mem += r.mem
		l.pods++
		if o := metav1.GetControllerOfNoCopy(p); o == nil || (o.Kind != "DaemonSet" && o.Kind != "Node") {
			l.movable.cpu += r.cpu
			l.movable.mem += r.mem
		}
	}
	slices.SortFunc(out, func(a, b *nodeLoad) int { return strings.Compare(a.node.Name, b.node.Name) })
	return out
}

// takesPods tells if a normal pod can go to the node.
func takesPods(n *corev1.Node) bool {
	if n.Spec.Unschedulable || nodeReady(n) != corev1.ConditionTrue || virtualNode(n) {
		return false
	}
	return !slices.ContainsFunc(n.Spec.Taints, func(t corev1.Taint) bool {
		return t.Effect == corev1.TaintEffectNoSchedule || t.Effect == corev1.TaintEffectNoExecute
	})
}

// virtualNode is a node that the cloud makes for one pod (Fargate), or that
// has no real limit (virtual kubelet).
func virtualNode(n *corev1.Node) bool {
	return n.Labels["eks.amazonaws.com/compute-type"] == "fargate" || n.Labels["type"] == "virtual-kubelet"
}

const fullPercent = 90

func (c *checker) nodeFull() []Finding {
	f := Finding{ID: findingID("node-full"), Severity: sevWarning}
	total := 0
	for _, l := range c.nodeLoads() {
		if l.node.Spec.Unschedulable || virtualNode(l.node) {
			continue
		}
		total++
		var parts []string
		for _, x := range []struct {
			name      string
			part, all float64
		}{{"CPU", l.requests.cpu, l.alloc.cpu}, {"memory", l.requests.mem, l.alloc.mem}, {"pods", l.pods, l.podsAlloc}} {
			if p := percent(x.part, x.all); p >= fullPercent {
				parts = append(parts, fmt.Sprintf("%s %d %%", x.name, p))
			}
		}
		if len(parts) > 0 {
			f.Objects = append(f.Objects, withNote(builtinRef("Node", "", l.node.Name), strings.Join(parts, ", ")))
		}
	}
	n := len(f.Objects)
	if n == 0 {
		return nil
	}
	f.Title = fmt.Sprintf("%d of %s %s almost full", n, plural(total, "node"), choose(n, "is", "are"))
	if total == 1 {
		f.Title = "Node " + f.Objects[0].Name + " is almost full"
	}
	f.Detail = "The pods reserve 90 % or more of the node, so new pods can stay pending. This is normal when a cluster autoscaler adds nodes for you."
	f.Fixes = []Fix{c.describeFix(f.Objects[0])}
	return []Finding{f}
}

func (c *checker) noSpareNode() []Finding {
	var workers []*nodeLoad
	for _, l := range c.nodeLoads() {
		if takesPods(l.node) {
			workers = append(workers, l)
		}
	}
	if len(workers) < 2 {
		return nil
	}
	largest := workers[0]
	size := func(l *nodeLoad) float64 { return l.alloc.mem + l.alloc.cpu*4*gib }
	for _, l := range workers {
		if size(l) > size(largest) {
			largest = l
		}
	}
	var free usage
	for _, l := range workers {
		if l != largest {
			free.cpu += max(l.alloc.cpu-l.requests.cpu, 0)
			free.mem += max(l.alloc.mem-l.requests.mem, 0)
		}
	}
	var evidence []string
	if largest.movable.cpu > free.cpu {
		evidence = append(evidence, fmt.Sprintf("Its pods request %s CPU, and the other nodes have %s free", cpuText(largest.movable.cpu), cpuText(free.cpu)))
	}
	if largest.movable.mem > free.mem {
		evidence = append(evidence, fmt.Sprintf("Its pods request %s of memory, and the other nodes have %s free", memText(largest.movable.mem), memText(free.mem)))
	}
	if len(evidence) == 0 {
		return nil
	}
	name := largest.node.Name
	return []Finding{{
		ID: findingID("no-spare-node"), Severity: sevWarning,
		Title:    "The cluster has no room for the pods of node " + name,
		Detail:   "If this node stops, or if you drain it for an upgrade, some of its pods stay pending. Add a node, or lower the requests.",
		Objects:  []ObjectRef{builtinRef("Node", "", name)},
		Evidence: append(evidence, "Pods with rules for special nodes can need even more room"),
		Fixes:    []Fix{readFix("Show how much of each node is reserved", c.kubectl("", "describe", "nodes")+" | grep -A 10 'Allocated resources'")},
	}}
}

// liveUse returns the highest use of a container in the pods of a workload.
func (c *checker) liveUse(w *workload, container string) (u usage, ok bool) {
	for _, p := range w.pods {
		if x, found := c.s.podUsage[p.Namespace+"/"+p.Name][container]; found {
			u.cpu, u.mem, ok = max(u.cpu, x.cpu), max(u.mem, x.mem), true
		}
	}
	return u, ok
}

// nearLimit finds the containers that use a large part of a limit now.
func (c *checker) nearLimit(id, sev string, cpu bool, from int, build func(w *workload, container string, used, limit float64, f *Finding)) []Finding {
	var out []Finding
	for _, w := range c.workloads {
		f := Finding{ID: findingID(id, w.ref.Key, w.ref.Namespace, w.ref.Name), Severity: sev, Namespace: w.ref.Namespace}
		if w.ref.Kind != "Pod" {
			f.Objects = append(f.Objects, w.ref)
		}
		worst, worstUsed, worstLimit, name := 0, 0.0, 0.0, ""
		for _, p := range w.pods {
			live := c.s.podUsage[p.Namespace+"/"+p.Name]
			for i := range p.Spec.Containers {
				ct := &p.Spec.Containers[i]
				used, limit := live[ct.Name].mem, rl(ct.Resources.Limits, corev1.ResourceMemory, false)
				if cpu {
					used, limit = live[ct.Name].cpu, rl(ct.Resources.Limits, corev1.ResourceCPU, true)
				}
				pc := percent(used, limit)
				if pc < from {
					continue
				}
				f.Objects = append(f.Objects, withNote(podRef(p), fmt.Sprintf("container %s: %d %%", ct.Name, pc)))
				if pc > worst {
					worst, worstUsed, worstLimit, name = pc, used, limit, ct.Name
				}
			}
		}
		if worst > 0 {
			build(w, name, worstUsed, worstLimit, &f)
			out = append(out, f)
		}
	}
	return out
}

func (c *checker) nearMemoryLimit() []Finding {
	return c.nearLimit("near-memory-limit", sevWarning, false, fullPercent, func(w *workload, container string, used, limit float64, f *Finding) {
		f.Title = w.title() + " is near its memory limit"
		f.Detail = fmt.Sprintf("The container %s uses %s of %s. When it needs more than the limit, Kubernetes stops it.", container, memText(used), memText(limit))
		if canSetResources(w.ref.Kind) {
			next := memQuantity(2 * limit)
			f.Fixes = []Fix{c.setResourcesFix("Double the memory limit to "+next, w, container, "", "memory="+next, "This starts new pods.")}
		}
		f.Fixes = append([]Fix{readFix("Show the use of each container", c.kubectl(w.ref.Namespace, "top", "pods", "--containers"))}, f.Fixes...)
	})
}

func (c *checker) cpuAtLimit() []Finding {
	return c.nearLimit("cpu-at-limit", sevInfo, true, 95, func(w *workload, container string, used, limit float64, f *Finding) {
		f.Title = w.title() + " uses all of its CPU limit"
		f.Detail = fmt.Sprintf("The container %s uses %s of %s CPU, so the node slows it down. Requests can take longer. This is one moment: check if it is often.", container, cpuText(used), cpuText(limit))
		f.Fixes = []Fix{readFix("Show the use of each container", c.kubectl(w.ref.Namespace, "top", "pods", "--containers"))}
		if canSetResources(w.ref.Kind) {
			next := cpuQuantity(2 * limit)
			f.Fixes = append(f.Fixes, c.setResourcesFix("Double the CPU limit to "+next, w, container, "", "cpu="+next, "This starts new pods."))
		}
	})
}

const (
	lowUse   = 0.2
	wasteCPU = 1.0
	wasteMem = 2 * gib
)

func (c *checker) overRequested() []Finding {
	type waste struct {
		w           *workload
		req, used   usage
		cpu, mem    bool // which one is too high
		score       float64
		noteOfWaste string
	}
	var list []waste
	for _, w := range c.configured() {
		x := waste{w: w}
		for _, p := range w.pods {
			live, ok := c.s.podUsage[p.Namespace+"/"+p.Name]
			// A new pod did not do its work yet.
			if !ok || p.Status.Phase != corev1.PodRunning || c.since(p.CreationTimestamp.Time) < recentCrash {
				continue
			}
			r := podRequests(&p.Spec)
			x.req.cpu += r.cpu
			x.req.mem += r.mem
			for _, u := range live {
				x.used.cpu += u.cpu
				x.used.mem += u.mem
			}
		}
		x.cpu = x.used.cpu < lowUse*x.req.cpu && x.req.cpu-x.used.cpu >= wasteCPU
		x.mem = x.used.mem < lowUse*x.req.mem && x.req.mem-x.used.mem >= wasteMem
		var parts []string
		if x.cpu {
			x.score += x.req.cpu - x.used.cpu
			parts = append(parts, fmt.Sprintf("uses %s of %s CPU", cpuText(x.used.cpu), cpuText(x.req.cpu)))
		}
		if x.mem {
			x.score += (x.req.mem - x.used.mem) / (4 * gib) // nodes often have 4Gi for each core
			parts = append(parts, fmt.Sprintf("uses %s of %s memory", memText(x.used.mem), memText(x.req.mem)))
		}
		if len(parts) > 0 {
			x.noteOfWaste = strings.Join(parts, ", ")
			list = append(list, x)
		}
	}
	if len(list) == 0 {
		return nil
	}
	// The use changes all the time. Workloads with a similar score keep their
	// order, so that the list does not change at each run.
	step := func(x waste) float64 { return math.Round(math.Log2(x.score)) }
	slices.SortStableFunc(list, func(a, b waste) int {
		return cmp.Or(cmp.Compare(step(b), step(a)), strings.Compare(objKey(a.w.ref), objKey(b.w.ref)))
	})
	list = list[:min(len(list), 10)]
	f := Finding{
		ID: findingID("over-requested"), Severity: sevInfo,
		Title:  fmt.Sprintf("%s %s much more than %s", plural(len(list), "workload"), choose(len(list), "requests", "request"), choose(len(list), "it uses", "they use")),
		Detail: "These workloads use less than 20 % of what they reserve, and other pods cannot use the rest. This is one moment, not a history: look at your monitoring before you lower a request.",
	}
	var sum usage
	for _, x := range list {
		f.Objects = append(f.Objects, withNote(x.w.ref, x.noteOfWaste))
		if x.cpu {
			sum.cpu += x.req.cpu - x.used.cpu
		}
		if x.mem {
			sum.mem += x.req.mem - x.used.mem
		}
		if len(f.Fixes) >= 3 || !canSetResources(x.w.ref.Kind) {
			continue
		}
		// Change the container that reserves the most.
		var big *corev1.Container
		weight := func(ct *corev1.Container) float64 {
			return rl(ct.Resources.Requests, corev1.ResourceCPU, true) + rl(ct.Resources.Requests, corev1.ResourceMemory, false)/(4*gib)
		}
		for i := range x.w.spec.Containers {
			if ct := &x.w.spec.Containers[i]; big == nil || weight(ct) > weight(big) {
				big = ct
			}
		}
		if u, ok := c.liveUse(x.w, big.Name); ok {
			var req []string
			if x.cpu {
				req = append(req, "cpu="+cpuQuantity(roundUp(max(2*u.cpu, 0.01), 0.01)))
			}
			if x.mem {
				req = append(req, "memory="+memQuantity(roundUp(max(2*u.mem, 32*mib), 16*mib)))
			}
			f.Fixes = append(f.Fixes, c.setResourcesFix("Lower the requests of "+x.w.title(), x.w, big.Name, strings.Join(req, ","), "",
				"The new value is two times the use of now. It starts new pods."))
		}
	}
	if sum.cpu > 0 {
		f.Evidence = append(f.Evidence, "CPU that is reserved but not used: "+cpuText(sum.cpu))
	}
	if sum.mem > 0 {
		f.Evidence = append(f.Evidence, "Memory that is reserved but not used: "+memText(sum.mem))
	}
	return []Finding{f}
}

func (c *checker) autoscalerAtMax() []Finding {
	var out []Finding
	for i := range c.s.autoscalers {
		h := &c.s.autoscalers[i]
		lowest := replicas(h.Spec.MinReplicas)
		if h.Status.CurrentReplicas < h.Spec.MaxReplicas || lowest >= h.Spec.MaxReplicas {
			continue
		}
		// At the maximum is fine as long as it does not want more pods.
		wantsMore := true
		for _, cond := range h.Status.Conditions {
			if cond.Type == "ScalingLimited" {
				wantsMore = cond.Status == corev1.ConditionTrue && cond.Reason == "TooManyReplicas"
			}
		}
		if !wantsMore {
			continue
		}
		ref := builtinRef("HorizontalPodAutoscaler", h.Namespace, h.Name)
		t := h.Spec.ScaleTargetRef
		next := h.Spec.MaxReplicas + max(1, h.Spec.MaxReplicas/2)
		f := Finding{
			ID: findingID("hpa-at-max", h.Namespace, h.Name), Severity: sevWarning, Namespace: h.Namespace,
			Title:   fmt.Sprintf("The autoscaler %s/%s is at its maximum of %s", h.Namespace, h.Name, plural(int(h.Spec.MaxReplicas), "pod")),
			Detail:  fmt.Sprintf("It wants more pods for the load of %s %s, but the maximum does not allow it. The app can become slow.", t.Kind, t.Name),
			Objects: []ObjectRef{ref, c.refFor(t.APIVersion, t.Kind, h.Namespace, t.Name)},
			Fixes: []Fix{
				c.describeFix(ref),
				changeFix(fmt.Sprintf("Raise the maximum to %d", next), c.kubectl(h.Namespace, "patch", "hpa", h.Name, "--type=merge", "-p", fmt.Sprintf(`{"spec":{"maxReplicas":%d}}`, next)),
					"Check first that the nodes and the database have room for more pods."),
			},
		}
		for _, m := range h.Spec.Metrics {
			if m.Resource == nil || m.Resource.Target.AverageUtilization == nil {
				continue
			}
			for _, cur := range h.Status.CurrentMetrics {
				if cur.Resource != nil && cur.Resource.Name == m.Resource.Name && cur.Resource.Current.AverageUtilization != nil {
					f.Evidence = append(f.Evidence, fmt.Sprintf("The use of %s is %d %% of the requests, and the target is %d %%",
						m.Resource.Name, *cur.Resource.Current.AverageUtilization, *m.Resource.Target.AverageUtilization))
				}
			}
		}
		out = append(out, f)
	}
	return sortFindings(out)
}

func (c *checker) quotaNearLimit() []Finding {
	var out []Finding
	for i := range c.s.quotas {
		q := &c.s.quotas[i]
		var lines []string
		full := false
		for name, hard := range q.Status.Hard {
			used, ok := q.Status.Used[name]
			// A quota of 0 forbids something. It is not full.
			if !ok || hard.IsZero() {
				continue
			}
			if p := percent(used.AsApproximateFloat64(), hard.AsApproximateFloat64()); p >= fullPercent {
				lines = append(lines, fmt.Sprintf("%s: %s of %s (%d %%)", name, used.String(), hard.String(), p))
				full = full || used.Cmp(hard) >= 0
			}
		}
		if len(lines) == 0 {
			continue
		}
		slices.Sort(lines)
		ref := builtinRef("ResourceQuota", q.Namespace, q.Name)
		f := Finding{
			ID: findingID("quota-near-limit", q.Namespace, q.Name), Severity: sevWarning, Namespace: q.Namespace,
			Title:   fmt.Sprintf("The quota %s/%s is almost full", q.Namespace, q.Name),
			Detail:  "When the quota is full, Kubernetes refuses new objects in this namespace. A rollout can then stop, because it needs more pods for a short time.",
			Objects: []ObjectRef{ref}, Evidence: lines, Fixes: []Fix{c.describeFix(ref)},
		}
		if full {
			f.Title = fmt.Sprintf("The quota %s/%s is full", q.Namespace, q.Name)
		}
		out = append(out, f)
	}
	return sortFindings(out)
}

// liveContainer returns the settings of a container as they are in the newest
// pod. A LimitRange can add limits that the workload does not have.
func (w *workload) liveContainer(ct *corev1.Container) *corev1.Container {
	var newest *corev1.Pod
	for _, p := range w.pods {
		if newest == nil || p.CreationTimestamp.After(newest.CreationTimestamp.Time) {
			newest = p
		}
	}
	if newest != nil {
		if x := findContainer(&newest.Spec, ct.Name); x != nil {
			return x
		}
	}
	return ct
}

// podHas tells if the resources of the whole pod have a value.
func podHas(spec *corev1.PodSpec, limits bool, name corev1.ResourceName) bool {
	if spec.Resources == nil {
		return false
	}
	l := spec.Resources.Requests
	if limits {
		l = spec.Resources.Limits
	}
	_, ok := l[name]
	return ok
}

func (c *checker) noMemoryLimit() []Finding {
	return c.perNamespace("no-memory-limit", sevInfo, func(w *workload) string {
		return eachContainer(w.spec, false, func(ct *corev1.Container) bool {
			_, ok := w.liveContainer(ct).Resources.Limits[corev1.ResourceMemory]
			return !ok && !podHas(w.spec, true, corev1.ResourceMemory)
		})
	}, func(ns string, list []flagged, f *Finding) {
		n := len(list)
		f.Title = fmt.Sprintf("%s %s no memory limit", inNamespace(n, ns), choose(n, "has", "have"))
		f.Detail = "If such a container has a memory leak, it can use all memory of the node, and Kubernetes then stops other pods too."
		f.Fixes = c.resourceFixes(list, true)
	})
}

func (c *checker) noRequests() []Finding {
	missing := func(w *workload, ct *corev1.Container) []string {
		var out []string
		for _, r := range []corev1.ResourceName{corev1.ResourceCPU, corev1.ResourceMemory} {
			if _, ok := w.liveContainer(ct).Resources.Requests[r]; !ok && !podHas(w.spec, false, r) {
				out = append(out, string(r))
			}
		}
		return out
	}
	return c.perNamespace("no-requests", sevInfo, func(w *workload) string {
		var parts []string
		for i := range w.spec.Containers {
			ct := &w.spec.Containers[i]
			if m := missing(w, ct); len(m) > 0 {
				parts = append(parts, fmt.Sprintf("container %s: %s", ct.Name, strings.Join(m, " and ")))
			}
		}
		return firstNames(parts, 4)
	}, func(ns string, list []flagged, f *Finding) {
		n := len(list)
		f.Title = fmt.Sprintf("%s %s a missing CPU or memory request", inNamespace(n, ns), choose(n, "has", "have"))
		f.Detail = "The scheduler does not know how much these containers need, so it can put too many pods on one node. Kubernetes stops pods without requests first when a node has no memory left."
		f.Fixes = c.resourceFixes(list, false)
	})
}

// resourceFixes makes commands from the live use of at most 3 workloads. When
// the use is not known, it shows an example.
func (c *checker) resourceFixes(list []flagged, limit bool) []Fix {
	var out []Fix
	for _, x := range list {
		if len(out) == 3 || !canSetResources(x.w.ref.Kind) {
			continue
		}
		for i := range x.w.spec.Containers {
			ct := &x.w.spec.Containers[i]
			u, ok := c.liveUse(x.w, ct.Name)
			if !ok {
				continue
			}
			live := x.w.liveContainer(ct).Resources
			note := "The value comes from the use at one moment. Compare it with your monitoring first. It starts new pods."
			if _, has := live.Limits[corev1.ResourceMemory]; limit && !has {
				low := rl(live.Requests, corev1.ResourceMemory, false)
				v := memQuantity(roundUp(max(2*u.mem, low, 64*mib), 16*mib))
				out = append(out, c.setResourcesFix("Set a memory limit for "+x.w.title(), x.w, ct.Name, "", "memory="+v, note))
				break
			}
			_, hasCPU := live.Requests[corev1.ResourceCPU]
			_, hasMem := live.Requests[corev1.ResourceMemory]
			if !limit && !(hasCPU && hasMem) {
				var req []string
				if !hasCPU {
					req = append(req, "cpu="+cpuQuantity(roundUp(max(1.5*u.cpu, 0.01), 0.01)))
				}
				if !hasMem {
					req = append(req, "memory="+memQuantity(roundUp(max(1.25*u.mem, 32*mib), 16*mib)))
				}
				out = append(out, c.setResourcesFix("Set requests for "+x.w.title(), x.w, ct.Name, strings.Join(req, ","), "", note))
				break
			}
		}
	}
	if len(out) == 0 {
		text := "resources:\n  requests:\n    cpu: 50m\n    memory: 128Mi\n"
		if limit {
			text = "resources:\n  limits:\n    memory: 256Mi\n"
		}
		out = append(out, yamlFix("Example for a small app", text,
			"Put this in the container, and change the values to what the app needs. With metrics-server, Bunting can propose values."))
	}
	return out
}

// servicesOf returns the names of the Services that select a workload.
func (c *checker) servicesOf(w *workload) []*corev1.Service {
	var out []*corev1.Service
	for i := range c.s.services {
		if svc := &c.s.services[i]; svc.Namespace == w.ref.Namespace && selects(svc, w.labels) {
			out = append(out, svc)
		}
	}
	return out
}

func (c *checker) noProbes() []Finding {
	return c.perNamespace("no-probes", sevInfo, func(w *workload) string {
		if w.ref.Kind == "CronJob" || w.ref.Kind == "Job" {
			return ""
		}
		// One probe in the pod is enough: the pod is ready only when all
		// containers are ready.
		for _, ct := range slices.Concat(w.spec.InitContainers, w.spec.Containers) {
			if ct.ReadinessProbe != nil {
				return ""
			}
		}
		svcs := c.servicesOf(w)
		if len(svcs) == 0 {
			return ""
		}
		return "behind Service " + svcs[0].Name
	}, func(ns string, list []flagged, f *Finding) {
		n := len(list)
		f.Title = fmt.Sprintf("%s %s no readiness probe", inNamespace(n, ns), choose(n, "has", "have"))
		f.Detail = "The Service sends requests to a pod as soon as its containers run, also when the app is not ready yet. During each rollout some requests can fail."
		w := list[0].w
		if port := servicePort(c.servicesOf(w)[0], w.spec); port != "" {
			f.Fixes = []Fix{yamlFix("Readiness probe for "+w.title(), "readinessProbe:\n  tcpSocket:\n    port: "+port+"\n  periodSeconds: 10\n",
				w.note("Put this in the container that serves the port. If the app has a health page, use httpGet: it finds more problems."))}
		}
	})
}

// servicePort returns the port of the pods to which a Service sends traffic.
func servicePort(svc *corev1.Service, spec *corev1.PodSpec) string {
	if len(svc.Spec.Ports) == 0 {
		return ""
	}
	p := svc.Spec.Ports[0]
	if t := p.TargetPort.String(); t != "" && t != "0" {
		return t
	}
	return strconv.Itoa(int(p.Port))
}

// --- Upgrade ---

// supportEnds has the end of support of the versions 1.x of the Kubernetes
// project.
var supportEnds = map[int]string{
	27: "2024-07-16", 28: "2024-10-22", 29: "2025-02-28", 30: "2025-07-15", 31: "2025-11-11", 32: "2026-02-28",
	33: "2026-06-28", 34: "2026-10-27", 35: "2027-02-28", 36: "2027-06-28", 37: "2027-10-28", 38: "2028-02-28",
}

const oldestSupportEntry = 27

var versionPattern = regexp.MustCompile(`^v?(\d+)\.(\d+)`)

func parseVersion(v string) (major, minor int, ok bool) {
	m := versionPattern.FindStringSubmatch(v)
	if m == nil {
		return 0, 0, false
	}
	major, _ = strconv.Atoi(m[1])
	minor, _ = strconv.Atoi(m[2])
	return major, minor, true
}

func (c *checker) versionSupport() []Finding {
	major, minor, _ := parseVersion(c.s.version)
	date, known := supportEnds[minor]
	if major != 1 || (!known && minor >= oldestSupportEntry) {
		return nil // newer than the table
	}
	name := fmt.Sprintf("%d.%d", major, minor)
	managed := "Managed services such as EKS, GKE and AKS can support a version for a longer time: check the page of your provider."
	f := Finding{
		ID: findingID("version-support", name), Severity: sevWarning, Title: "Kubernetes " + name + " has no support any more",
		Detail:   "The Kubernetes project makes no security fixes for this version. " + managed,
		Objects:  []ObjectRef{},
		Evidence: []string{"The API server has version " + c.s.version},
		Fixes:    []Fix{readFix("Show the versions", c.kubectl("", "version"))},
	}
	if known {
		// The support lasts until the end of the day.
		end, _ := time.Parse(time.DateOnly, date)
		left := end.Add(24 * time.Hour).Sub(c.now)
		if left > 60*24*time.Hour {
			return nil
		}
		if left > 0 {
			f.Severity = sevInfo
			f.Title = fmt.Sprintf("The support of Kubernetes %s ends in %s", name, ageText(left))
			f.Detail = "After this date the Kubernetes project makes no security fixes for this version. Plan the upgrade. " + managed
			f.Evidence = append(f.Evidence, "The support ends on "+date)
		} else {
			f.Evidence = append(f.Evidence, "The support ended on "+date)
		}
	}
	return []Finding{f}
}

func (c *checker) versionSkew() []Finding {
	_, server, _ := parseVersion(c.s.version)
	f := Finding{ID: findingID("version-skew"), Severity: sevInfo}
	oldest, newer := 0, false
	for i := range c.s.nodes {
		n := &c.s.nodes[i]
		_, minor, ok := parseVersion(n.Status.NodeInfo.KubeletVersion)
		if !ok || minor == server {
			continue
		}
		oldest = max(oldest, server-minor)
		newer = newer || minor > server
		f.Objects = append(f.Objects, withNote(builtinRef("Node", "", n.Name), n.Status.NodeInfo.KubeletVersion))
	}
	n := len(f.Objects)
	if n == 0 {
		return nil
	}
	slices.SortFunc(f.Objects, compareRefs)
	f.Title = plural(n, "node") + choose(n, " has", " have") + " an older version than the API server"
	f.Evidence = []string{"The API server has version " + c.s.version}
	f.Fixes = []Fix{readFix("Show the version of each node", c.kubectl("", "get", "nodes"))}
	switch {
	case newer:
		f.Severity = sevCritical
		f.Title = "Some nodes have a newer version than the API server"
		f.Detail = "Kubernetes does not support this. Upgrade the control plane first, and the nodes after it."
	case oldest > 3:
		f.Severity = sevCritical
		f.Detail = fmt.Sprintf("The oldest node is %d minor versions behind. Kubernetes supports at most 3, so pods on this node can fail in strange ways.", oldest)
	case oldest == 3:
		f.Severity = sevWarning
		f.Detail = "The oldest node is 3 minor versions behind. This is the maximum: upgrade the nodes before the next upgrade of the control plane."
	default:
		f.Detail = "This is supported, and it is normal during an upgrade. Upgrade the nodes also."
	}
	return []Finding{f}
}

func (c *checker) removedAPIs() []Finding {
	type api struct{ group, version, resource, removed string }
	seen := map[api]bool{}
	for _, d := range c.s.deprecated {
		seen[api{d.group, d.version, d.resource, d.removed}] = true
	}
	list := slices.Collect(maps.Keys(seen))
	slices.SortFunc(list, func(a, b api) int {
		return cmp.Or(strings.Compare(a.group, b.group), strings.Compare(a.resource, b.resource), strings.Compare(a.version, b.version))
	})
	var out []Finding
	for _, a := range list {
		gv := strings.TrimPrefix(a.group+"/"+a.version, "/")
		out = append(out, Finding{
			ID: findingID("removed-apis", a.group, a.version, a.resource), Severity: sevWarning,
			Title:    fmt.Sprintf("Something uses the old API %s %s", gv, a.resource),
			Detail:   fmt.Sprintf("Kubernetes %s does not have this API any more, so the client fails after the upgrade. Find the manifest, the chart or the controller that uses it, and change it to the newer version.", a.removed),
			Objects:  []ObjectRef{},
			Evidence: []string{"The API server remembers the use until it starts again. It does not tell which client it was"},
			Fixes: []Fix{readFix("Show the old APIs that clients use",
				c.kubectl("", "get", "--raw", "/metrics")+" | grep "+deprecatedMetric)},
		})
	}
	return out
}

func (c *checker) budgetBlocksDrain() []Finding {
	var out []Finding
	for i := range c.s.budgets {
		b := &c.s.budgets[i]
		if b.Status.DisruptionsAllowed > 0 || b.Status.ExpectedPods == 0 {
			continue
		}
		ref := builtinRef("PodDisruptionBudget", b.Namespace, b.Name)
		f := Finding{
			ID: findingID("pdb-blocks-drain", b.Namespace, b.Name), Severity: sevWarning, Namespace: b.Namespace,
			Title:   fmt.Sprintf("The disruption budget %s/%s blocks a node drain", b.Namespace, b.Name),
			Objects: []ObjectRef{ref}, Fixes: []Fix{c.describeFix(ref)},
			Evidence: []string{fmt.Sprintf("%d pods must be healthy, and %d of %d are healthy", b.Status.DesiredHealthy, b.Status.CurrentHealthy, b.Status.ExpectedPods)},
		}
		if b.Status.DesiredHealthy >= b.Status.ExpectedPods {
			f.Detail = "The budget wants all pods all the time, so Kubernetes can never move one. A node upgrade stops here until somebody removes the pod by hand."
			f.Fixes = append(f.Fixes, changeFix("Allow one missing pod",
				c.kubectl(b.Namespace, "patch", "pdb", b.Name, "--type=merge", "-p", `{"spec":{"minAvailable":null,"maxUnavailable":1}}`),
				"The app must work for a short time with one pod less. As an alternative, add one more replica."))
		} else {
			f.Detail = "Some of its pods are not healthy, so no other pod can stop now. Repair these pods before you drain a node."
		}
		out = append(out, f)
	}
	return sortFindings(out)
}

func (c *checker) singleReplica() []Finding {
	return c.perNamespace("single-replica", sevInfo, func(w *workload) string {
		if (w.ref.Kind != "Deployment" && w.ref.Kind != "StatefulSet") || w.wanted != 1 || !w.template {
			return ""
		}
		svcs := c.servicesOf(w)
		if len(svcs) == 0 {
			return ""
		}
		return "behind Service " + svcs[0].Name
	}, func(ns string, list []flagged, f *Finding) {
		n := len(list)
		f.Title = fmt.Sprintf("%s %s only one replica", inNamespace(n, ns), choose(n, "has", "have"))
		f.Detail = "When the node of this pod is drained for an upgrade, the Service has no pod until the new one is ready."
		for _, x := range list {
			if x.w.ref.Kind == "Deployment" {
				f.Fixes = []Fix{changeFix("Run two replicas of "+x.w.title(), c.kubectl(ns, "scale", target(x.w.ref), "--replicas=2"),
					x.w.note("Check first that two copies of the app can run at the same time."))}
				return
			}
		}
	})
}
