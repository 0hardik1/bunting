package main

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

var testNow = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

func before(d time.Duration) metav1.Time { return metav1.NewTime(testNow.Add(-d)) }

func ptr[T any](v T) *T { return &v }

// emptySnapshot is a cluster without objects. All sources were read.
func emptySnapshot() *snapshot {
	s := &snapshot{version: "v1.37.0", read: map[string]bool{}, failed: map[string]string{}, kindKeys: map[string]string{}}
	for src := range readers {
		s.read[src] = true
	}
	return s
}

func meta(ns, name string, age time.Duration) metav1.ObjectMeta {
	return metav1.ObjectMeta{Namespace: ns, Name: name, CreationTimestamp: before(age)}
}

func ownedBy(m metav1.ObjectMeta, apiVersion, kind, name string) metav1.ObjectMeta {
	m.OwnerReferences = []metav1.OwnerReference{{APIVersion: apiVersion, Kind: kind, Name: name, Controller: ptr(true)}}
	return m
}

func resources(list ...string) corev1.ResourceList {
	out := corev1.ResourceList{}
	for i := 0; i < len(list); i += 2 {
		out[corev1.ResourceName(list[i])] = resource.MustParse(list[i+1])
	}
	return out
}

// goodContainer passes all checks of settings.
func goodContainer(name string) corev1.Container {
	return corev1.Container{
		Name: name, Image: "registry.example.com/" + name + ":1.0",
		ReadinessProbe:  &corev1.Probe{},
		SecurityContext: &corev1.SecurityContext{RunAsNonRoot: ptr(true)},
		Resources:       corev1.ResourceRequirements{Requests: resources("cpu", "100m", "memory", "64Mi"), Limits: resources("memory", "128Mi")},
	}
}

// addDeployment adds a Deployment with its ReplicaSet and its pods. All pods
// are ready and all settings are good. The returned pods can be changed.
func (s *snapshot) addDeployment(ns, name string, pods int) (*appsv1.Deployment, []*corev1.Pod) {
	spec := corev1.PodSpec{RestartPolicy: corev1.RestartPolicyAlways, NodeName: "n1", Containers: []corev1.Container{goodContainer("app")}}
	l := map[string]string{"app": name}
	s.deployments = append(slices.Clone(s.deployments), appsv1.Deployment{
		ObjectMeta: meta(ns, name, 48*time.Hour),
		Spec:       appsv1.DeploymentSpec{Replicas: ptr(int32(pods)), Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: l}, Spec: *spec.DeepCopy()}},
		Status:     appsv1.DeploymentStatus{ReadyReplicas: int32(pods)},
	})
	s.replicaSets = append(s.replicaSets, replicaSet{
		namespace: ns, name: name + "-5d4f", revision: 1, created: testNow.Add(-48 * time.Hour),
		owner: &metav1.OwnerReference{APIVersion: "apps/v1", Kind: "Deployment", Name: name},
	})
	// The slice must not move later: the tests keep pointers to the pods.
	if cap(s.pods) < 500 {
		s.pods = append(make([]corev1.Pod, 0, 500), s.pods...)
	}
	first := len(s.pods)
	for i := range pods {
		p := corev1.Pod{ObjectMeta: ownedBy(meta(ns, fmt.Sprintf("%s-5d4f-%c", name, 'a'+i), 48*time.Hour), "apps/v1", "ReplicaSet", name+"-5d4f"), Spec: *spec.DeepCopy()}
		p.Labels = map[string]string{"app": name, "pod-template-hash": "5d4f"}
		p.Status = corev1.PodStatus{
			Phase:             corev1.PodRunning,
			Conditions:        []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionTrue}, {Type: corev1.PodReady, Status: corev1.ConditionTrue, LastTransitionTime: before(47 * time.Hour)}},
			ContainerStatuses: []corev1.ContainerStatus{{Name: "app", Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: before(47 * time.Hour)}}}},
		}
		s.pods = append(s.pods, p)
	}
	var out []*corev1.Pod
	for i := first; i < len(s.pods); i++ {
		out = append(out, &s.pods[i])
	}
	return &s.deployments[len(s.deployments)-1], out
}

func (s *snapshot) addNode(name string, cpu, mem string) *corev1.Node {
	s.nodes = append(slices.Clone(s.nodes), corev1.Node{
		ObjectMeta: meta("", name, 100*time.Hour),
		Status: corev1.NodeStatus{
			Allocatable: resources("cpu", cpu, "memory", mem, "pods", "110"),
			Conditions:  []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
			NodeInfo:    corev1.NodeSystemInfo{KubeletVersion: "v1.37.0"},
		},
	})
	return &s.nodes[len(s.nodes)-1]
}

func stopped(code int32, reason string, ago, ran time.Duration) *corev1.ContainerStateTerminated {
	return &corev1.ContainerStateTerminated{ExitCode: code, Reason: reason, FinishedAt: before(ago), StartedAt: before(ago + ran)}
}

func notReady(p *corev1.Pod, since time.Duration) {
	c := podCondition(p, corev1.PodReady)
	c.Status, c.LastTransitionTime, c.Reason = corev1.ConditionFalse, before(since), "ContainersNotReady"
	p.Status.ContainerStatuses[0].Ready = false
}

// crash puts a pod in CrashLoopBackOff.
func crash(p *corev1.Pod, code int32, reason string) {
	notReady(p, time.Minute)
	st := &p.Status.ContainerStatuses[0]
	st.RestartCount = 6
	st.State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}
	st.LastTerminationState.Terminated = stopped(code, reason, 2*time.Minute, time.Second)
}

func waiting(p *corev1.Pod, reason, message string) {
	notReady(p, 20*time.Minute)
	p.Status.Phase = corev1.PodPending
	p.Status.ContainerStatuses[0].State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason, Message: message}}
}

func pending(p *corev1.Pod, age time.Duration, reason, message string) {
	p.CreationTimestamp = before(age)
	p.Spec.NodeName = ""
	p.Status = corev1.PodStatus{Phase: corev1.PodPending, Conditions: []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: reason, Message: message}}}
}

func testOptions() checkOptions {
	return checkOptions{Context: "prod", IgnoredNamespaces: []string{"kube-system"}, Now: testNow}
}

// run returns the findings of one check.
func run(t *testing.T, s *snapshot, id string) []Finding {
	t.Helper()
	for pack, list := range packChecks {
		for _, ch := range list {
			if ch.id != id {
				continue
			}
			res := runChecks(s, pack, testOptions())
			if !slices.Contains(res.Done, id) {
				t.Fatalf("%s did not run: %+v", id, res.Skipped)
			}
			var out []Finding
			for _, f := range res.Findings {
				if f.Check == id {
					out = append(out, f)
				}
			}
			return out
		}
	}
	t.Fatalf("no check %s", id)
	return nil
}

func one(t *testing.T, s *snapshot, id, severity string) Finding {
	t.Helper()
	list := run(t, s, id)
	if len(list) != 1 {
		t.Fatalf("%s: got %d findings, want 1: %+v", id, len(list), list)
	}
	if list[0].Severity != severity {
		t.Errorf("%s: got severity %s, want %s", id, list[0].Severity, severity)
	}
	return list[0]
}

func none(t *testing.T, s *snapshot, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if list := run(t, s, id); len(list) != 0 {
			t.Errorf("%s: got %q, want nothing", id, list[0].Title)
		}
	}
}

func contains(t *testing.T, what, text, part string) {
	t.Helper()
	if !strings.Contains(text, part) {
		t.Errorf("%s: %q is not in %q", what, part, text)
	}
}

func allFixes(f Finding) string {
	var parts []string
	for _, x := range f.Fixes {
		parts = append(parts, x.Text)
	}
	return strings.Join(parts, "\n")
}

func TestHealthyClusterHasNoFindings(t *testing.T) {
	s := emptySnapshot()
	s.addNode("n1", "8", "16Gi")
	s.addDeployment("shop", "web", 2)
	s.services = []corev1.Service{{ObjectMeta: meta("shop", "web", time.Hour), Spec: corev1.ServiceSpec{Selector: map[string]string{"app": "web"}}}}
	s.networkPolicies = []networkingv1.NetworkPolicy{{ObjectMeta: meta("shop", "default", time.Hour)}}
	for _, pack := range packOrder {
		res := runChecks(s, pack, testOptions())
		for _, f := range res.Findings {
			t.Errorf("%s: %s", f.Check, f.Title)
		}
		if len(res.Skipped) > 0 || len(res.Done) != len(packChecks[pack]) {
			t.Errorf("%s: %d checks done, skipped %+v", pack, len(res.Done), res.Skipped)
		}
	}
}

