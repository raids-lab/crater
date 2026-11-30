package reclaim

import (
	"context"
	"slices"
	"testing"
	"time"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/pkg/config"
)

func configureSnapshotTest(t *testing.T) {
	t.Helper()
	previous := settings.Load()
	var cfg config.Config
	cfg.Storage.Prefix.Public = testSharedStorage
	cfg.Storage.Reclaim.StorageKey = "reclaim-test"
	Configure(&cfg)
	t.Cleanup(func() { Configure(previous) })
}

const testSharedStorage = "shared"

func TestSnapshotQueriesOnlyVolcanoJobs(t *testing.T) {
	resource := schema.GroupVersionResource{Group: "batch.volcano.sh", Version: "v1alpha1", Resource: "jobs"}
	job := func(name, phase, source string) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": resource.GroupVersion().String(), "kind": "Job",
			"metadata": map[string]any{"name": name, "namespace": "jobs"},
			"status":   map[string]any{"state": map[string]any{"phase": phase}},
			"spec": map[string]any{"tasks": []any{map[string]any{"template": map[string]any{
				"spec": map[string]any{
					"volumes": []any{map[string]any{"name": "data", "persistentVolumeClaim": map[string]any{"claimName": "main"}}},
					"containers": []any{map[string]any{"name": "main", "volumeMounts": []any{
						map[string]any{"name": "data", "mountPath": "/data", "subPath": source},
					}}},
				},
			}}}},
		}}
	}
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{resource: "JobList"},
		job("parent", "Running", "shared/Models/Qwen"),
		job("child", "Pending", "shared/Models/Qwen/A"),
		job("finished", "Completed", "shared/Models/Other/B"),
	)
	result := &snapshot{}
	if err := result.scanVolcanoJobs(context.Background(), client, map[string]claimProjection{
		"jobs/main": {storageRoot: "ceph/crater", claimRoot: "ceph/crater"},
	}); err != nil {
		t.Fatal(err)
	}
	if !result.paths.overlaps("shared/Models/Qwen/A") || result.paths.overlaps("shared/Models/Other/B") ||
		len(result.mounts) != 2 || !slices.Equal(result.paths.roots(""), []string{"shared/Models/Qwen"}) {
		t.Fatalf("unexpected Volcano-only protection: %+v", result.mounts)
	}
	actions := client.Actions()
	if len(actions) != 1 || actions[0].GetVerb() != "list" || actions[0].GetResource() != resource {
		t.Fatalf("queried resources outside Volcano Jobs: %+v", actions)
	}
}

func TestSnapshotProtectsTerminatingVolcanoPodAfterJobDeletion(t *testing.T) {
	newPod := func(name string, jobController bool, deleting bool) *v1.Pod {
		pod := &v1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name: name, Namespace: "jobs",
				Labels: map[string]string{volcanoJobNameLabel: "old-job"},
				OwnerReferences: []metav1.OwnerReference{{
					APIVersion: volcanoJobResource.GroupVersion().String(),
					Kind:       "Job", Name: "old-job", Controller: &jobController,
				}},
			},
			Spec: v1.PodSpec{
				Volumes: []v1.Volume{{
					Name:         "data",
					VolumeSource: v1.VolumeSource{PersistentVolumeClaim: &v1.PersistentVolumeClaimVolumeSource{ClaimName: "main"}},
				}},
				Containers: []v1.Container{{
					Name:         "main",
					VolumeMounts: []v1.VolumeMount{{Name: "data", MountPath: "/data", SubPath: "shared/Models/Test/" + name}},
				}},
			},
			Status: v1.PodStatus{Phase: v1.PodFailed},
		}
		if deleting {
			now := metav1.Now()
			pod.DeletionTimestamp = &now
		}
		return pod
	}
	client := kubefake.NewSimpleClientset(
		newPod("terminating", true, true),
		newPod("stopped", true, false),
		newPod("non-controller", false, true),
	)
	result := &snapshot{}
	if err := result.scanVolcanoPods(context.Background(), client, map[string]claimProjection{
		"jobs/main": {storageRoot: "ceph/crater", claimRoot: "ceph/crater"},
	}); err != nil {
		t.Fatal(err)
	}
	want := []string{"shared/Models/Test/terminating"}
	if roots := result.paths.roots(""); !slices.Equal(roots, want) {
		t.Fatalf("protected mount paths = %v, want %v", roots, want)
	}
}

func TestUnrecognizedVolcanoTemplateKeepsStorageProtected(t *testing.T) {
	for _, spec := range []map[string]any{
		{},
		{"tasks": "malformed"},
		{"tasks": []any{map[string]any{"template": map[string]any{"spec": map[string]any{}}}}},
	} {
		job := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": volcanoJobResource.GroupVersion().String(), "kind": "Job",
			"metadata": map[string]any{"name": "unrecognized", "namespace": "jobs"},
			"spec":     spec,
		}}
		client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
			map[schema.GroupVersionResource]string{volcanoJobResource: "JobList"}, job)
		result := &snapshot{}
		if err := result.scanVolcanoJobs(context.Background(), client, nil); err != nil {
			t.Fatal(err)
		}
		if !result.paths.overlaps("shared/Models/Qwen/model") {
			t.Fatalf("unrecognized job template lost conservative protection: %+v", spec)
		}
	}
}

