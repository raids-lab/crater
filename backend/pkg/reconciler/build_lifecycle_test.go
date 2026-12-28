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
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
)

func TestBuildStatusDistinguishesPodRetries(t *testing.T) {
	reconciler := &BuildKitReconciler{}
	job := &batchv1.Job{Status: batchv1.JobStatus{Failed: 1}}
	if got := reconciler.getJobBuildStatus(t.Context(), job); got != model.BuildJobPending {
		t.Fatalf("retrying Job status=%s", got)
	}
	job.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue}}
	if got := reconciler.getJobBuildStatus(t.Context(), job); got != model.BuildJobFailed {
		t.Fatalf("failed Job status=%s", got)
	}
}

func TestBuildReconcilePreservesCancellationAndInitialRecord(t *testing.T) {
	db := buildLifecycleDB(t)
	row := model.Kaniko{ImagePackName: "canceled", NameSpace: ImageSpace, ImageLink: "registry.example/cancel:v1", Status: model.BuildJobCanceled}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	scheme := runtime.NewScheme()
	if err := batchv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: row.ImagePackName, Namespace: ImageSpace, Labels: map[string]string{"app": "image-create"}}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(job).Build()
	reconciler := &BuildKitReconciler{Client: kube}
	if _, err := reconciler.Reconcile(t.Context(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(job)}); err != nil {
		t.Fatal(err)
	}
	stale := row
	stale.Status = model.BuildJobInitial
	if err := reconciler.updateKanikoStatus(t.Context(), &stale, model.BuildJobRunning); err == nil {
		t.Fatal("stale update was accepted")
	}
	if err := db.First(&row, row.ID).Error; err != nil {
		t.Fatal(err)
	}
	if row.Status != model.BuildJobCanceled {
		t.Fatal("canceled build was reactivated")
	}
	initial := model.Kaniko{ImagePackName: "initial", NameSpace: ImageSpace, ImageLink: "registry.example/initial:v1", Status: model.BuildJobInitial, Submission: []byte(`{}`)}
	if err := db.Create(&initial).Error; err != nil {
		t.Fatal(err)
	}
	result, err := reconciler.handleJobNotFound(t.Context(), initial.ImagePackName)
	if err != nil {
		t.Fatal(err)
	}
	if result.RequeueAfter <= 0 {
		t.Fatal("initial submission was not deferred")
	}
	if err := db.First(&initial, initial.ID).Error; err != nil {
		t.Fatal(err)
	}
	if initial.Status != model.BuildJobInitial {
		t.Fatal("initial submission was canceled before creation")
	}
}

func buildLifecycleDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	if err := db.AutoMigrate(&model.User{}, &model.Kaniko{}); err != nil {
		t.Fatal(err)
	}
	if query.Q.Available() {
		previous := query.Q.DB()
		t.Cleanup(func() { query.SetDefault(previous) })
	}
	query.SetDefault(db)
	return db
}
