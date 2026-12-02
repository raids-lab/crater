package reclaim

import (
	"slices"
	"testing"
	"time"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kubefake "k8s.io/client-go/kubernetes/fake"

	"github.com/raids-lab/crater/dao/model"
)

func TestRecoverTemporaryUsesAfterContainerRestart(t *testing.T) {
	start := time.Unix(100, 0)
	restart := start.Add(time.Minute)
	pod := &v1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "storage", Name: "webdav-1", UID: "webdav-pod"},
		Status: v1.PodStatus{ContainerStatuses: []v1.ContainerStatus{{
			Name: "webdav",
			State: v1.ContainerState{
				Running: &v1.ContainerStateRunning{StartedAt: metav1.NewTime(restart)},
			},
			LastTerminationState: v1.ContainerState{
				Terminated: &v1.ContainerStateTerminated{
					ContainerID: "containerd://old",
					StartedAt:   metav1.NewTime(start),
					FinishedAt:  metav1.NewTime(restart),
				},
			},
		}}},
	}
	owner := &model.DataReclaimRequestOwner{
		Namespace: pod.Namespace, Pod: pod.Name, PodUID: string(pod.UID), Container: "webdav",
	}
	dead := model.DataReclaimReference{ID: "old", StorageKey: testSharedStorage, RequestOwner: owner, CreatedAt: start.Add(time.Second)}
	active := dead
	active.ID = "active"
	active.CreatedAt = restart
	unknown := dead
	unknown.ID = "unknown"
	unknown.RequestOwner = &model.DataReclaimRequestOwner{
		Namespace: owner.Namespace, Pod: owner.Pod, PodUID: "another-pod-uid", Container: owner.Container,
	}
	noPod := unknown
	noPod.ID = "missing-pod"
	noPod.RequestOwner = &model.DataReclaimRequestOwner{
		Namespace: owner.Namespace, Pod: "missing-pod", PodUID: "missing-pod-uid", Container: owner.Container,
	}
	legacy := dead
	legacy.ID = "legacy"
	legacy.RequestOwner = nil
	workload := dead
	workload.ID = "workload"
	workload.Kind = volcanoJobKind
	foreign := dead
	foreign.ID = "foreign-storage"
	foreign.StorageKey = "other-storage"

	client := kubefake.NewSimpleClientset(pod)
	service := NewService(client, nil)
	rows := make([]model.Dataset, 2)
	rows[0].ID = 41
	rows[1].ID = 42
	setReclaimInfo(&rows[0], &model.DataReclaimInfo{Uses: []model.DataReclaimReference{
		dead, active, unknown, legacy, workload, foreign, noPod,
	}})
	setReclaimInfo(&rows[1], &model.DataReclaimInfo{Uses: []model.DataReclaimReference{active, unknown}})

	rowIDs, released := service.exitedTemporaryUses(t.Context(), testSharedStorage, rows)
	if !slices.Equal(rowIDs, []uint{rows[0].ID}) {
		t.Fatalf("recovered rows = %v, want only %d", rowIDs, rows[0].ID)
	}
	if _, ok := released[dead.ID]; !ok || len(released) != 1 {
		t.Fatalf("released registrations = %v, want only %s", released, dead.ID)
	}
	if len(client.Actions()) != 2 {
		t.Fatalf("queried Pods %d times, want once per Pod name", len(client.Actions()))
	}
}