func TestCrashLoopIsOneFindingForAWorkload(t *testing.T) {
	s := emptySnapshot()
	_, pods := s.addDeployment("shop", "api", 3)
	crash(pods[0], 1, "Error")
	crash(pods[1], 1, "Error")
	f := one(t, s, "pod-crashloop", sevCritical)
	if f.Title != "Deployment shop/api is in a crash loop" || f.Count != 3 || f.Objects[0].Key != "deployments.apps" {
		t.Errorf("got %q with %+v", f.Title, f.Objects)
	}
	contains(t, "evidence", f.Evidence[0], "exit code 1 in 2 pods, up to 6 restarts")
	contains(t, "fix", f.Fixes[0].Text, "kubectl --context prod -n shop logs api-5d4f-a -c app --previous")
	none(t, s, "pod-not-ready", "pod-restarts", "workload-unavailable")

	// The ID does not change with the pods, the ReplicaSet, or the time.
	s2 := emptySnapshot()
	_, pods = s2.addDeployment("shop", "api", 1)
	s2.replicaSets[0].name = "api-77aa"
	pods[0].Name, pods[0].OwnerReferences[0].Name = "api-77aa-x", "api-77aa"
	crash(pods[0], 2, "Error")
	if g := one(t, s2, "pod-crashloop", sevCritical); g.ID != f.ID {
		t.Error("the ID changed with the name of the pod")
	}
	// Without the list of the ReplicaSets, the name of the pod's owner gives
	// the same Deployment.
	s.replicaSets, s.read[srcReplicaSets] = nil, false
	if g := one(t, s, "pod-crashloop", sevCritical); g.ID != f.ID || g.Objects[0].Name != "api" {
		t.Errorf("got %+v without the ReplicaSets", g.Objects)
	}
}

func TestCrashLoopBetweenTwoCrashes(t *testing.T) {
	s := emptySnapshot()
	_, pods := s.addDeployment("shop", "api", 1)
	st := &pods[0].Status.ContainerStatuses[0]
	st.RestartCount = 3
	st.LastTerminationState.Terminated = stopped(1, "Error", 4*time.Minute, 2*time.Second)
	one(t, s, "pod-crashloop", sevCritical)
	// It ran for some hours before it stopped: this is not a loop.
	st.LastTerminationState.Terminated = stopped(1, "Error", 4*time.Minute, 5*time.Hour)
	none(t, s, "pod-crashloop")
	// It runs for a long time now.
	st.LastTerminationState.Terminated = stopped(1, "Error", 40*time.Minute, time.Second)
	none(t, s, "pod-crashloop")
}

func TestOOMInsteadOfCrashLoop(t *testing.T) {
	s := emptySnapshot()
	_, pods := s.addDeployment("shop", "api", 2)
	crash(pods[0], 137, "OOMKilled")
	// The same problem can end with another exit code in the other pod.
	crash(pods[1], 1, "Error")
	f := one(t, s, "pod-oom", sevCritical)
	none(t, s, "pod-crashloop", "pod-restarts", "pod-not-ready")
	contains(t, "detail", f.Detail, "limit of 128Mi")
	contains(t, "fixes", allFixes(f), "set resources deployment/api -c app --limits=memory=256Mi")
	if last := f.Fixes[len(f.Fixes)-1]; !last.Changes || last.Note == "" {
		t.Errorf("the change has no caution: %+v", last)
	}

	// One time in the last day is a warning with the same ID.
	s = emptySnapshot()
	_, pods = s.addDeployment("shop", "api", 1)
	st := &pods[0].Status.ContainerStatuses[0]
	st.RestartCount = 1
	st.LastTerminationState.Terminated = stopped(137, "OOMKilled", 5*time.Hour, 3*time.Hour)
	if g := one(t, s, "pod-oom", sevWarning); g.ID != f.ID {
		t.Error("the ID changed with the severity")
	}
	st.LastTerminationState.Terminated = stopped(137, "OOMKilled", 25*time.Hour, 3*time.Hour)
	none(t, s, "pod-oom")
}

func TestImagePull(t *testing.T) {
	s := emptySnapshot()
	_, pods := s.addDeployment("shop", "api", 1)
	waiting(pods[0], "ImagePullBackOff", `Back-off pulling image "x": ErrImagePull: rpc error: code = NotFound desc = x: not found`)
	f := one(t, s, "pod-image-pull", sevCritical)
	contains(t, "detail", f.Detail, "registry.example.com/app:1.0")
	contains(t, "detail", f.Detail, "does not have this image")
	none(t, s, "pod-pending", "pod-not-ready", "workload-unavailable")

	// Older versions have the answer of the registry only in an event.
	waiting(pods[0], "ImagePullBackOff", `Back-off pulling image "x"`)
	s.events = []warningEvent{{kind: "Pod", namespace: "shop", name: pods[0].Name, reason: "Failed", message: `Failed to pull image "x": 401 Unauthorized`, count: 3, last: testNow.Add(-time.Minute)}}
	g := one(t, s, "pod-image-pull", sevCritical)
	contains(t, "detail", g.Detail, "pull secret")
	contains(t, "evidence", g.Evidence[0], "401 Unauthorized")
}

func TestConfigError(t *testing.T) {
	s := emptySnapshot()
	_, pods := s.addDeployment("shop", "api", 1)
	waiting(pods[0], "CreateContainerConfigError", `secret "db" not found`)
	f := one(t, s, "pod-config-error", sevCritical)
	contains(t, "evidence", f.Evidence[0], `secret "db" not found`)

	// Between two tries the container waits in CrashLoopBackOff. It is still
	// the same problem.
	crash(pods[0], 128, "StartError")
	pods[0].Status.ContainerStatuses[0].LastTerminationState.Terminated.Message = `exec: "serve": executable file not found in $PATH`
	g := one(t, s, "pod-config-error", sevCritical)
	contains(t, "detail", g.Detail, "command does not exist")
	none(t, s, "pod-crashloop")
}

func TestPendingPods(t *testing.T) {
	s := emptySnapshot()
	s.addNode("n1", "4", "8Gi")
	_, pods := s.addDeployment("shop", "api", 1)
	msg := "0/1 nodes are available: 1 Insufficient memory. preemption: 0/1 nodes are available"
	pending(pods[0], 4*time.Minute, "Unschedulable", msg)
	none(t, s, "pod-pending", "workload-unavailable")
	pending(pods[0], 10*time.Minute, "Unschedulable", msg)
	f := one(t, s, "pod-pending", sevWarning)
	contains(t, "detail", f.Detail, "No node has enough free room")
	if strings.Contains(strings.Join(f.Evidence, " "), "preemption") {
		t.Errorf("the evidence has the text about preemption: %q", f.Evidence)
	}
	pending(pods[0], time.Hour, "Unschedulable", msg)
	pods[0].Spec.Containers[0].Resources.Requests = resources("memory", "900Gi")
	contains(t, "detail", one(t, s, "pod-pending", sevCritical).Detail, "requests 900Gi of memory, but the largest node has only 8Gi")
	// A queue such as Kueue keeps the pod back on purpose.
	pending(pods[0], time.Hour, corev1.PodReasonSchedulingGated, "")
	none(t, s, "pod-pending")
	// The pod has a node, but the volume cannot be mounted.
	s.pods = nil
	_, pods = s.addDeployment("shop", "api", 1)
	waiting(pods[0], "ContainerCreating", "")
	pods[0].CreationTimestamp = before(time.Hour)
	s.events = []warningEvent{{kind: "Pod", namespace: "shop", name: pods[0].Name, reason: "FailedMount", message: "configmap not found", count: 4, last: testNow.Add(-time.Minute)}}
	g := one(t, s, "pod-pending", sevCritical)
	contains(t, "evidence", strings.Join(g.Evidence, "\n"), "Event FailedMount (4 times, 1 min ago): configmap not found")
}