func TestNonVolcanoWorkloadDoesNotRegisterOccupancy(t *testing.T) {
	configureSnapshotTest(t)
	for _, kind := range []string{"Pod", "Job", "Deployment", "ModelServing", "AIJob", "RecommendDLJob"} {
		reservation, err := BeginUse(context.Background(), Reference{Kind: kind, Namespace: "jobs", Name: "ignored"}, "../invalid")
		if err != nil || reservation.id != "" || len(reservation.rows) != 0 {
			t.Fatalf("%s registered an excluded workload: %+v, %v", kind, reservation, err)
		}
	}
}

func TestBaselineClearsExcludedUsesAndPreservesVolcanoAndRequests(t *testing.T) {
	configureSnapshotTest(t)
	now := time.Now().UTC()
	old := now.Add(-time.Hour)
	for _, withVolcano := range []bool{false, true} {
		ref := Reference{Kind: "VolcanoJob", Namespace: "jobs", Name: "running"}
		info := model.DataReclaimInfo{Uses: []model.DataReclaimReference{
			{ID: "pod", StorageKey: storageKey(), Kind: "Pod", CreatedAt: old, Confirmed: true},
			{ID: "serving", StorageKey: storageKey(), Kind: "ModelServing", CreatedAt: old},
			{ID: "infra", StorageKey: storageKey(), Kind: "Deployment", CreatedAt: old},
			{ID: "request", StorageKey: storageKey(), CreatedAt: old},
		}}
		scanned := &snapshot{mounts: map[Reference]*pathIndex{}}
		if withVolcano {
			info.Uses = append(info.Uses, snapshotUse(ref, old))
			scanned.indexFor(ref).add("shared/Models/Qwen")
		}
		row := &model.Dataset{URL: "shared/Models/Qwen/model"}
		setReclaimInfo(row, info)
		if !reconcileBaselineDataset(row, scanned, now) {
			t.Fatal("excluded old uses were not removed")
		}
		var ids []string
		for _, use := range row.ReclaimInfo.Data().Uses {
			ids = append(ids, use.ID)
		}
		expected := 1
		if withVolcano {
			expected++
		}
		if len(ids) != expected || ids[0] != "request" ||
			(withVolcano && row.ReclaimIdleSince != nil) ||
			(!withVolcano && (row.ReclaimIdleSince == nil || !row.ReclaimIdleSince.Equal(now))) {
			t.Fatalf("incorrect cleanup or idle clock (volcano=%t): %+v", withVolcano, row)
		}
		if reconcileBaselineDataset(row, scanned, now.Add(time.Hour)) {
			t.Fatal("repeated startup cleanup changed a reconciled record")
		}
	}
}

func TestVolcanoPodOwnerOnlyRecognizesItsController(t *testing.T) {
	controller := true
	owner := metav1.OwnerReference{Kind: "Job", APIVersion: "batch.volcano.sh/v1alpha1", Name: "training", Controller: &controller}
	if volcanoPodOwner("jobs", &owner).Kind != "VolcanoJob" {
		t.Fatal("Volcano Job owner was not recognized")
	}
	owner.APIVersion = "batch/v1"
	if volcanoPodOwner("jobs", &owner) != (Reference{}) {
		t.Fatal("native Kubernetes Job treated as Volcano Job")
	}
}

func TestBaselineClearsEmptyDatasetOccupancyOnce(t *testing.T) {
	configureSnapshotTest(t)
	now := time.Now().UTC()
	ref := Reference{Kind: "VolcanoJob", Namespace: "jobs", Name: "still-running"}
	scanned := &snapshot{mounts: map[Reference]*pathIndex{ref: {}}}
	scanned.mounts[ref].add("shared/Models/Qwen/model")
	for _, raw := range []string{"", " ", "/", "./", string(rune(92))} {
		row := model.Dataset{URL: raw}
		row.DeletedAt.Time = now.Add(-time.Hour)
		row.DeletedAt.Valid = true
		deletedAt := row.DeletedAt
		setReclaimInfo(&row, model.DataReclaimInfo{NeedsBaseline: true, Uses: []model.DataReclaimReference{
			snapshotUse(ref, now.Add(-time.Hour)),
		}})
		if !reconcileBaselineDataset(&row, scanned, now) {
			t.Fatalf("empty URL %q kept its old occupancy", raw)
		}
		info := row.ReclaimInfo.Data()
		if len(info.Uses) != 0 || info.NeedsBaseline || row.ReclaimIdleSince != nil || row.DeletedAt != deletedAt {
			t.Fatalf("unexpected repair result for %q: %+v", raw, row)
		}
		if reconcileBaselineDataset(&row, scanned, now) {
			t.Fatalf("empty URL %q changed again after repair", raw)
		}
	}
	if relative, err := StoragePath(""); err != nil || relative != "" {
		t.Fatal("whole-volume workload mounts must retain their root meaning")
	}
}
