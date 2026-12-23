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

package image

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/raids-lab/crater/dao/imagetarget"
	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/imageregistry"
)

type buildTestRegistry struct {
	imageregistry.ImageRegistryInterface
	mu      sync.Mutex
	calls   int
	entered chan struct{}
	proceed chan struct{}
	err     error
}

func (r *buildTestRegistry) CheckOrCreateProjectForUser(ctx context.Context, _ string) error {
	r.mu.Lock()
	r.calls++
	first := r.calls == 1
	r.mu.Unlock()
	if first && r.entered != nil {
		close(r.entered)
		select {
		case <-r.proceed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return r.err
}

func buildTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	prepareBuildTestDB(t, db)
	return db
}

func prepareBuildTestDB(t *testing.T, db *gorm.DB) {
	t.Helper()
	requireBuildNoError(t, db.AutoMigrate(&model.User{}, &model.Kaniko{}, &model.Image{}, &model.ImageBuildSubmission{}))
	requireBuildNoError(t, imagetarget.EnsureActiveIndex(db))
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
}

func buildTestClient(t *testing.T, funcs *interceptor.Funcs) client.WithWatch {
	t.Helper()
	scheme := runtime.NewScheme()
	requireBuildNoError(t, batchv1.AddToScheme(scheme))
	requireBuildNoError(t, corev1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(*funcs).Build()
}

func buildTestObjects(name, link string) (*batchv1.Job, *corev1.ConfigMap) {
	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "builds",
			Labels:      map[string]string{"app": "image-create"},
			Annotations: map[string]string{BuildLinkAnnotation: link, BuildUserAnnotation: "1"}},
		Spec: batchv1.JobSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
			RestartPolicy: corev1.RestartPolicyNever, Containers: []corev1.Container{{Name: "build", Image: "build.example/test"}}}}},
	}, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "builds"}, Data: map[string]string{"Dockerfile": "FROM scratch"}}
}

func requireBuildReservations(t *testing.T, db *gorm.DB, expected int64) {
	t.Helper()
	var count int64
	if err := db.Model(&model.ImageBuildSubmission{}).Count(&count).Error; err != nil || count != expected {
		t.Fatalf("reservations=%d, want %d, error=%v", count, expected, err)
	}
}

func TestBuildSubmissionRejectsHistoricalJobName(t *testing.T) {
	db := buildTestDB(t)
	old := model.Kaniko{UserID: 1, ImagePackName: "reused-name", ImageLink: "registry.example/alice/image:v1",
		NameSpace: "builds", Status: model.BuildJobFailed}
	requireBuildNoError(t, db.Create(&old).Error)
	requireBuildNoError(t, db.Delete(&old).Error)
	kube := buildTestClient(t, &interceptor.Funcs{})
	service := NewBuildSubmissionService(db, kube, kube, &buildTestRegistry{})
	job, cm := buildTestObjects(old.ImagePackName, old.ImageLink)
	err := service.Submit(context.Background(), 1, "alice", old.ImageLink, job, cm)
	business, ok := bizerr.FromError(err)
	if !ok || business.Code != bizerr.Conflict.ResourceAlreadyExists {
		t.Fatalf("expected a build-name conflict, got %v", err)
	}
	requireBuildReservations(t, db, 0)
	var jobs batchv1.JobList
	requireBuildNoError(t, kube.List(context.Background(), &jobs))
	if len(jobs.Items) != 0 {
		t.Fatal("historical name collision submitted a Job")
	}
}

