package reclaim

import (
	"slices"
	"testing"
	"time"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/pkg/config"

	v1 "k8s.io/api/core/v1"
)

func TestManagedDownloadPathsNormalizeLegacySeparators(t *testing.T) {
	configureSnapshotTest(t)
	sourceID := uint(53)
	row := model.Dataset{
		Name: "bigai-nlco/VideoHallucer", Type: model.DataTypeDataset,
		ModelDatasetSourceID: &sourceID,
	}
	for _, raw := range []string{
		"public/Datasets/bigai-nlco/VideoHallucer",
		"public" + string(rune(92)) + "Datasets" + string(rune(92)) + "bigai-nlco" + string(rune(92)) + "VideoHallucer",
	} {
		row.URL = raw
		download := model.ModelDownload{
			Name: row.Name, Path: raw, Category: model.DownloadCategoryDataset,
			Status: model.ModelDownloadStatusReady, ModelDatasetSourceID: &sourceID,
		}
		if got, ok := managedDownloadPath(&download); !ok || got != "shared/Datasets/bigai-nlco/VideoHallucer" {
			t.Fatalf("legacy repository path was rejected: %q (%q, %t)", raw, got, ok)
		}
		if matchingReclaimableDownload(&row, []*model.ModelDownload{&download}) == nil {
			t.Fatalf("Ready download did not match its legacy Dataset URL: %q", raw)
		}
	}
	for _, raw := range []string{"public/Datasets", "public/Datasets/other/VideoHallucer", "../Datasets/bigai-nlco/VideoHallucer"} {
		if _, ok := managedDownloadPath(&model.ModelDownload{
			Name: row.Name, Path: raw, Category: model.DownloadCategoryDataset,
		}); ok {
			t.Fatalf("unrelated or unsafe repository path was accepted: %q", raw)
		}
	}
}

func TestRegisteredResourcesDoNotRequireReadyDownloads(t *testing.T) {
	configureSnapshotTest(t)
	now := time.Now().UTC()
	row := model.Dataset{Name: "custom", Type: model.DataTypeDataset, URL: "shared/uploads/example", ReclaimIdleSince: &now}
	row.ID = 12
	for _, downloads := range [][]*model.ModelDownload{nil, {{Category: model.DownloadCategoryDataset, Status: model.ModelDownloadStatusFailed}}} {
		var blocked pathIndex
		candidate := candidateForPath(row.URL, []*model.Dataset{&row}, downloads, &blocked)
		if candidate.DatasetID != row.ID || blocked.overlaps(row.URL) || !candidate.needsIdentity {
			t.Fatalf("missing candidate: %+v", candidate)
		}
	}
	setReclaimInfo(&row, &model.DataReclaimInfo{Operation: &model.DataReclaimOperation{State: model.DataReclaimDeleted, StorageKey: storageKey(), Path: row.URL, ReclaimedAt: &now}})
	if item := candidateForPath(row.URL, []*model.Dataset{&row}, nil, &pathIndex{}); item.DatasetID != 0 {
		t.Fatal("completed reclaim appeared again")
	}
}

func TestDownloadPathDoesNotRepeatNestedPublicPrefix(t *testing.T) {
	prior := settings.Load()
	t.Cleanup(func() { Configure(prior) })
	var cfg config.Config
	cfg.Storage.Prefix.Public = "public/resources"
	Configure(&cfg)
	const target = "public/resources/Models/Qwen/model"
	for _, input := range []string{"public/Models/Qwen/model", target} {
		if got, err := DownloadPath(input); err != nil || got != target {
			t.Fatalf("DownloadPath(%q) = %q, %v; want %q", input, got, err, target)
		}
	}
}

func TestCandidateTreeSkipsCoveredBranch(t *testing.T) {
	var candidates candidateTree
	for _, path := range []string{"public/Models/Qwen", "public/Models/Qwen/8B",
		"public/Models/Qwen/4B", "public/Models/Qwen2/4B"} {
		candidates.add(&Candidate{Path: path})
	}
	var occupied pathIndex
	occupied.add("public/Models/Qwen/8B")
	occupied.add("public/Models/Qwen")
	if node := occupied.children["public"].children["Models"].children["Qwen"]; len(node.children) != 0 {
		t.Fatal("an occupied parent should replace its descendants in the index")
	}
	var output []Candidate
	candidates.collect(&occupied, &output)
	if len(output) != 1 || output[0].Path != "public/Models/Qwen2/4B" {
		t.Fatalf("unexpected unoccupied candidates: %+v", output)
	}
}