func TestNotReadyPods(t *testing.T) {
	s := emptySnapshot()
	node := s.addNode("n1", "4", "8Gi")
	_, pods := s.addDeployment("shop", "api", 2)
	notReady(pods[0], 5*time.Minute)
	none(t, s, "pod-not-ready")
	notReady(pods[0], 20*time.Minute)
	f := one(t, s, "pod-not-ready", sevWarning)
	contains(t, "title", f.Title, "has 1 pod that is not ready")
	contains(t, "detail", f.Detail, "readiness probe of the container app fails")
	// The containers of a Job end one after the other.
	pods[0].Spec.RestartPolicy = corev1.RestartPolicyNever
	none(t, s, "pod-not-ready")
	pods[0].Spec.RestartPolicy = corev1.RestartPolicyAlways
	// The node is down: this is the problem, not the pod.
	node.Status.Conditions[0] = corev1.NodeCondition{Type: corev1.NodeReady, Status: corev1.ConditionUnknown, LastTransitionTime: before(20 * time.Minute), Message: "Kubelet stopped posting node status."}
	none(t, s, "pod-not-ready")
	g := one(t, s, "node-not-ready", sevCritical)
	contains(t, "evidence", strings.Join(g.Evidence, "\n"), "2 pods are on this node")
}

func TestRestartingPods(t *testing.T) {
	s := emptySnapshot()
	_, pods := s.addDeployment("shop", "api", 1)
	st := &pods[0].Status.ContainerStatuses[0]
	st.RestartCount = 7
	st.LastTerminationState.Terminated = stopped(1, "Error", 5*time.Hour, 3*time.Hour)
	contains(t, "detail", one(t, s, "pod-restarts", sevWarning).Detail, "7 restarts")
	// The node started again. The container did nothing wrong.
	st.LastTerminationState.Terminated = stopped(255, "Unknown", 5*time.Hour, 3*time.Hour)
	none(t, s, "pod-restarts")
	st.LastTerminationState.Terminated = stopped(1, "Error", 30*time.Hour, 3*time.Hour)
	none(t, s, "pod-restarts")
}

func TestWorkloadUnavailable(t *testing.T) {
	s := emptySnapshot()
	d, _ := s.addDeployment("shop", "api", 0)
	d.Spec.Replicas = ptr(int32(2))
	d.Status.Conditions = []appsv1.DeploymentCondition{{
		Type: "ReplicaFailure", Status: corev1.ConditionTrue, LastTransitionTime: before(time.Hour), Message: `pods "api-1" is forbidden: exceeded quota: compute`,
	}}
	f := one(t, s, "workload-unavailable", sevCritical)
	contains(t, "evidence", strings.Join(f.Evidence, "\n"), "exceeded quota")
	contains(t, "fixes", allFixes(f), "describe resourcequota")
	d.Status.Conditions[0].LastTransitionTime = before(2 * time.Minute)
	none(t, s, "workload-unavailable")

	// Turned off, or in the middle of a rollout.
	s = emptySnapshot()
	d, pods := s.addDeployment("shop", "api", 2)
	d.Spec.Replicas = ptr(int32(0))
	d.Status.ReadyReplicas = 0
	none(t, s, "workload-unavailable")
	d.Spec.Replicas = ptr(int32(3))
	d.Status.ReadyReplicas = 2
	pods[0].CreationTimestamp = before(time.Minute)
	none(t, s, "workload-unavailable")
	pods[0].CreationTimestamp = before(time.Hour)
	one(t, s, "workload-unavailable", sevWarning)
}

func TestNodeProblems(t *testing.T) {
	s := emptySnapshot()
	n := s.addNode("n1", "4", "8Gi")
	n.Status.Conditions = append(n.Status.Conditions, corev1.NodeCondition{Type: corev1.NodeDiskPressure, Status: corev1.ConditionTrue, LastTransitionTime: before(time.Hour)})
	contains(t, "title", one(t, s, "node-pressure", sevWarning).Title, "little free disk space")
	// A new node is not ready for a short time.
	n.Status.Conditions = []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionFalse}}
	n.CreationTimestamp = before(time.Minute)
	none(t, s, "node-not-ready", "node-pressure")
}

func claim(ns, name, class string, age time.Duration) corev1.PersistentVolumeClaim {
	return corev1.PersistentVolumeClaim{
		ObjectMeta: meta(ns, name, age), Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &class},
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
	}
}

func TestPendingClaims(t *testing.T) {
	s := emptySnapshot()
	s.storageClasses = []storagev1.StorageClass{{
		ObjectMeta:  metav1.ObjectMeta{Name: "standard", Annotations: map[string]string{"storageclass.kubernetes.io/is-default-class": "true"}},
		Provisioner: "disk.example.com", Parameters: map[string]string{"type": "ssd"}, VolumeBindingMode: ptr(storagev1.VolumeBindingWaitForFirstConsumer),
	}}
	// The volume is made when a pod uses the claim: this is normal.
	s.claims = []corev1.PersistentVolumeClaim{claim("shop", "unused", "standard", time.Hour)}
	none(t, s, "pvc-pending")

	s.claims = append(s.claims, claim("shop", "data-db-1", "fast", time.Hour), claim("shop", "data-db-0", "fast", time.Hour), claim("shop", "young", "fast", time.Minute))
	s.pods = make([]corev1.Pod, 2)
	for i := range s.pods {
		p := &s.pods[i]
		p.ObjectMeta = ownedBy(meta("shop", fmt.Sprintf("db-%d", i), time.Hour), "apps/v1", "StatefulSet", "db")
		pending(p, time.Hour, "Unschedulable", "0/1 nodes are available: pod has unbound immediate PersistentVolumeClaims.")
		p.Spec.Volumes = []corev1.Volume{{Name: "data", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: fmt.Sprintf("data-db-%d", i)}}}}
	}
	f := one(t, s, "pvc-pending", sevCritical)
	contains(t, "title", f.Title, "2 volume claims of StatefulSet shop/db")
	contains(t, "detail", f.Detail, `storage class "fast" does not exist`)
	contains(t, "fix", allFixes(f), "name: fast\nprovisioner: disk.example.com\nparameters:\n  type: ssd\n")
	// The pods wait for the claims, so their finding is not critical.
	g := one(t, s, "pod-pending", sevWarning)
	contains(t, "evidence", strings.Join(g.Evidence, "\n"), "waits for the volume claim data-db-0")

	// The class waits for the pod, and the pod waits for memory.
	s.claims = []corev1.PersistentVolumeClaim{claim("shop", "data-db-0", "standard", time.Hour)}
	none(t, s, "pvc-pending")
	// The storage had its turn, and failed.
	s.claims[0].Annotations = map[string]string{"volume.kubernetes.io/selected-node": "n1"}
	one(t, s, "pvc-pending", sevCritical)
	// Without the storage classes, the check still works for used claims.
	s.storageClasses, s.read[srcStorageClasses] = nil, false
	one(t, s, "pvc-pending", sevCritical)
	// No pod uses it, and the class does not exist.
	s = emptySnapshot()
	s.claims = []corev1.PersistentVolumeClaim{claim("shop", "old", "fast", time.Hour)}
	one(t, s, "pvc-pending", sevWarning)
}

func finishedJob(name, cron string, ago time.Duration, failed bool) batchv1.Job {
	j := batchv1.Job{ObjectMeta: meta("batch", name, ago+time.Minute)}
	if cron != "" {
		j.ObjectMeta = ownedBy(j.ObjectMeta, "batch/v1", "CronJob", cron)
	}
	cond := batchv1.JobCondition{Type: batchv1.JobComplete, Status: corev1.ConditionTrue, LastTransitionTime: before(ago)}
	if failed {
		cond.Type, cond.Reason = batchv1.JobFailed, "BackoffLimitExceeded"
	}
	j.Status.Conditions = []batchv1.JobCondition{cond}
	return j
}