func TestBuildSubmissionKnownFailureAllowsRetry(t *testing.T) {
	db := buildTestDB(t)
	reject := true
	kube := buildTestClient(t, &interceptor.Funcs{Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
		if _, ok := obj.(*batchv1.Job); ok && reject {
			return apierrors.NewForbidden(schema.GroupResource{Group: "batch", Resource: "jobs"}, obj.GetName(), nil)
		}
		return c.Create(ctx, obj, opts...)
	}})
	service := NewBuildSubmissionService(db, kube, kube, &buildTestRegistry{})
	job, cm := buildTestObjects("first-attempt", "registry.example/alice/image:v1")
	if err := service.Submit(context.Background(), 1, "alice", job.Annotations[BuildLinkAnnotation], job, cm); err == nil {
		t.Fatal("expected a submission failure")
	}
	requireBuildReservations(t, db, 0)
	var configurations corev1.ConfigMapList
	if err := kube.List(context.Background(), &configurations); err != nil || len(configurations.Items) != 0 {
		t.Fatalf("rejected attempt left configurations: count=%d, error=%v", len(configurations.Items), err)
	}
	reject = false
	job, cm = buildTestObjects("retry-attempt", "registry.example/alice/image:v1")
	requireBuildNoError(t, service.Submit(context.Background(), 1, "alice", job.Annotations[BuildLinkAnnotation], job, cm))
	requireBuildReservations(t, db, 1)
}

func TestBuildSubmissionRecoversLostResponse(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(fmt.Sprintf("accepted-%t", accepted), func(t *testing.T) {
			db := buildTestDB(t)
			fail := true
			rejectRecovery := false
			jobCreates := 0
			kube := buildTestClient(t, &interceptor.Funcs{Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
				if _, ok := obj.(*batchv1.Job); ok {
					jobCreates++
					if rejectRecovery {
						return apierrors.NewForbidden(schema.GroupResource{Group: "batch", Resource: "jobs"}, obj.GetName(), nil)
					}
					if fail {
						if accepted {
							if err := c.Create(ctx, obj, opts...); err != nil {
								return err
							}
						}
						return context.DeadlineExceeded
					}
				}
				return c.Create(ctx, obj, opts...)
			}})
			service := NewBuildSubmissionService(db, kube, kube, &buildTestRegistry{})
			job, cm := buildTestObjects("fixed-attempt", "registry.example/alice/image:v1")
			link := job.Annotations[BuildLinkAnnotation]
			if err := service.Submit(context.Background(), 1, "alice", link, job, cm); err == nil {
				t.Fatal("expected timeout")
			}
			requireBuildReservations(t, db, 1)
			duplicate, duplicateCM := buildTestObjects("different-attempt", link)
			err := service.Submit(context.Background(), 1, "alice", link, duplicate, duplicateCM)
			business, ok := bizerr.FromError(err)
			if !ok || business.Code != bizerr.Conflict.ResourceAlreadyExists {
				t.Fatalf("expected 40901, got %v", err)
			}
			restarted := NewBuildSubmissionService(db, kube, kube, &buildTestRegistry{})
			rejectRecovery = true
			requireBuildNoError(t, db.Model(&model.ImageBuildSubmission{}).Where("image_link = ?", link).
				Update("created_at", time.Unix(1, 0)).Error)
			requireBuildNoError(t, restarted.Recover(context.Background()))
			requireBuildReservations(t, db, 1)
			rejectRecovery = false
			fail = false
			requireBuildNoError(t, restarted.Recover(context.Background()))
			var jobs batchv1.JobList
			requireBuildNoError(t, kube.List(context.Background(), &jobs))
			if len(jobs.Items) != 1 || jobs.Items[0].Name != "fixed-attempt" {
				t.Fatalf("unexpected jobs: %+v", jobs.Items)
			}
			expectedCreates := 1
			if !accepted {
				expectedCreates = 3
			}
			if jobCreates != expectedCreates {
				t.Fatalf("Job creates=%d, want %d", jobCreates, expectedCreates)
			}
			requireBuildNoError(t, db.Create(&model.Kaniko{UserID: 1, ImagePackName: job.Name, ImageLink: link,
				NameSpace: job.Namespace, Status: model.BuildJobRunning}).Error)
			requireBuildNoError(t, restarted.Recover(context.Background()))
			requireBuildReservations(t, db, 0)
		})
	}
}

