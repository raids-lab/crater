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

package packer

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/raids-lab/crater/dao/imagetarget"
	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	imageservice "github.com/raids-lab/crater/internal/service/image"
	"github.com/raids-lab/crater/pkg/imageregistry"
)

type submissionTestRegistry struct {
	imageregistry.ImageRegistryInterface
	entered chan struct{}
	proceed chan struct{}
	once    sync.Once
}

func (r *submissionTestRegistry) CheckOrCreateProjectForUser(ctx context.Context, _ string) error {
	r.once.Do(func() { close(r.entered) })
	select {
	case <-r.proceed:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestImageBuildPackersShareReservation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Kaniko{}, &model.Image{}, &model.ImageBuildSubmission{}); err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	defer func() { _ = sqlDB.Close() }()
	scheme := runtime.NewScheme()
	if err := batchv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := imagetarget.EnsureActiveIndex(db); err != nil {
		t.Fatal(err)
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).Build()
	registry := &submissionTestRegistry{entered: make(chan struct{}), proceed: make(chan struct{})}
	first := GetImagePackerMgr(kube, imageservice.NewBuildSubmissionService(db, kube, kube, registry))
	second := GetImagePackerMgr(kube, imageservice.NewBuildSubmissionService(db, kube, kube, registry))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dockerfile, description, envd := "FROM scratch", "", "def build(): pass"
	link := "registry.example/alice/shared:v1"
	result := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		result <- first.CreateFromDockerfile(ctx, &BuildKitReq{
			UserID: 1, UserName: "alice", Namespace: "builds", JobName: "dockerfile-attempt", ImageLink: link,
			Dockerfile: &dockerfile, Description: &description, BuildSource: model.Dockerfile, Archs: []string{"linux/amd64"},
		})
	}()
	var release sync.Once
	defer func() { release.Do(func() { close(registry.proceed) }); <-done }()
	select {
	case <-registry.entered:
	case <-ctx.Done():
		t.Fatal("Dockerfile submission did not reach Harbor")
	}
	err = second.CreateFromEnvd(ctx, &EnvdReq{
		UserID: 1, UserName: "alice", Namespace: "builds", JobName: "envd-attempt", ImageLink: link,
		Envd: &envd, Description: &description, BuildSource: model.EnvdRaw, Archs: []string{"linux/amd64"},
	})
	requirePackerConflict(t, err)
	err = second.CreateFromSnapshot(ctx, &SnapshotReq{
		UserID: 1, UserName: "alice", Namespace: "builds", PodName: "source", ImageLink: link, BuildSource: model.Snapshot,
	})
	requirePackerConflict(t, err)
	release.Do(func() { close(registry.proceed) })
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	var jobs batchv1.JobList
	if err := kube.List(ctx, &jobs); err != nil {
		t.Fatal(err)
	}
	if len(jobs.Items) != 1 || jobs.Items[0].Name != "dockerfile-attempt" {
		t.Fatalf("unexpected jobs: %+v", jobs.Items)
	}
}

func requirePackerConflict(t *testing.T, err error) {
	t.Helper()
	business, ok := bizerr.FromError(err)
	if !ok || business.Code != bizerr.Conflict.ResourceAlreadyExists {
		t.Fatalf("want40901 from shared target reservation, got %v", err)
	}
}