func TestFailedJobs(t *testing.T) {
	s := emptySnapshot()
	s.jobs = []batchv1.Job{finishedJob("a", "", 30*time.Hour, true), finishedJob("b", "", time.Hour, false)}
	none(t, s, "job-failed")

	s.jobs = []batchv1.Job{finishedJob("night-1", "night", 3*time.Hour, true), finishedJob("night-2", "night", 2*time.Hour, true)}
	s.pods = []corev1.Pod{{ObjectMeta: ownedBy(meta("batch", "night-2-x", 2*time.Hour), "batch/v1", "Job", "night-2"), Status: corev1.PodStatus{
		Phase: corev1.PodFailed, ContainerStatuses: []corev1.ContainerStatus{{Name: "main", State: corev1.ContainerState{Terminated: stopped(3, "Error", 2*time.Hour, time.Second)}}},
	}}}
	f := one(t, s, "job-failed", sevWarning)
	contains(t, "title", f.Title, "CronJob batch/night failed 2 times")
	contains(t, "evidence", strings.Join(f.Evidence, "\n"), "Container main: exit code 3")
	contains(t, "fixes", allFixes(f), "create job night-manual --from=cronjob/night")
	// The next run was good.
	s.jobs = append(s.jobs, finishedJob("night-3", "night", time.Hour, false))
	if g := one(t, s, "job-failed", sevInfo); g.ID != f.ID {
		t.Error("the ID changed after a good run")
	}
}

func service(ns, name, app string) corev1.Service {
	return corev1.Service{ObjectMeta: meta(ns, name, time.Hour), Spec: corev1.ServiceSpec{
		Type: corev1.ServiceTypeClusterIP, Selector: map[string]string{"app": app}, Ports: []corev1.ServicePort{{Port: 80, TargetPort: intstr.FromInt32(8080)}},
	}}
}

func TestServicesWithoutPods(t *testing.T) {
	s := emptySnapshot()
	_, pods := s.addDeployment("shop", "api", 1)
	s.services = []corev1.Service{service("shop", "api", "api"), {ObjectMeta: meta("shop", "ext", time.Hour), Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeExternalName}}}
	none(t, s, "service-no-endpoints")

	crash(pods[0], 1, "Error")
	f := one(t, s, "service-no-endpoints", sevWarning)
	contains(t, "evidence", f.Evidence[0], "Deployment shop/api is in a crash loop")

	// The new pod of a rollout starts.
	s.pods = nil
	_, pods = s.addDeployment("shop", "api", 1)
	notReady(pods[0], time.Minute)
	pods[0].CreationTimestamp = before(time.Minute)
	none(t, s, "service-no-endpoints")

	// The app is turned off.
	s = emptySnapshot()
	s.addDeployment("shop", "api", 0)
	s.services = []corev1.Service{service("shop", "api", "api")}
	none(t, s, "service-no-endpoints")

	s.services = []corev1.Service{service("shop", "ghost", "nobody")}
	f = one(t, s, "service-no-endpoints", sevWarning)
	contains(t, "detail", f.Detail, "matches no pod")
	contains(t, "evidence", f.Evidence[0], "app=nobody")
}

func TestStuckTerminating(t *testing.T) {
	s := emptySnapshot()
	node := s.addNode("n1", "4", "8Gi")
	_, pods := s.addDeployment("shop", "api", 2)
	pods[0].DeletionTimestamp = ptr(before(5 * time.Minute))
	none(t, s, "stuck-terminating")
	pods[0].DeletionTimestamp = ptr(before(time.Hour))
	f := one(t, s, "stuck-terminating", sevWarning)
	contains(t, "fixes", allFixes(f), "delete pod api-5d4f-a --grace-period=0 --force")
	// A finalizer has a reason: do not propose to break it.
	pods[0].Finalizers = []string{"example.com/backup"}
	f = one(t, s, "stuck-terminating", sevWarning)
	contains(t, "evidence", strings.Join(f.Evidence, "\n"), "example.com/backup")
	if strings.Contains(allFixes(f), "delete") {
		t.Error("the fix ignores the finalizer")
	}
	node.Status.Conditions[0].Status = corev1.ConditionFalse
	none(t, s, "stuck-terminating")

	s = emptySnapshot()
	s.namespaces = []corev1.Namespace{{ObjectMeta: meta("", "old", 100*time.Hour), Status: corev1.NamespaceStatus{Conditions: []corev1.NamespaceCondition{
		{Type: "NamespaceFinalizersRemaining", Status: corev1.ConditionTrue, Message: "Some content in the namespace has finalizers remaining: example.com/x in 1 resource instances"},
		{Type: "NamespaceDeletionContentFailure", Status: corev1.ConditionFalse, Message: "All content successfully deleted"},
	}}}}
	s.namespaces[0].DeletionTimestamp = ptr(before(time.Hour))
	f = one(t, s, "stuck-terminating", sevWarning)
	contains(t, "evidence", strings.Join(f.Evidence, "\n"), "finalizers remaining")
	if len(f.Evidence) != 2 {
		t.Errorf("got evidence %q", f.Evidence)
	}
}

func TestCertificates(t *testing.T) {
	day := 24 * time.Hour
	crt := func(ns string, left, life time.Duration) tlsCert {
		end := testNow.Add(left)
		return tlsCert{namespace: ns, name: "tls", subject: "shop.example.com", names: []string{"shop.example.com"}, notAfter: end, notBefore: end.Add(-life)}
	}
	s := emptySnapshot()
	s.certs = []tlsCert{crt("a", 40*day, 365*day)}
	none(t, s, "cert-expiry")
	s.certs = []tlsCert{crt("a", 20*day, 365*day)}
	contains(t, "title", one(t, s, "cert-expiry", sevWarning).Title, "expires in 20 days")
	s.certs = []tlsCert{crt("a", 3*day, 365*day)}
	one(t, s, "cert-expiry", sevCritical)
	s.certs = []tlsCert{crt("a", -3*day, 365*day)}
	contains(t, "title", one(t, s, "cert-expiry", sevCritical).Title, "expired 3 days ago")
	// One certificate in many namespaces is one problem.
	s.certs = []tlsCert{crt("b", 3*day, 365*day), crt("a", 3*day, 365*day)}
	if f := one(t, s, "cert-expiry", sevCritical); f.Count != 2 || f.Objects[0].Namespace != "a" {
		t.Errorf("got %+v", f.Objects)
	}
	// cert-manager renews it when a third of its life is left.
	c := crt("a", 29*day, 90*day)
	c.certManager = "shop"
	s.certs = []tlsCert{c}
	none(t, s, "cert-expiry")
	c = crt("a", 20*day, 90*day)
	c.certManager, c.renewAt = "shop", testNow.Add(-10*day)
	s.certs = []tlsCert{c}
	contains(t, "evidence", strings.Join(one(t, s, "cert-expiry", sevWarning).Evidence, "\n"), "cert-manager did not renew it")
}

func TestWebhooksAndExtensionAPIs(t *testing.T) {
	s := emptySnapshot()
	_, pods := s.addDeployment("policy", "gate", 1)
	s.services = []corev1.Service{service("policy", "gate", "gate"), {ObjectMeta: meta("policy", "outside", time.Hour)}}
	s.validating = []webhook{{config: "gate", serviceNamespace: "policy", service: "gate", names: []string{"gate.example.com"}, blocks: []string{"CREATE pods"}}}
	s.mutating = []webhook{{config: "outside", serviceNamespace: "policy", service: "outside"}}
	s.apiServices = []apiService{{name: "v1.good", available: true}, {name: "v1.new", since: testNow.Add(-time.Minute)}}
	none(t, s, "webhook-down", "apiservice-down")

	crash(pods[0], 1, "Error")
	f := one(t, s, "webhook-down", sevCritical)
	contains(t, "evidence", strings.Join(f.Evidence, "\n"), "CREATE pods")
	s.validating[0].service = "gone"
	contains(t, "evidence", one(t, s, "webhook-down", sevCritical).Evidence[0], "does not exist")

	s.apiServices = []apiService{
		{name: "v1beta1.metrics.k8s.io", serviceNamespace: "kube-system", service: "metrics-server", message: "no response", since: testNow.Add(-time.Hour)},
		{name: "v1.metrics.k8s.io", serviceNamespace: "kube-system", service: "metrics-server", message: "no response", since: testNow.Add(-time.Hour)},
	}
	if f := one(t, s, "apiservice-down", sevWarning); f.Count != 3 {
		t.Errorf("got %+v", f.Objects)
	}
}

