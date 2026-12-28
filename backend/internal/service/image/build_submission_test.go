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
	requireBuildNoError(t, db.AutoMigrate(&model.User{}, &model.Kaniko{}, &model.Image{}))
	targetTestUsers(t, db)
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

func requireUnconfirmedBuilds(t *testing.T, db *gorm.DB, expected int64) {
	t.Helper()
	var count int64
	if err := db.Model(&model.Kaniko{}).Where("submission IS NOT NULL").Count(&count).Error; err != nil || count != expected {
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
	requireUnconfirmedBuilds(t, db, 0)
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
	if err := service.Submit(t.Context(), 1, "alice", job.Annotations[BuildLinkAnnotation], job, cm); err == nil {
		t.Fatal("expected rejection")
	}
	requireUnconfirmedBuilds(t, db, 0)
	var old model.Kaniko
	requireBuildNoError(t, db.First(&old).Error)
	if old.Status != model.BuildJobFailed {
		t.Fatalf("rejected build status: %s", old.Status)
	}
	reject = false
	job, cm = buildTestObjects("retry-attempt", old.ImageLink)
	requireBuildNoError(t, service.Submit(t.Context(), 1, "alice", old.ImageLink, job, cm))
	requireUnconfirmedBuilds(t, db, 0)
}

func TestBuildSubmissionRecoversLostResponse(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(fmt.Sprint(accepted), func(t *testing.T) {
			db := buildTestDB(t)
			fail := true
			rejectRecovery := false
			creates := 0
			kube := buildTestClient(t, &interceptor.Funcs{Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
				if _, ok := obj.(*batchv1.Job); ok {
					creates++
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
			if err := service.Submit(t.Context(), 1, "alice", link, job, cm); err == nil {
				t.Fatal("expected uncertain outcome")
			}
			requireUnconfirmedBuilds(t, db, 1)
			duplicate, duplicateCM := buildTestObjects("duplicate", link)
			requireTargetConflict(t, service.Submit(t.Context(), 1, "alice", link, duplicate, duplicateCM))
			if !accepted {
				rejectRecovery = true
				requireBuildNoError(t, service.Recover(t.Context()))
				requireUnconfirmedBuilds(t, db, 1)
			}
			rejectRecovery = false
			fail = false
			requireBuildNoError(t, service.Recover(t.Context()))
			requireUnconfirmedBuilds(t, db, 0)
			var jobs batchv1.JobList
			requireBuildNoError(t, kube.List(t.Context(), &jobs))
			if len(jobs.Items) != 1 || jobs.Items[0].Name != job.Name {
				t.Fatalf("unexpected jobs: %+v", jobs.Items)
			}
			expected := 1
			if !accepted {
				expected = 3
			}
			if creates != expected {
				t.Fatalf("creates %d, expected %d", creates, expected)
			}
		})
	}
}

func TestBuildSubmissionRepairsConfiguration(t *testing.T) {
	db := buildTestDB(t)
	fail := true
	kube := buildTestClient(t, &interceptor.Funcs{Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, p client.Patch, opts ...client.PatchOption) error {
		if fail {
			return context.DeadlineExceeded
		}
		return c.Patch(ctx, obj, p, opts...)
	}})
	service := NewBuildSubmissionService(db, kube, kube, &buildTestRegistry{})
	job, cm := buildTestObjects("config-attempt", "registry.example/alice/image:v1")
	if err := service.Submit(t.Context(), 1, "alice", job.Annotations[BuildLinkAnnotation], job, cm); err == nil {
		t.Fatal("expected configuration error")
	}
	fail = false
	requireBuildNoError(t, service.Recover(t.Context()))
	requireUnconfirmedBuilds(t, db, 0)
	current := &corev1.ConfigMap{}
	requireBuildNoError(t, kube.Get(t.Context(), client.ObjectKeyFromObject(cm), current))
	if len(current.OwnerReferences) != 1 || current.OwnerReferences[0].Name != job.Name {
		t.Fatal("configuration owner missing")
	}
}

func TestBuildRecordVisibleBeforeJobCreation(t *testing.T) {
	db := buildTestDB(t)
	kube := buildTestClient(t, &interceptor.Funcs{Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
		if _, ok := obj.(*batchv1.Job); ok {
			var row model.Kaniko
			requireBuildNoError(t, db.Where("image_pack_name = ?", obj.GetName()).First(&row).Error)
			if row.Status != model.BuildJobInitial || len(row.Submission) == 0 {
				t.Fatal("missing synchronous placeholder")
			}
		}
		return c.Create(ctx, obj, opts...)
	}})
	service := NewBuildSubmissionService(db, kube, kube, &buildTestRegistry{})
	job, cm := buildTestObjects("visible", "registry.example/alice/visible:v1")
	requireBuildNoError(t, service.Submit(t.Context(), 1, "alice", job.Annotations[BuildLinkAnnotation], job, cm))
	var count int64
	requireBuildNoError(t, db.Model(&model.Kaniko{}).Count(&count).Error)
	if count != 1 {
		t.Fatal("build record duplicated")
	}
}

func TestBuildCancelAndRetryWithoutRecovery(t *testing.T) {
	db := buildTestDB(t)
	kube := buildTestClient(t, &interceptor.Funcs{})
	service := NewBuildSubmissionService(db, kube, kube, &buildTestRegistry{})
	job, cm := buildTestObjects("canceled", "registry.example/alice/retry:v1")
	link := job.Annotations[BuildLinkAnnotation]
	requireBuildNoError(t, service.Submit(t.Context(), 1, "alice", link, job, cm))
	var stale model.Kaniko
	requireBuildNoError(t, db.First(&stale).Error)
	requireBuildNoError(t, service.Cancel(t.Context(), job.Name, job.Namespace))
	requireBuildNoError(t, db.Delete(&stale).Error)
	retry, retryCM := buildTestObjects("retry", link)
	requireBuildNoError(t, service.Submit(t.Context(), 1, "alice", link, retry, retryCM))
	requireBuildNoError(t, service.execute(t.Context(), &stale))
	var jobs batchv1.JobList
	requireBuildNoError(t, kube.List(t.Context(), &jobs))
	if len(jobs.Items) != 1 || jobs.Items[0].Name != retry.Name {
		t.Fatal("stale recovery recreated canceled Job")
	}
}

func TestBuildCancelThenImportWithoutRecovery(t *testing.T) {
	db := buildTestDB(t)
	targetTestUsers(t, db)
	kube := buildTestClient(t, &interceptor.Funcs{})
	service := NewBuildSubmissionService(db, kube, kube, &buildTestRegistry{})
	job, cm := buildTestObjects("cancel-import", "registry.example/alice/import:v1")
	link := job.Annotations[BuildLinkAnnotation]
	requireBuildNoError(t, service.Submit(t.Context(), 1, "alice", link, job, cm))
	requireBuildNoError(t, service.Cancel(t.Context(), job.Name, job.Namespace))
	requireBuildNoError(t, ImportImage(t.Context(), db, kube, job.Namespace, targetImport(1, link)))
}

func TestBuildSubmissionRestartsBeforeJobCreation(t *testing.T) {
	db := buildTestDB(t)
	kube := buildTestClient(t, &interceptor.Funcs{})
	service := NewBuildSubmissionService(db, kube, kube, &buildTestRegistry{})
	job, cm := buildTestObjects("persisted", "registry.example/alice/persisted:v1")
	job.Annotations[BuildSubmissionAnnotation] = job.Name
	cm.Annotations = map[string]string{BuildSubmissionAnnotation: job.Name}
	payload, err := json.Marshal(buildSubmissionPayload{UserName: "alice", Job: job, ConfigMap: cm})
	requireBuildNoError(t, err)
	row := BuildRecordFromJob(job)
	row.Submission = payload
	requireBuildNoError(t, db.Create(&row).Error)
	requireBuildNoError(t, service.Recover(t.Context()))
	requireUnconfirmedBuilds(t, db, 0)
	created := &batchv1.Job{}
	requireBuildNoError(t, kube.Get(t.Context(), types.NamespacedName{Namespace: job.Namespace, Name: job.Name}, created))
	if created.Annotations[BuildSubmissionAnnotation] != job.Name {
		t.Fatal("recovery changed identity")
	}
}

func TestBuildFastFailureAllowsRetryBeforeReconcile(t *testing.T) {
	db := buildTestDB(t)
	kube := buildTestClient(t, &interceptor.Funcs{})
	service := NewBuildSubmissionService(db, kube, kube, &buildTestRegistry{})
	job, cm := buildTestObjects("fast-failure", "registry.example/alice/fast:v1")
	link := job.Annotations[BuildLinkAnnotation]
	requireBuildNoError(t, service.Submit(t.Context(), 1, "alice", link, job, cm))
	current := &batchv1.Job{}
	requireBuildNoError(t, kube.Get(t.Context(), client.ObjectKeyFromObject(job), current))
	current.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue}}
	requireBuildNoError(t, kube.Status().Update(t.Context(), current))
	retry, retryCM := buildTestObjects("fast-retry", link)
	requireBuildNoError(t, service.Submit(t.Context(), 1, "alice", link, retry, retryCM))
	requireUnconfirmedBuilds(t, db, 0)
}