func TestCandidateTreePreservesSiblingsWhenOnlyChildIsOccupied(t *testing.T) {
	var occupied pathIndex
	occupied.add("public/Models/Qwen/8B/shards")
	var candidates candidateTree
	for _, path := range []string{"public/Models/Qwen", "public/Models/Qwen/8B", "public/Models/Qwen/4B"} {
		candidates.add(&Candidate{Path: path})
	}
	var output []Candidate
	candidates.collect(&occupied, &output)
	if len(output) != 1 || output[0].Path != "public/Models/Qwen/4B" {
		t.Fatalf("unexpected unoccupied candidates: %+v", output)
	}
}

func TestPodPathsUsesStorageSubPath(t *testing.T) {
	spec := &v1.PodSpec{
		Volumes: []v1.Volume{
			{Name: testSharedStorage, VolumeSource: v1.VolumeSource{PersistentVolumeClaim: &v1.PersistentVolumeClaimVolumeSource{ClaimName: "managed"}}},
			{Name: "unrelated", VolumeSource: v1.VolumeSource{PersistentVolumeClaim: &v1.PersistentVolumeClaimVolumeSource{ClaimName: "other"}}},
		},
		InitContainers: []v1.Container{{VolumeMounts: []v1.VolumeMount{{Name: testSharedStorage, MountPath: "/output", SubPath: "public/Models/Qwen"}}}},
		Containers: []v1.Container{{VolumeMounts: []v1.VolumeMount{{Name: "unrelated", MountPath: "/data"},
			{Name: testSharedStorage, MountPath: "/dynamic", SubPathExpr: "$(NAME)"}}}},
	}
	actual := podPaths(spec, func(claim string) bool { return claim == "managed" })
	if !slices.Equal(actual, []string{"public/Models/Qwen", ""}) {
		t.Fatalf("unexpected shared storage paths: %q", actual)
	}
}

func TestSharedClaimProjection(t *testing.T) {
	const shared = "volumes/ceph/crater"
	for _, tc := range []struct {
		name, root, mount, want string
		covered                 bool
	}{
		{"exact root", shared, "public/Models", "public/Models", true},
		{"personal subtree", shared + "/users/alice", "", "users/alice", true},
		{"model subtree", shared + "/public/Models/Qwen", "model/weights", "public/Models/Qwen/model/weights", true},
		{"ancestor root", "volumes/ceph", "", "", true},
		{"ancestor selects a child", "volumes/ceph", "crater/public", "public", true},
		{"ancestor selects a sibling", "volumes/ceph", "crater2/public", "", false},
		{"unknown subpath keeps the claim covered", shared + "/public/Models/Qwen", "../..", "public/Models/Qwen", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			projection := claimProjection{storageRoot: shared, claimRoot: tc.root}
			path, covered := projection.project(tc.mount)
			if path != tc.want || covered != tc.covered {
				t.Fatalf("project(%q) = (%q, %t), want (%q, %t)", tc.mount, path, covered, tc.want, tc.covered)
			}
		})
	}
}

func TestAllIdleDurationsStillRequiresUnoccupiedCandidates(t *testing.T) {
	now := time.Now().UTC()
	idle := now.Add(-time.Hour)
	data := &catalog{candidates: map[string]*Candidate{
		"recent":    {Path: "recent", IdleSince: idle},
		"occupied":  {Path: "occupied", IdleSince: idle},
		"unchecked": {Path: "unchecked"},
	}}
	data.blocked.add("occupied")

	filter := Filter{Days: 0}
	if err := filter.Validate(); err != nil {
		t.Fatal(err)
	}
	items := data.matchingCandidates(filter, now)
	if len(items) != 1 || items[0].Path != "recent" {
		t.Fatalf("unexpected unoccupied candidates: %+v", items)
	}

	filter.Days = 7
	if items := data.matchingCandidates(filter, now); len(items) != 0 {
		t.Fatalf("minimum idle time was ignored: %+v", items)
	}
}