func TestRepeatedWarnings(t *testing.T) {
	s := emptySnapshot()
	_, pods := s.addDeployment("shop", "api", 1)
	event := func(kind, name string, count int, ago time.Duration) warningEvent {
		return warningEvent{kind: kind, namespace: "shop", name: name, reason: "Unhealthy", message: "Readiness probe failed", count: count, last: testNow.Add(-ago)}
	}
	s.events = []warningEvent{
		event("Pod", pods[0].Name, 9, time.Minute),
		event("Pod", pods[0].Name, 50, 2*time.Hour),
		event("Pod", "deleted", 50, time.Minute),
		event("Service", "deleted", 50, time.Minute),
	}
	none(t, s, "repeated-warnings")
	s.events = append(s.events, event("Pod", pods[0].Name, 12, time.Minute))
	f := one(t, s, "repeated-warnings", sevInfo)
	contains(t, "title", f.Title, "Deployment shop/api has repeated warnings (Unhealthy)")
	// Another finding explains the warnings.
	crash(pods[0], 1, "Error")
	none(t, s, "repeated-warnings")

	// A node has no namespace, but its event can have one.
	s = emptySnapshot()
	s.addNode("n1", "4", "8Gi")
	s.events = []warningEvent{{kind: "Node", namespace: "default", name: "n1", reason: "Slow", message: "slow disk", count: 30, last: testNow}, {reason: "Odd", count: 30, last: testNow}}
	if f := one(t, s, "repeated-warnings", sevInfo); f.Title != "Node n1 has repeated warnings (Slow)" || f.Namespace != "" {
		t.Errorf("got %q in %q", f.Title, f.Namespace)
	}
}

func TestRolloutEvidence(t *testing.T) {
	s := emptySnapshot()
	_, pods := s.addDeployment("shop", "api", 1)
	crash(pods[0], 1, "Error")
	if f := one(t, s, "pod-crashloop", sevCritical); strings.Contains(strings.Join(f.Evidence, " ")+allFixes(f), "evision") {
		t.Error("a rollout of two days ago is not evidence")
	}
	r := s.replicaSets[0]
	r.name, r.revision, r.created = "api-new", 2, testNow.Add(-3*time.Hour)
	s.replicaSets = append(s.replicaSets, r)
	f := one(t, s, "pod-crashloop", sevCritical)
	contains(t, "evidence", strings.Join(f.Evidence, "\n"), "Revision 2 rolled out 3 h ago")
	contains(t, "fixes", allFixes(f), "rollout undo deployment/api --to-revision=1")
	s.deployments[0].Labels = map[string]string{"app.kubernetes.io/managed-by": "Helm"}
	f = one(t, s, "pod-crashloop", sevCritical)
	contains(t, "note", f.Fixes[len(f.Fixes)-1].Note, "Helm manages this workload")
}

func TestSecuritySettings(t *testing.T) {
	s := emptySnapshot()
	d, _ := s.addDeployment("shop", "agent", 1)
	spec := &d.Spec.Template.Spec
	spec.HostNetwork = true
	spec.Volumes = []corev1.Volume{{Name: "root", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/"}}}}
	ct := &spec.Containers[0]
	ct.Image = "registry.example.com:5000/agent"
	ct.SecurityContext = &corev1.SecurityContext{Privileged: ptr(true)}
	// The same problems in an ignored namespace, and in an app that is off.
	for i, x := range []struct{ ns, name string }{{"kube-system", "proxy"}, {"shop", "off"}} {
		e, _ := s.addDeployment(x.ns, x.name, 1-i)
		e.Spec.Template.Spec = *s.deployments[0].Spec.Template.Spec.DeepCopy()
	}
	for id, note := range map[string]string{
		"privileged": "container app", "host-access": "host network, path /", "run-as-root": "container app",
		"image-latest": "image registry.example.com:5000/agent",
	} {
		sev := sevInfo
		if id == "privileged" || id == "host-access" {
			sev = sevWarning
		}
		f := one(t, s, id, sev)
		if f.Count != 1 || f.Objects[0].Name != "agent" || f.Objects[0].Note != note || f.Namespace != "shop" {
			t.Errorf("%s: got %+v", id, f.Objects)
		}
	}
	// The pod can forbid root for all of its containers.
	s.deployments[0].Spec.Template.Spec.SecurityContext = &corev1.PodSecurityContext{RunAsUser: ptr(int64(1000))}
	none(t, s, "run-as-root")
}

func TestUnpinnedImages(t *testing.T) {
	for image, want := range map[string]bool{
		"busybox": true, "busybox:latest": true, "busybox:1.36": false, "host:5000/app": true, "host:5000/app:2": false,
		"app@sha256:73aaf0": false, "app:latest@sha256:73aaf0": false, "": false,
	} {
		if got := unpinned(image); got != want {
			t.Errorf("unpinned(%q) = %v", image, got)
		}
	}
}

func TestCredentialNames(t *testing.T) {
	for name, want := range map[string]bool{
		"DB_PASSWORD": true, "PGPASSWORD": true, "dbPassword": true, "spring.datasource.password": true, "API_KEY": true, "apiKey": true,
		"AWS_SECRET_ACCESS_KEY": true, "CLIENT_SECRET": true, "SECRET_KEY_BASE": true, "GITHUB_TOKEN": true, "DB_PASS": true, "DB_PWD": true, "TOKEN_2": true,
		"DB_PASSWORD_FILE": false, "TOKEN_URL": false, "AWS_ACCESS_KEY_ID": false, "SECRET_NAME": false, "TOKEN_TTL": false, "PWD": false,
		"COMPASS": false, "CACHE_KEY": false, "IMAGE_PULL_SECRET": false, "LOG_LEVEL": false, "KEYBOARD": false,
	} {
		if got := looksLikeCredential(name); got != want {
			t.Errorf("looksLikeCredential(%q) = %v", name, got)
		}
	}
}

func TestEnvSecretNeverShowsTheValue(t *testing.T) {
	const planted = "hunter2-planted"
	s := emptySnapshot()
	d, pods := s.addDeployment("shop", "api", 1)
	env := []corev1.EnvVar{
		{Name: "DB_PASSWORD", Value: planted},
		{Name: "DATABASE_URL", Value: "postgres://shop:" + planted + "@db:5432/shop"},
		{Name: "LOG_LEVEL", Value: planted},
		{Name: "OTHER_PASSWORD", ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{Key: "x"}}},
		{Name: "USE_TOKEN", Value: "true"},
		{Name: "TOKEN", Value: "/var/run/token"},
	}
	d.Spec.Template.Annotations = map[string]string{"kubectl.kubernetes.io/last-applied-configuration": planted}
	d.Spec.Template.Spec.Containers[0].Env = env
	d.Spec.Template.Spec.Containers[0].Args = []string{"--password=" + planted}
	crash(pods[0], 1, "Error")
	pods[0].Status.ContainerStatuses[0].LastTerminationState.Terminated.Message = "password is " + planted
	scrubTemplate(&d.Spec.Template)
	scrubStatus(&pods[0].Status)
	if text := fmt.Sprintf("%+v", d); strings.Contains(text, planted) {
		t.Errorf("the snapshot has the value: %s", text)
	}
	f := one(t, s, "env-secret", sevWarning)
	if want := "container app: DB_PASSWORD, DATABASE_URL"; f.Objects[0].Note != want {
		t.Errorf("got %q, want %q", f.Objects[0].Note, want)
	}
	for _, pack := range packOrder {
		if b, _ := json.Marshal(runChecks(s, pack, testOptions())); strings.Contains(string(b), planted) {
			t.Errorf("%s shows the value", pack)
		}
	}
}

func TestClusterAdmin(t *testing.T) {
	s := emptySnapshot()
	bind := func(name string, subjects ...rbacv1.Subject) rbacv1.ClusterRoleBinding {
		return rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name}, RoleRef: rbacv1.RoleRef{Kind: "ClusterRole", Name: "cluster-admin"}, Subjects: subjects}
	}
	view := bind("view", rbacv1.Subject{Kind: "User", Name: "eve"})
	view.RoleRef.Name = "view"
	s.clusterBindings = []rbacv1.ClusterRoleBinding{
		view,
		bind("cluster-admin", rbacv1.Subject{Kind: "Group", Name: "system:masters"}),
		bind("kubeadm:cluster-admins", rbacv1.Subject{Kind: "Group", Name: "kubeadm:cluster-admins"}),
		bind("addon", rbacv1.Subject{Kind: "ServiceAccount", Namespace: "kube-system", Name: "addon"}),
	}
	none(t, s, "cluster-admin")
	s.clusterBindings = append(s.clusterBindings, bind("ci", rbacv1.Subject{Kind: "ServiceAccount", Namespace: "tools", Name: "ci"}))
	f := one(t, s, "cluster-admin", sevWarning)
	contains(t, "evidence", strings.Join(f.Evidence, "\n"), "No pod uses the ServiceAccount tools/ci")
	s.clusterBindings = []rbacv1.ClusterRoleBinding{bind("oops", rbacv1.Subject{Kind: "Group", Name: "system:unauthenticated"})}
	contains(t, "title", one(t, s, "cluster-admin", sevCritical).Title, "Everyone")
}