func TestBuildUncertainCancellationPreservesAttempt(t *testing.T) {
	db := buildTestDB(t)
	fail := true
	kube := buildTestClient(t, &interceptor.Funcs{Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
		if _, ok := obj.(*batchv1.Job); ok && fail {
			return context.DeadlineExceeded
		}
		return c.Create(ctx, obj, opts...)
	}})
	service := NewBuildSubmissionService(db, kube, kube, &buildTestRegistry{})
	job, cm := buildTestObjects("uncertain-cancel", "registry.example/alice/uncertain:v1")
	if err := service.Submit(t.Context(), 1, "alice", job.Annotations[BuildLinkAnnotation], job, cm); err == nil {
		t.Fatal("expected an uncertain submission")
	}
	if err := service.Cancel(t.Context(), job.Name, job.Namespace); err == nil {
		t.Fatal("uncertain cancellation released the target")
	}
	requireUnconfirmedBuilds(t, db, 1)
	fail = false
	requireBuildNoError(t, service.Recover(t.Context()))
	requireBuildNoError(t, service.Cancel(t.Context(), job.Name, job.Namespace))
	requireUnconfirmedBuilds(t, db, 0)
}

func TestBuildRecoveryDoesNotRecreateObservedDeletedJob(t *testing.T) {
	db := buildTestDB(t)
	kube := buildTestClient(t, &interceptor.Funcs{Patch: func(context.Context, client.WithWatch, client.Object, client.Patch, ...client.PatchOption) error {
		return context.DeadlineExceeded
	}})
	service := NewBuildSubmissionService(db, kube, kube, &buildTestRegistry{})
	job, cm := buildTestObjects("observed-deleted", "registry.example/alice/deleted:v1")
	if err := service.Submit(t.Context(), 1, "alice", job.Annotations[BuildLinkAnnotation], job, cm); err == nil {
		t.Fatal("expected unfinished configuration")
	}
	requireBuildNoError(t, db.Model(&model.Kaniko{}).Where("image_pack_name = ?", job.Name).Update("status", model.BuildJobRunning).Error)
	requireBuildNoError(t, kube.Delete(t.Context(), job))
	requireBuildNoError(t, service.Recover(t.Context()))
	requireUnconfirmedBuilds(t, db, 0)
	var jobs batchv1.JobList
	requireBuildNoError(t, kube.List(t.Context(), &jobs))
	if len(jobs.Items) != 0 {
		t.Fatal("configuration recovery recreated a deleted Job")
	}
}