func TestBuildSubmissionHandoffRepairsConfiguration(t *testing.T) {
	db := buildTestDB(t)
	kube := buildTestClient(t, &interceptor.Funcs{})
	failPatch := true
	writer := interceptor.NewClient(kube, interceptor.Funcs{
		Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
			t.Error("submission reads must use the direct API reader")
			return context.DeadlineExceeded
		},
		Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			if failPatch {
				return context.DeadlineExceeded
			}
			return c.Patch(ctx, obj, patch, opts...)
		},
	})
	service := NewBuildSubmissionService(db, writer, kube, &buildTestRegistry{})
	job, cm := buildTestObjects("handoff-attempt", "registry.example/alice/image:v1")
	if err := service.Submit(context.Background(), 1, "alice", job.Annotations[BuildLinkAnnotation], job, cm); err == nil {
		t.Fatal("expected configuration update failure")
	}
	var original model.ImageBuildSubmission
	requireBuildNoError(t, db.First(&original).Error)
	build := model.Kaniko{UserID: 1, ImagePackName: job.Name, ImageLink: original.ImageLink,
		NameSpace: job.Namespace, Status: model.BuildJobRunning}
	requireBuildNoError(t, db.Create(&build).Error)
	failPatch = false
	requireBuildNoError(t, service.Recover(context.Background()))
	requireBuildReservations(t, db, 0)
	configured := &corev1.ConfigMap{}
	key := types.NamespacedName{Namespace: job.Namespace, Name: job.Name}
	requireBuildNoError(t, kube.Get(context.Background(), key, configured))
	if len(configured.OwnerReferences) != 1 || configured.OwnerReferences[0].Name != job.Name {
		t.Fatalf("configuration owner was not repaired: %+v", configured.OwnerReferences)
	}
	requireBuildNoError(t, kube.Delete(context.Background(), job))
	requireBuildNoError(t, db.Delete(&build).Error)
	retry, retryCM := buildTestObjects("new-attempt", original.ImageLink)
	requireBuildNoError(t, service.Submit(context.Background(), 1, "alice", original.ImageLink, retry, retryCM))
	requireBuildNoError(t, service.execute(context.Background(), &original))
	requireBuildReservations(t, db, 1)
	var jobs batchv1.JobList
	if err := kube.List(context.Background(), &jobs); err != nil || len(jobs.Items) != 1 || jobs.Items[0].Name != retry.Name {
		t.Fatalf("stale recovery changed Jobs: jobs=%+v, error=%v", jobs.Items, err)
	}
}

func TestBuildSubmissionRestartsBeforeJobCreation(t *testing.T) {
	db := buildTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	kube := buildTestClient(t, &interceptor.Funcs{})
	service := NewBuildSubmissionService(db, kube, kube, &buildTestRegistry{})
	job, cm := buildTestObjects("persisted-attempt", "registry.example/alice/image:v1")
	id := "persisted-submission"
	job.Annotations[BuildSubmissionAnnotation] = id
	cm.Annotations = map[string]string{BuildSubmissionAnnotation: id}
	payload, err := json.Marshal(buildSubmissionPayload{UserName: "alice", Job: job, ConfigMap: cm})
	if err != nil {
		t.Fatal(err)
	}
	row := model.ImageBuildSubmission{ID: id, ImageLink: job.Annotations[BuildLinkAnnotation], UserID: 1,
		Namespace: job.Namespace, JobName: job.Name, State: model.ImageBuildPrepared, Payload: payload}
	requireBuildNoError(t, db.Create(&row).Error)
	if err := service.Recover(ctx); err == nil {
		t.Fatal("canceled recovery should fail")
	}
	requireBuildNoError(t, service.Recover(context.Background()))
	created := &batchv1.Job{}
	requireBuildNoError(t, kube.Get(context.Background(), types.NamespacedName{Namespace: job.Namespace, Name: job.Name}, created))
	if created.Annotations[BuildSubmissionAnnotation] != id {
		t.Fatal("recovery changed attempt identity")
	}
	requireBuildReservations(t, db, 1)
}

func requireBuildNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