func TestWildcardRoles(t *testing.T) {
	s := emptySnapshot()
	all := []rbacv1.PolicyRule{{APIGroups: []string{"*"}, Verbs: []string{"*"}, Resources: []string{"*"}}}
	s.clusterRoles = []rbacv1.ClusterRole{
		{ObjectMeta: metav1.ObjectMeta{Name: "cluster-admin", Labels: map[string]string{"kubernetes.io/bootstrapping": "rbac-defaults"}}, Rules: all},
		{ObjectMeta: metav1.ObjectMeta{Name: "operator"}, Rules: all},
		{ObjectMeta: metav1.ObjectMeta{Name: "not-used"}, Rules: all},
		{ObjectMeta: metav1.ObjectMeta{Name: "reader"}, Rules: []rbacv1.PolicyRule{{Verbs: []string{"get"}, Resources: []string{"*"}}}},
	}
	for _, name := range []string{"cluster-admin", "operator", "reader"} {
		s.clusterBindings = append(s.clusterBindings, rbacv1.ClusterRoleBinding{RoleRef: rbacv1.RoleRef{Kind: "ClusterRole", Name: name}, Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Namespace: "ops", Name: "operator"}}})
	}
	f := one(t, s, "wildcard-role", sevInfo)
	if f.Count != 1 || f.Objects[0].Name != "operator" {
		t.Errorf("got %+v", f.Objects)
	}
	contains(t, "evidence", f.Evidence[0], "ServiceAccount ops/operator")
}

func TestNetworkPoliciesAndExposedServices(t *testing.T) {
	s := emptySnapshot()
	s.addDeployment("shop", "web", 1)
	s.addDeployment("tools", "x", 1)
	s.addDeployment("kube-system", "dns", 1)
	s.networkPolicies = []networkingv1.NetworkPolicy{{ObjectMeta: meta("tools", "p", time.Hour)}}
	if f := one(t, s, "no-network-policy", sevInfo); f.Count != 1 || f.Objects[0].Name != "shop" {
		t.Errorf("got %+v", f.Objects)
	}
	s.otherPolicies = map[string]bool{"shop": true} // Cilium or Calico
	none(t, s, "no-network-policy")

	lb := service("shop", "lb", "web")
	lb.Spec.Type = corev1.ServiceTypeLoadBalancer
	limited, internal := *lb.DeepCopy(), *lb.DeepCopy()
	limited.Spec.LoadBalancerSourceRanges = []string{"10.0.0.0/8"}
	internal.Annotations = map[string]string{"service.beta.kubernetes.io/aws-load-balancer-internal": "true"}
	s.services = []corev1.Service{limited, internal, service("shop", "web", "web")}
	none(t, s, "exposed-service")
	np := service("shop", "np", "web")
	np.Spec.Type, np.Spec.Ports[0].NodePort = corev1.ServiceTypeNodePort, 30080
	s.services = append(s.services, np, lb)
	if f := one(t, s, "exposed-service", sevInfo); f.Count != 2 || f.Objects[0].Note != "load balancer, port 80" || f.Objects[1].Note != "node port 30080" {
		t.Errorf("got %+v", f.Objects)
	}
}

func TestResourceSettings(t *testing.T) {
	s := emptySnapshot()
	d, pods := s.addDeployment("shop", "api", 1)
	bare := corev1.ResourceRequirements{}
	d.Spec.Template.Spec.Containers[0].Resources = bare
	// A LimitRange gave the pod its limits.
	none(t, s, "no-memory-limit", "no-requests")
	pods[0].Spec.Containers[0].Resources = bare
	f := one(t, s, "no-memory-limit", sevInfo)
	if f.Fixes[0].Lang != "yaml" {
		t.Errorf("without metrics, want an example: %+v", f.Fixes)
	}
	s.podUsage = map[string]map[string]usage{"shop/" + pods[0].Name: {"app": {cpu: 0.033, mem: 100 * mib}}}
	contains(t, "fix", allFixes(one(t, s, "no-memory-limit", sevInfo)), "set resources deployment/api -c app --limits=memory=208Mi")
	f = one(t, s, "no-requests", sevInfo)
	contains(t, "fix", allFixes(f), "--requests=cpu=50m,memory=128Mi")
	if f.Objects[0].Note != "container app: cpu and memory" {
		t.Errorf("got note %q", f.Objects[0].Note)
	}
}

func TestReadinessProbesAndReplicas(t *testing.T) {
	s := emptySnapshot()
	d, _ := s.addDeployment("shop", "api", 1)
	d.Spec.Template.Spec.Containers[0].ReadinessProbe = nil
	none(t, s, "no-probes", "single-replica") // no Service sends traffic to it
	s.services = []corev1.Service{service("shop", "api", "api")}
	contains(t, "fix", allFixes(one(t, s, "no-probes", sevInfo)), "port: 8080")
	contains(t, "fix", allFixes(one(t, s, "single-replica", sevInfo)), "scale deployment/api --replicas=2")
	d.Spec.Replicas = ptr(int32(2))
	none(t, s, "single-replica")
}

func TestNodeCapacity(t *testing.T) {
	s := emptySnapshot()
	s.addNode("n1", "4", "8Gi")
	s.addNode("n2", "4", "8Gi")
	_, pods := s.addDeployment("shop", "api", 1)
	none(t, s, "node-full", "no-spare-node")
	pods[0].Spec.Containers[0].Resources.Requests = resources("memory", "7600Mi")
	f := one(t, s, "node-full", sevWarning)
	if f.Title != "1 of 2 nodes is almost full" || f.Objects[0].Note != "memory 92 %" {
		t.Errorf("got %q %+v", f.Title, f.Objects)
	}
	none(t, s, "no-spare-node") // n2 is empty
	_, more := s.addDeployment("shop", "web", 1)
	more[0].Spec.NodeName = "n2"
	more[0].Spec.Containers[0].Resources.Requests = resources("memory", "2Gi")
	contains(t, "evidence", one(t, s, "no-spare-node", sevWarning).Evidence[0], "the other nodes have 6Gi free")
	// The pods of a DaemonSet do not move.
	pods[0].OwnerReferences[0].Kind = "DaemonSet"
	none(t, s, "no-spare-node")
	// A cluster with one node for pods has no spare node by design.
	pods[0].OwnerReferences[0].Kind = "ReplicaSet"
	s.nodes[1].Spec.Taints = []corev1.Taint{{Key: "x", Effect: corev1.TaintEffectNoSchedule}}
	none(t, s, "no-spare-node")
}

func TestLiveUse(t *testing.T) {
	s := emptySnapshot()
	d, pods := s.addDeployment("shop", "api", 2)
	use := func(cpu, mem float64) {
		s.podUsage = map[string]map[string]usage{}
		for _, p := range pods {
			s.podUsage[p.Namespace+"/"+p.Name] = map[string]usage{"app": {cpu, mem}}
		}
	}
	use(0.05, 100*mib)
	none(t, s, "near-memory-limit", "cpu-at-limit", "over-requested")
	use(0.05, 120*mib)
	f := one(t, s, "near-memory-limit", sevWarning)
	contains(t, "detail", f.Detail, "120Mi of 128Mi")
	contains(t, "fix", allFixes(f), "memory=256Mi")

	big := corev1.ResourceRequirements{Requests: resources("cpu", "2", "memory", "4Gi"), Limits: resources("cpu", "2", "memory", "4Gi")}
	d.Spec.Template.Spec.Containers[0].Resources = big
	for _, p := range pods {
		p.Spec.Containers[0].Resources = big
	}
	use(1.95, 3*gib)
	one(t, s, "cpu-at-limit", sevInfo)
	none(t, s, "over-requested")
	use(0.1, 200*mib)
	f = one(t, s, "over-requested", sevInfo)
	if want := "uses 200m of 4 CPU, uses 400Mi of 8Gi memory"; f.Objects[0].Note != want {
		t.Errorf("got %q, want %q", f.Objects[0].Note, want)
	}
	contains(t, "fix", allFixes(f), "--requests=cpu=200m,memory=400Mi")
}