func TestBuildCancelBeforeCreationCleansConfiguration(t *testing.T) {
	db := buildTestDB(t)
	kube := buildTestClient(t, &interceptor.Funcs{})
	service := NewBuildSubmissionService(db, kube, kube, &buildTestRegistry{})
	job, cm := buildTestObjects("prepared-cancel", "registry.example/alice/prepared:v1")
	job.Annotations[BuildSubmissionAnnotation] = job.Name
	cm.Annotations = map[string]string{BuildSubmissionAnnotation: job.Name}
	payload, err := json.Marshal(buildSubmissionPayload{UserName: "alice", Job: job, ConfigMap: cm})
	requireBuildNoError(t, err)
	row := BuildRecordFromJob(job)
	row.Submission = payload
	requireBuildNoError(t, db.Create(&row).Error)
	requireBuildNoError(t, kube.Create(t.Context(), cm))
	requireBuildNoError(t, service.Cancel(t.Context(), job.Name, job.Namespace))
	requireBuildNoError(t, service.Recover(t.Context()))
	requireUnconfirmedBuilds(t, db, 0)
	var maps corev1.ConfigMapList
	requireBuildNoError(t, kube.List(t.Context(), &maps))
	if len(maps.Items) != 0 {
		t.Fatal("canceled preparation left an orphan configuration")
	}
}

