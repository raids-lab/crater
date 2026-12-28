// Copyright 2026 The Crater Project Team, RAIDS-Lab
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package reconciler

import (
	"context"
	"slices"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	batchv1 "k8s.io/api/batch/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	imageservice "github.com/raids-lab/crater/internal/service/image"
	"github.com/raids-lab/crater/pkg/imageregistry"
	"github.com/raids-lab/crater/pkg/packer"
)

type snapshotRegistry struct {
	imageregistry.ImageRegistryInterface
}

func (snapshotRegistry) GetImageSize(context.Context, string) (int64, error) { return 123, nil }

func (snapshotRegistry) CheckOrCreateProjectForUser(context.Context, string) error { return nil }

func TestSnapshotBuildPlatforms(t *testing.T) {
	for _, tc := range []struct {
		name, nodeArch string
		probeErr       error
		want           []string
	}{
		{"verified result wins", "amd64", nil, []string{"linux/arm64"}},
		{"private snapshot", "arm64", imageregistry.ErrRegistryUnauthorized, []string{"linux/arm64"}},
		{"registry unavailable", "amd64", imageregistry.ErrRegistryUnavailable, []string{"linux/amd64"}},
		{"legacy job without node hint", "", nil, []string{"linux/arm64"}},
		{"no evidence stays unknown", "", imageregistry.ErrRegistryUnauthorized, nil},
		{"unsupported node", "s390x", imageregistry.ErrRegistryUnauthorized, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, userID := snapshotBuildDB(t)
			ctx := t.Context()
			builder := fake.NewClientBuilder().WithStatusSubresource(&batchv1.Job{})
			if tc.nodeArch != "" {
				builder.WithObjects(&v1.Node{
					ObjectMeta: metav1.ObjectMeta{Name: "source"},
					Status:     v1.NodeStatus{NodeInfo: v1.NodeSystemInfo{OperatingSystem: "linux", Architecture: tc.nodeArch}},
				})
			}
			cli := builder.Build()
			const link = "registry.example/lab/notebook:snapshot"
			submissions := imageservice.NewBuildSubmissionService(db, cli, cli, snapshotRegistry{})
			if err := packer.GetImagePackerMgr(cli, submissions).CreateFromSnapshot(ctx, &packer.SnapshotReq{
				UserID: userID, NodeName: "source", PodName: "notebook", ImageLink: link, BuildSource: model.Snapshot,
			}); err != nil {
				t.Fatal(err)
			}
			var jobs batchv1.JobList
			if err := cli.List(ctx, &jobs); err != nil || len(jobs.Items) != 1 {
				t.Fatalf("jobs=%d err=%v", len(jobs.Items), err)
			}
			job := &jobs.Items[0]
			r := NewBuildKitReconciler(cli, cli.Scheme(), snapshotRegistry{})
			calls := 0
			r.resolvePlatforms = func(_ context.Context, ref string) (imageregistry.ResolvedImage, error) {
				calls++
				if ref != link {
					t.Fatalf("resolved %q", ref)
				}
				return imageregistry.ResolvedImage{Archs: []string{"linux/arm64"}}, tc.probeErr
			}
			reconcile := func() {
				t.Helper()
				if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(job)}); err != nil {
					t.Fatal(err)
				}
			}
			reconcile()
			job.Status.Succeeded = 1
			if err := cli.Status().Update(ctx, job); err != nil {
				t.Fatal(err)
			}
			reconcile()
			reconcile()
			checkSnapshotCatalog(t, db, link, calls, tc.want)
		})
	}
}

func snapshotBuildDB(t *testing.T) (db *gorm.DB, userID uint) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.AutoMigrate(&model.User{}, &model.Kaniko{}, &model.Image{}); err != nil {
		t.Fatal(err)
	}
	user := model.User{Name: "snapshot-user"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	queries := query.Use(db)
	oldQ := query.Q
	query.Q = queries
	t.Cleanup(func() { query.Q = oldQ })
	oldUser, oldBuild, oldImage := query.User, query.Kaniko, query.Image
	query.User, query.Kaniko, query.Image = &queries.User, &queries.Kaniko, &queries.Image
	t.Cleanup(func() { query.User, query.Kaniko, query.Image = oldUser, oldBuild, oldImage })
	return db, user.ID
}

func checkSnapshotCatalog(t *testing.T, db *gorm.DB, link string, calls int, want []string) {
	t.Helper()
	var build model.Kaniko
	var images []model.Image
	if err := db.First(&build).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Find(&images).Error; err != nil || len(images) != 1 || calls != 1 {
		t.Fatalf("images=%d calls=%d err=%v", len(images), calls, err)
	}
	image := images[0]
	if build.Status != model.BuildJobFinished || image.TaskType != model.JobTypeJupyter || image.ImageLink != link ||
		image.Size != 123 || !slices.Equal(build.Archs.Data(), want) || !slices.Equal(image.Archs.Data(), want) {
		t.Fatalf("build=%+v image=%+v want=%v", build, image, want)
	}
}