func TestAutoscalersAndQuotas(t *testing.T) {
	s := emptySnapshot()
	h := autoscalingv2.HorizontalPodAutoscaler{ObjectMeta: meta("shop", "web", time.Hour)}
	h.Spec = autoscalingv2.HorizontalPodAutoscalerSpec{MinReplicas: ptr(int32(2)), MaxReplicas: 10, ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{APIVersion: "apps/v1", Kind: "Deployment", Name: "web"}}
	h.Status = autoscalingv2.HorizontalPodAutoscalerStatus{CurrentReplicas: 10, Conditions: []autoscalingv2.HorizontalPodAutoscalerCondition{{Type: "ScalingLimited", Status: corev1.ConditionTrue, Reason: "TooManyReplicas"}}}
	s.autoscalers = []autoscalingv2.HorizontalPodAutoscaler{h}
	contains(t, "fix", allFixes(one(t, s, "hpa-at-max", sevWarning)), `'{"spec":{"maxReplicas":15}}'`)
	s.autoscalers[0].Status.Conditions[0].Status = corev1.ConditionFalse // 10 pods are enough
	none(t, s, "hpa-at-max")

	q := corev1.ResourceQuota{ObjectMeta: meta("shop", "compute", time.Hour)}
	q.Status = corev1.ResourceQuotaStatus{Hard: resources("requests.cpu", "4", "pods", "100", "services.nodeports", "0"), Used: resources("requests.cpu", "3800m", "pods", "10", "services.nodeports", "0")}
	s.quotas = []corev1.ResourceQuota{q}
	f := one(t, s, "quota-near-limit", sevWarning)
	if len(f.Evidence) != 1 || f.Evidence[0] != "requests.cpu: 3800m of 4 (95 %)" {
		t.Errorf("got %q", f.Evidence)
	}
}

func TestVersionSupport(t *testing.T) {
	for _, c := range []struct{ version, now, severity string }{
		{"v1.26.4", "2026-12-23", sevWarning}, // older than the table
		{"v1.34.2", "2026-12-23", sevWarning},
		{"v1.34.2-eks-1234", "2026-10-27", sevInfo}, // the last day
		{"v1.34.2-gke.100", "2026-10-01", sevInfo},
		{"v1.34.2", "2026-08-01", ""},
		{"v1.39.0", "2026-12-23", ""}, // newer than the table
	} {
		s := emptySnapshot()
		s.version = c.version
		o := testOptions()
		o.Now, _ = time.Parse(time.DateOnly, c.now)
		got := ""
		for _, f := range runChecks(s, packUpgrade, o).Findings {
			if f.Check == "version-support" {
				got = f.Severity
			}
		}
		if got != c.severity {
			t.Errorf("%s at %s: got %q, want %q", c.version, c.now, got, c.severity)
		}
	}
}

func TestVersionSkew(t *testing.T) {
	for kubelet, want := range map[string]string{"v1.37.4": "", "v1.36.0": sevInfo, "v1.34.0": sevWarning, "v1.33.0": sevCritical, "v1.38.0": sevCritical} {
		s := emptySnapshot()
		s.addNode("n1", "4", "8Gi")
		s.addNode("n2", "4", "8Gi").Status.NodeInfo.KubeletVersion = kubelet
		if want == "" {
			none(t, s, "version-skew")
		} else {
			one(t, s, "version-skew", want)
		}
	}
}

func TestUpgradeBlockers(t *testing.T) {
	s := emptySnapshot()
	s.deprecated = []deprecatedAPI{{"policy", "v1beta1", "podsecuritypolicies", "", "1.25"}, {"policy", "v1beta1", "podsecuritypolicies", "status", "1.25"}}
	contains(t, "title", one(t, s, "removed-apis", sevWarning).Title, "policy/v1beta1 podsecuritypolicies")

	b := policyv1.PodDisruptionBudget{ObjectMeta: meta("shop", "web", time.Hour), Status: policyv1.PodDisruptionBudgetStatus{ExpectedPods: 2, DesiredHealthy: 2, CurrentHealthy: 2}}
	s.budgets = []policyv1.PodDisruptionBudget{b}
	f := one(t, s, "pdb-blocks-drain", sevWarning)
	contains(t, "fix", allFixes(f), "maxUnavailable")
	s.budgets[0].Status.DesiredHealthy, s.budgets[0].Status.CurrentHealthy = 1, 1
	g := one(t, s, "pdb-blocks-drain", sevWarning)
	contains(t, "detail", g.Detail, "not healthy")
	if g.ID != f.ID || strings.Contains(allFixes(g), "patch") {
		t.Errorf("got %+v", g)
	}
	s.budgets[0].Status = policyv1.PodDisruptionBudgetStatus{} // no pods
	none(t, s, "pdb-blocks-drain")
}

func TestSkippedChecks(t *testing.T) {
	s := emptySnapshot()
	for _, src := range []string{srcServices, srcPodMetrics} {
		delete(s.read, src)
	}
	s.failed[srcServices] = "Your user cannot list the services of the whole cluster."
	res := runChecks(s, packOps, testOptions())
	var ids []string
	for _, sk := range res.Skipped {
		ids = append(ids, sk.Check)
		if sk.Reason != s.failed[srcServices] || sk.Title == "" {
			t.Errorf("got %+v", sk)
		}
		if slices.Contains(res.Done, sk.Check) {
			t.Errorf("%s is skipped and done", sk.Check)
		}
	}
	if want := []string{"service-no-endpoints", "webhook-down"}; !slices.Equal(ids, want) {
		t.Errorf("skipped %v, want %v", ids, want)
	}
	res = runChecks(s, packCapacity, testOptions())
	if len(res.Skipped) != 4 || slices.Contains(res.Done, "over-requested") || !slices.Contains(res.Done, "hpa-at-max") {
		t.Errorf("skipped %+v, done %v", res.Skipped, res.Done)
	}
	if res := runChecks(s, "unknown", testOptions()); len(res.Findings)+len(res.Done)+len(res.Skipped) != 0 {
		t.Errorf("got %+v for an unknown pack", res)
	}
}

func TestLongListsAreCut(t *testing.T) {
	s := emptySnapshot()
	for i := range 60 {
		d, _ := s.addDeployment("shop", fmt.Sprintf("app-%02d", i), 1)
		d.Spec.Template.Spec.Containers[0].Image = "app"
	}
	f := one(t, s, "image-latest", sevInfo)
	if f.Count != 60 || len(f.Objects) != maxFindingObjects {
		t.Errorf("got %d objects and the count %d", len(f.Objects), f.Count)
	}
}

func TestCustomOwners(t *testing.T) {
	s := emptySnapshot()
	s.kindKeys["argoproj.io/Rollout"] = "rollouts.argoproj.io"
	_, pods := s.addDeployment("shop", "api", 1)
	s.deployments = nil
	s.replicaSets[0].owner = &metav1.OwnerReference{APIVersion: "argoproj.io/v1alpha1", Kind: "Rollout", Name: "api"}
	crash(pods[0], 137, "OOMKilled")
	f := one(t, s, "pod-oom", sevCritical)
	if f.Objects[0].Key != "rollouts.argoproj.io" || f.Title != "Rollout shop/api runs out of memory" {
		t.Errorf("got %q %+v", f.Title, f.Objects)
	}
	if strings.Contains(allFixes(f), "set resources") {
		t.Error("kubectl cannot set the resources of a custom kind")
	}
	// A static pod belongs to its node, but the pod is what a person finds.
	pods[0].OwnerReferences = []metav1.OwnerReference{{APIVersion: "v1", Kind: "Node", Name: "n1", Controller: ptr(true)}}
	if f := one(t, s, "pod-oom", sevCritical); f.Objects[0].Kind != "Pod" || f.Count != 1 {
		t.Errorf("got %+v", f.Objects)
	}
}