func TestBuildCancellationSurvivesFinalDatabaseFailure(t *testing.T) {
	db := buildTestDB(t)
	failFinalUpdate := false
	kube := buildTestClient(t, &interceptor.Funcs{
		Patch: func(context.Context, client.WithWatch, client.Object, client.Patch, ...client.PatchOption) error {
			return context.DeadlineExceeded
		},
		Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
			err := c.Delete(ctx, obj, opts...)
			if _, ok := obj.(*batchv1.Job); ok && err == nil {
				failFinalUpdate = true
			}
			return err
		},
	})
	service := NewBuildSubmissionService(db, kube, kube, &buildTestRegistry{})
	job, cm := buildTestObjects("cancel-db-failure", "registry.example/alice/cancel-db:v1")
	if err := service.Submit(t.Context(), 1, "alice", job.Annotations[BuildLinkAnnotation], job, cm); err == nil {
		t.Fatal("expected unfinished configuration")
	}
	const callback = "test:cancel-final-update"
	requireBuildNoError(t, db.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		if failFinalUpdate && tx.Statement.Table == "kanikos" {
			_ = tx.AddError(bizerr.Internal.DatabaseError.New("Test database failure."))
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Update().Remove(callback) })
	if err := service.Cancel(t.Context(), job.Name, job.Namespace); err == nil {
		t.Fatal("expected final database update failure")
	}
	failFinalUpdate = false
	requireBuildNoError(t, service.Recover(t.Context()))
	requireUnconfirmedBuilds(t, db, 0)
	var jobs batchv1.JobList
	requireBuildNoError(t, kube.List(t.Context(), &jobs))
	if len(jobs.Items) != 0 {
		t.Fatal("recovery recreated a Job after cancellation")
	}
}

func TestBuildCancellationDoesNotDeleteForeignJob(t *testing.T) {
	db := buildTestDB(t)
	kube := buildTestClient(t, &interceptor.Funcs{})
	job, _ := buildTestObjects("foreign-job", "registry.example/bob/image:v1")
	job.Annotations[BuildUserAnnotation] = "2"
	requireBuildNoError(t, kube.Create(t.Context(), job))
	row := model.Kaniko{UserID: 1, ImagePackName: job.Name, NameSpace: job.Namespace,
		ImageLink: "registry.example/alice/image:v1", Status: model.BuildJobInitial}
	requireBuildNoError(t, db.Create(&row).Error)
	service := NewBuildSubmissionService(db, kube, kube, &buildTestRegistry{})
	if err := service.Cancel(t.Context(), job.Name, job.Namespace); err == nil {
		t.Fatal("foreign Job was accepted for cancellation")
	}
	requireBuildNoError(t, kube.Get(t.Context(), client.ObjectKeyFromObject(job), &batchv1.Job{}))
}

func TestBuildRecoveryPayloadIsPrivate(t *testing.T) {
	row := model.Kaniko{Submission: []byte(`{"private":"configuration"}`)}
	encoded, err := json.Marshal(row)
	requireBuildNoError(t, err)
	var object map[string]json.RawMessage
	requireBuildNoError(t, json.Unmarshal(encoded, &object))
	for _, key := range []string{"Submission", "submission"} {
		if _, found := object[key]; found {
			t.Fatal("internal recovery data appeared in the API representation")
		}
	}
}

func requireBuildNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
