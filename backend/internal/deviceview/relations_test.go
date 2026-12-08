package deviceview

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/util"
	"gorm.io/datatypes"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
)

func sampleNode() Node {
	return Node{Node: "node-a", CollectedAt: time.Now(), Sources: map[string]Source{}, Devices: []Device{{ID: "physical-uuid", Health: "no_fault_reported", Presence: "present", Evidence: []Metric{{Name: "health", Labels: map[string]string{"pod": "private-pod"}}}}}, Bindings: []Binding{{Source: "kubelet", Kind: "device-binding", Layer: 4, Crater: true, Namespace: "private-ns", Pod: "private-pod", DeviceIDs: []string{"physical-uuid"}, Job: &Job{JobName: "private-job", UserName: "private-user", UserID: 7, AccountID: 2}}}}
}

func TestNestedOwnershipCountsOnceAndExternalAccessOverlaps(t *testing.T) {
	n := sampleNode()
	n.Bindings = append(n.Bindings, Binding{Source: "process", Kind: "device-open", Layer: 4, Crater: true, DeviceIDs: []string{"physical-uuid"}})
	assemble(&n, time.Now())
	if n.Summary.Kubernetes != 1 || n.Summary.Crater != 1 || n.Summary.Overlap != 0 {
		t.Fatalf("nested owner counted twice: %+v", n.Summary)
	}
	n.Bindings = append(n.Bindings, Binding{Source: "docker", Kind: "device-binding", Layer: 3, DeviceIDs: []string{"physical-uuid"}})
	assemble(&n, time.Now())
	if n.Summary.Overlap != 1 || n.Summary.Docker != 1 {
		t.Fatalf("external access not detected: %+v", n.Summary)
	}
}

func TestMonitoringProcessDoesNotCreateKubernetesAllocation(t *testing.T) {
	n := sampleNode()
	n.Bindings = []Binding{{Source: "process", Kind: "device-open", Layer: 4, DeviceIDs: []string{"physical-uuid"}}}
	assemble(&n, time.Now())
	if n.Summary.Kubernetes != 0 || len(n.Devices[0].Bindings) != 1 {
		t.Fatalf("monitoring access confused with allocation: %+v", n)
	}
}

func TestPublicViewKeepsCountsAndHidesOtherOwners(t *testing.T) {
	n := sampleNode()
	assemble(&n, time.Now())
	s := &Service{view: &View{Nodes: []Node{n}}}
	v, err := s.View(util.JWTMessage{UserID: 8, AccountID: 3, RolePlatform: model.RoleUser}, "")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(v)
	if strings.Contains(string(b), "private-") {
		t.Fatalf("private identity exposed: %s", b)
	}
	if v.Summary.Crater != 1 || v.Summary.Kubernetes != 1 {
		t.Fatalf("redaction changed counts: %+v", v.Summary)
	}
	if s.view.Nodes[0].Bindings[0].Job == nil {
		t.Fatal("redaction mutated shared cache")
	}
	owner, _ := s.View(util.JWTMessage{UserID: 7, RolePlatform: model.RoleUser}, "")
	if owner.Nodes[0].Devices[0].Bindings[0].Job == nil {
		t.Fatal("owner cannot see own job")
	}
}

func TestPodUIDAndSnapshotLifetimeControlJobJoin(t *testing.T) {
	yes := true
	n := sampleNode()
	n.Bindings[0].Layer = 0
	n.Bindings[0].Job = nil
	p := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "private-pod", Namespace: "private-ns", UID: "pod-uid", CreationTimestamp: metav1.NewTime(n.CollectedAt.Add(-time.Hour)), OwnerReferences: []metav1.OwnerReference{{APIVersion: "batch.volcano.sh/v1alpha1", Kind: "Job", Name: "job-a", UID: "job-uid", Controller: &yes}}}, Spec: corev1.PodSpec{NodeName: "node-a"}}
	j := model.Job{JobName: "job-a", Attributes: datatypes.NewJSONType(&batch.Job{ObjectMeta: metav1.ObjectMeta{UID: "job-uid", Namespace: "private-ns"}})}
	enrich(&n, []corev1.Pod{p}, map[string]model.Job{"job-a": j})
	if n.Bindings[0].Job == nil || n.Bindings[0].PodUID != "pod-uid" {
		t.Fatal("verified owner join failed")
	}
	n.Bindings[0].PodUID = ""
	p.CreationTimestamp = metav1.NewTime(n.CollectedAt.Add(time.Minute))
	enrich(&n, []corev1.Pod{p}, map[string]model.Job{"job-a": j})
	if n.Bindings[0].Job != nil {
		t.Fatal("old snapshot joined to recreated Pod")
	}
	p.CreationTimestamp = metav1.NewTime(n.CollectedAt.Add(-time.Hour))
	p.OwnerReferences[0].UID = "new-job-uid"
	enrich(&n, []corev1.Pod{p}, map[string]model.Job{"job-a": j})
	if n.Bindings[0].Job != nil {
		t.Fatal("different controller UID joined to historical job")
	}
}

func TestStaleSnapshotRetainsDevicesAndCountsUnknown(t *testing.T) {
	n := sampleNode()
	n.CollectedAt = time.Now().Add(-3 * time.Minute)
	assemble(&n, time.Now())
	if !n.Stale || n.Summary.Devices != 1 || n.Summary.Unknown != 1 {
		t.Fatalf("stale snapshot lost identity: %+v", n)
	}
}

func TestPodmanBindingsAndProcessesCountOnceAndKeepRuntimeIdentity(t *testing.T) {
	n := sampleNode()
	n.Bindings = []Binding{
		{Source: "podman", ContainerID: "same-id", Container: "podman-gpu", Kind: "device-binding", DeviceIDs: []string{"physical-uuid"}},
		{Source: "process", Scope: "podman", ContainerID: "same-id", Kind: "device-open", DeviceIDs: []string{"physical-uuid"}},
	}
	enrich(&n, nil, nil)
	assemble(&n, time.Now())
	if n.Summary.Podman != 1 || n.Summary.Docker != 0 || n.Summary.Host != 0 || n.Summary.Overlap != 0 || n.Bindings[1].Container != "podman-gpu" {
		t.Fatalf("incorrect Podman process/count association: %+v", n)
	}
	n.Bindings = append(n.Bindings, Binding{Source: "docker", ContainerID: "same-id", Container: "docker-gpu", Kind: "device-binding", DeviceIDs: []string{"physical-uuid"}})
	enrich(&n, nil, nil)
	assemble(&n, time.Now())
	if n.Summary.Podman != 1 || n.Summary.Docker != 1 || n.Summary.Overlap != 1 || n.Bindings[1].Container != "podman-gpu" {
		t.Fatalf("runtime identities or overlap conflated: %+v", n)
	}
}