func TestPodRequests(t *testing.T) {
	c := func(cpu string, always bool) corev1.Container {
		x := corev1.Container{Resources: corev1.ResourceRequirements{Requests: resources("cpu", cpu)}}
		if always {
			x.RestartPolicy = ptr(corev1.ContainerRestartPolicyAlways)
		}
		return x
	}
	for _, x := range []struct {
		init, main []corev1.Container
		want       float64
	}{
		{nil, []corev1.Container{c("1", false), c("500m", false)}, 1.5},
		{[]corev1.Container{c("2", false)}, []corev1.Container{c("1", false)}, 2},                    // the init container is larger
		{[]corev1.Container{c("500m", true)}, []corev1.Container{c("1", false)}, 1.5},                // a sidecar runs all the time
		{[]corev1.Container{c("500m", true), c("2", false)}, []corev1.Container{c("1", false)}, 2.5}, // together with the sidecar
	} {
		if got := podRequests(&corev1.PodSpec{InitContainers: x.init, Containers: x.main}).cpu; got != x.want {
			t.Errorf("got %v, want %v", got, x.want)
		}
	}
	spec := corev1.PodSpec{Containers: []corev1.Container{c("1", false)}, Resources: &corev1.ResourceRequirements{Requests: resources("cpu", "3")}, Overhead: resources("cpu", "250m")}
	if got := podRequests(&spec).cpu; got != 3.25 {
		t.Errorf("got %v for a pod with its own requests", got)
	}
}

// brokenCluster has at least one problem for almost all checks.
func brokenCluster() *snapshot {
	s := emptySnapshot()
	s.addNode("n1", "4", "8Gi")
	s.addNode("n2", "4", "8Gi").Status.NodeInfo.KubeletVersion = "v1.30.0"
	for i, name := range []string{"crash", "oom", "pull", "config", "big"} {
		d, pods := s.addDeployment("shop", name, 2)
		d.Spec.Template.Spec.Containers[0] = corev1.Container{Name: "app", Image: "app", Env: []corev1.EnvVar{{Name: "TOKEN", Value: envLiteral}}}
		d.Status.ReadyReplicas = 0
		for _, p := range pods {
			switch i {
			case 0:
				crash(p, 1, "Error")
			case 1:
				crash(p, 137, "OOMKilled")
			case 2:
				waiting(p, "ImagePullBackOff", "not found")
			case 3:
				waiting(p, "CreateContainerConfigError", "no secret")
			case 4:
				pending(p, time.Hour, "Unschedulable", "0/2 nodes are available: 2 Insufficient cpu.")
			}
			s.events = append(s.events, warningEvent{kind: "Pod", namespace: "shop", name: p.Name, reason: "Strange", message: p.Name, count: 20, last: testNow.Add(-time.Minute)})
		}
		s.services = append(s.services, service("shop", name, name))
	}
	s.jobs = []batchv1.Job{finishedJob("j1", "night", time.Hour, true), finishedJob("j2", "", time.Hour, true)}
	s.certs = []tlsCert{{namespace: "shop", name: "b", subject: "b"}, {namespace: "shop", name: "a", subject: "a"}, {namespace: "shop", name: "c", subject: "c"}}
	s.apiServices = []apiService{{name: "v1.a", service: "a"}, {name: "v1.b", service: "b"}, {name: "v1.c", service: "c"}}
	s.validating = []webhook{{config: "v", service: "x"}, {config: "v", service: "y"}}
	s.claims = []corev1.PersistentVolumeClaim{claim("shop", "b", "x", time.Hour), claim("shop", "a", "x", time.Hour)}
	s.namespaces = []corev1.Namespace{{ObjectMeta: meta("", "shop", time.Hour)}}
	return s
}

func TestResultIsStable(t *testing.T) {
	s := brokenCluster()
	ids := map[string]bool{}
	for _, pack := range packOrder {
		first := runChecks(s, pack, testOptions())
		for range 20 {
			again := runChecks(s, pack, testOptions())
			first.Unknown, again.Unknown = nil, nil // two functions are never equal
			if !reflect.DeepEqual(first, again) {
				t.Fatalf("%s: the same input gives another result", pack)
			}
		}
		for i, f := range first.Findings {
			if ids[f.ID] {
				t.Errorf("two findings have the ID %s", f.ID)
			}
			ids[f.ID] = true
			if i > 0 && sevRank(f.Severity) > sevRank(first.Findings[i-1].Severity) {
				t.Errorf("%s: %s comes after a less important finding", pack, f.Title)
			}
		}
	}
	if len(ids) < 25 {
		t.Errorf("only %d findings", len(ids))
	}
}

func TestTextsAreComplete(t *testing.T) {
	s := brokenCluster()
	o := testOptions()
	o.Context = "it's a 'test' $HOME"
	for _, pack := range packOrder {
		for _, f := range runChecks(s, pack, o).Findings {
			if f.Title == "" || f.Detail == "" || f.Check == "" || f.Pack != pack || f.Objects == nil || !strings.HasPrefix(f.ID, f.Check+"-") {
				t.Errorf("not complete: %+v", f)
			}
			b, _ := json.Marshal(f)
			if strings.ContainsAny(string(b), "\u2014") || strings.Contains(string(b), "%!") {
				t.Errorf("a text is not good: %s", b)
			}
			for _, r := range f.Objects {
				if r.Key == "" || r.Name == "" {
					t.Errorf("%s: an object has no key: %+v", f.Check, r)
				}
			}
			for _, x := range f.Fixes {
				if x.Lang == "sh" && !strings.HasPrefix(x.Text, `kubectl --context 'it'\''s a '\''test'\'' $HOME' `) {
					t.Errorf("%s: the command has not the right context: %s", f.Check, x.Text)
				}
				if x.Changes && x.Note == "" {
					t.Errorf("%s: a change has no note: %s", f.Check, x.Text)
				}
			}
		}
	}
}

// Real shells must read each argument as it is.
func TestShellQuote(t *testing.T) {
	words := []string{
		"simple", "arn:aws:eks:eu-west-1:123:cluster/prod", "user@host", "a b", "it's", `"double"`, "$HOME", "`id`", "a;b", "a&b", "*", "~", "=ls", "!x", "", "a\nb", `back\slash`, "#c", "{a,b}", "-n", "(x)", "a=b", "é",
	}
	if got := shellQuote("arn:aws:eks:eu-west-1:123:cluster/prod"); strings.Contains(got, "'") {
		t.Errorf("got quotes that are not necessary: %s", got)
	}
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = shellQuote(w)
	}
	for _, sh := range []string{"sh", "bash", "zsh"} {
		path, err := exec.LookPath(sh)
		if err != nil {
			continue
		}
		cmd := exec.Command(path, "-c", "printf '%s\\0' "+strings.Join(quoted, " "))
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v", sh, err)
		}
		if got := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"); !slices.Equal(got, words) {
			t.Errorf("%s: got %q", sh, got)
		}
	}
}

func TestQuantities(t *testing.T) {
	for got, want := range map[string]string{
		memQuantity(48 * mib): "48Mi", memQuantity(2 * gib): "2Gi", memQuantity(1.5 * gib): "1536Mi", memQuantity(mib + 1): "2Mi",
		cpuQuantity(0.2): "200m", cpuQuantity(1.5): "1500m",
		memText(1.5 * gib): "1.5Gi", memText(900 * gib): "900Gi", memText(500): "500", cpuText(0.25): "250m", cpuText(3): "3",
		yamlText("shop"): "shop", yamlText("123"): `"123"`, yamlText("true"): `"true"`, yamlText("a: b"): `"a: b"`,
	} {
		if got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestStats(t *testing.T) {
	s := emptySnapshot()
	s.addNode("n1", "4", "8Gi")
	s.addNode("n2", "4", "8Gi").Status.Conditions[0].Status = corev1.ConditionUnknown
	s.addDeployment("shop", "web", 2)
	d, pods := s.addDeployment("shop", "api", 1)
	d.Status.ReadyReplicas = 0
	pending(pods[0], time.Hour, "Unschedulable", "") // reserves nothing
	s.pods = append(s.pods, corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodFailed}})
	s.nodeUsage = map[string]usage{"n1": {1, gib}, "n2": {0.5, gib}}
	want := ClusterStats{
		Version: "v1.37.0", Nodes: 2, NodesReady: 1, Pods: 3, PodsReady: 2, Workloads: 2, WorkloadsReady: 1,
		CPUAllocatable: 8, CPURequests: 0.2, CPUUsage: 1.5, MemAllocatable: 16 * gib, MemRequests: 128 * mib, MemUsage: 2 * gib, MetricsAvailable: true,
	}
	if got := s.stats(); got != want {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}
