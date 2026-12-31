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
	"reflect"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
)

func targetTestUsers(t *testing.T, db *gorm.DB) {
	t.Helper()
	users := []model.User{
		{Model: gorm.Model{ID: 1}, Name: "alice", Nickname: "Alice", Role: model.RoleUser, Status: model.StatusActive, Space: "/tmp/alice"},
		{Model: gorm.Model{ID: 2}, Name: "bob", Nickname: "Bob", Role: model.RoleUser, Status: model.StatusActive, Space: "/tmp/bob"},
	}
	for index := range users {
		requireBuildNoError(t, db.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "id"}}, DoNothing: true,
		}).Create(&users[index]).Error)
	}
}

func targetImport(user uint, link string) *model.Image {
	return &model.Image{UserID: user, ImageLink: link, ImageSource: model.ImageUploadType, TaskType: model.JobTypeCustom}
}

func requireTargetConflict(t *testing.T, err error) {
	t.Helper()
	business, ok := bizerr.FromError(err)
	if !ok || business.Code != bizerr.Conflict.ResourceAlreadyExists {
		t.Fatalf("want40901, got %v", err)
	}
}

func TestImportImageBuildOccupancy(t *testing.T) {
	for _, tc := range []struct {
		name       string
		owner      uint
		state      model.BuildStatus
		submission bool
		blocked    bool
	}{
		{"prepared own submission", 1, "", true, true},
		{"other owner's submission", 2, "", true, false},
		{"own initial build", 1, model.BuildJobInitial, false, true},
		{"own pending build", 1, model.BuildJobPending, false, true},
		{"own running build", 1, model.BuildJobRunning, false, true},
		{"other owner's running build", 2, model.BuildJobRunning, false, false},
		{"own failed build", 1, model.BuildJobFailed, false, false},
		{"own canceled build", 1, model.BuildJobCanceled, false, false},
		{"own finished build with image removed", 1, model.BuildJobFinished, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := buildTestDB(t)
			targetTestUsers(t, db)
			const link = "registry.example/alice/target:v1"
			if tc.submission {
				requireBuildNoError(t, db.Create(&model.Kaniko{UserID: tc.owner, ImageLink: link, ImagePackName: "pending", NameSpace: "builds", Status: model.BuildJobInitial, Submission: []byte(`{}`)}).Error)
			} else {
				requireBuildNoError(t, db.Create(&model.Kaniko{UserID: tc.owner, ImageLink: link, ImagePackName: "build", NameSpace: "builds", Status: tc.state}).Error)
			}
			err := ImportImage(context.Background(), db, nil, "builds", targetImport(1, link))
			if tc.blocked {
				requireTargetConflict(t, err)
			} else {
				requireBuildNoError(t, err)
			}
		})
	}
}

func TestImportImageChecksLegacyJobOwner(t *testing.T) {
	for _, owner := range []string{"1", "2"} {
		t.Run(owner, func(t *testing.T) {
			db := buildTestDB(t)
			targetTestUsers(t, db)
			job, _ := buildTestObjects("legacy", "registry.example/alice/legacy:v1")
			job.Annotations[BuildUserAnnotation] = owner
			kube := buildTestClient(t, &interceptor.Funcs{})
			requireBuildNoError(t, kube.Create(context.Background(), job))
			err := ImportImage(context.Background(), db, kube, "builds", targetImport(1, job.Annotations[BuildLinkAnnotation]))
			if owner == "1" {
				requireTargetConflict(t, err)
			} else {
				requireBuildNoError(t, err)
			}
		})
	}
}

func TestPublishBuildStoresDigestUnlessCanceled(t *testing.T) {
	db := buildTestDB(t)
	targetTestUsers(t, db)
	digest := "sha256:" + strings.Repeat("a", 64)
	build := model.Kaniko{UserID: 1, ImageLink: "registry.example/alice/demo:v1", ImagePackName: "demo", Status: model.BuildJobRunning}
	requireBuildNoError(t, db.Create(&build).Error)
	build.PublishedDigest = &digest
	build.Size = 1024
	requireBuildNoError(t, PublishBuild(context.Background(), db, &build))
	var published model.Kaniko
	requireBuildNoError(t, db.First(&published, build.ID).Error)
	if published.Status != model.BuildJobFinished || published.Size != build.Size ||
		published.PublishedDigest == nil || *published.PublishedDigest != digest {
		t.Fatalf("missing build result: %+v", published)
	}

	canceled := model.Kaniko{UserID: 1, ImageLink: "registry.example/alice/demo:v2", ImagePackName: "canceled", Status: model.BuildJobRunning}
	requireBuildNoError(t, db.Create(&canceled).Error)
	requireBuildNoError(t, db.Model(&model.Kaniko{}).Where("id = ?", canceled.ID).Update("status", model.BuildJobCanceled).Error)
	canceled.PublishedDigest = &digest
	requireBuildNoError(t, PublishBuild(context.Background(), db, &canceled))
	var stored model.Kaniko
	requireBuildNoError(t, db.First(&stored, canceled.ID).Error)
	var count int64
	requireBuildNoError(t, db.Model(&model.Image{}).Where("image_pack_name = ?", canceled.ImagePackName).Count(&count).Error)
	if stored.Status != model.BuildJobCanceled || stored.PublishedDigest != nil || count != 0 {
		t.Fatal("a stale publication overwrote a cancellation")
	}
}

func TestPublishBuildPreservesDeletionAndNewImport(t *testing.T) {
	db := buildTestDB(t)
	targetTestUsers(t, db)
	build := &model.Kaniko{UserID: 1, ImageLink: "registry.example/alice/published:v1", ImagePackName: "original", Status: model.BuildJobFinished}
	requireBuildNoError(t, PublishBuild(context.Background(), db, build))
	var original model.Image
	requireBuildNoError(t, db.First(&original).Error)
	requireBuildNoError(t, db.AutoMigrate(&model.ImageUser{}, &model.ImageAccount{}))
	requireBuildNoError(t, db.Create(&model.ImageUser{ImageID: original.ID, UserID: 2}).Error)
	requireBuildNoError(t, db.Delete(&original).Error)
	imported := targetImport(1, build.ImageLink)
	requireBuildNoError(t, ImportImage(context.Background(), db, nil, "builds", imported))
	var before model.Image
	requireBuildNoError(t, db.First(&before, imported.ID).Error)
	requireBuildNoError(t, PublishBuild(context.Background(), db, build))
	var images []model.Image
	requireBuildNoError(t, db.Find(&images).Error)
	if len(images) != 1 || !reflect.DeepEqual(images[0], before) {
		t.Fatal("replay restored a deleted image or changed the new import")
	}
	visible, _ := VisibleQuery(context.Background(), query.Use(db), 2, 0, false, "")
	var shared []model.Image
	requireBuildNoError(t, visible.Find(&shared).Error)
	if len(shared) != 0 {
		t.Fatal("new import inherited the deleted image's shared access")
	}
}

func TestPublishBuildRejectsExistingImport(t *testing.T) {
	db := buildTestDB(t)
	targetTestUsers(t, db)
	image := targetImport(1, "registry.example/alice/occupied:v1")
	requireBuildNoError(t, ImportImage(context.Background(), db, nil, "builds", image))
	build := &model.Kaniko{UserID: 1, ImageLink: image.ImageLink, ImagePackName: "legacy-build", Status: model.BuildJobFinished}
	requireTargetConflict(t, PublishBuild(context.Background(), db, build))
	var current model.Image
	requireBuildNoError(t, db.First(&current, image.ID).Error)
	if current.ImagePackName != nil || current.ImageSource != model.ImageUploadType {
		t.Fatal("publication replaced the import")
	}
}

func TestImageBuildSnapshotWithoutConfigMap(t *testing.T) {
	db := buildTestDB(t)
	targetTestUsers(t, db)
	kube := buildTestClient(t, &interceptor.Funcs{})
	service := NewBuildSubmissionService(db, kube, kube, &buildTestRegistry{})
	job, _ := buildTestObjects("snapshot", "registry.example/alice/snapshot:v1")
	job.Annotations["build-data/Source"] = string(model.Snapshot)
	requireBuildNoError(t, service.Submit(context.Background(), 1, "alice", job.Annotations[BuildLinkAnnotation], job, nil))
	requireBuildNoError(t, service.Recover(context.Background()))
	var count int64
	requireBuildNoError(t, db.Model(&model.Kaniko{}).Where("submission IS NOT NULL").Count(&count).Error)
	var jobs batchv1.JobList
	var maps corev1.ConfigMapList
	requireBuildNoError(t, kube.List(context.Background(), &jobs, client.InNamespace("builds")))
	requireBuildNoError(t, kube.List(context.Background(), &maps, client.InNamespace("builds")))
	if count != 0 || len(jobs.Items) != 1 || len(maps.Items) != 0 {
		t.Fatal("snapshot submission changed its Job or required a ConfigMap")
	}
}

func TestImportImageAllowsSameLinkAcrossUsers(t *testing.T) {
	db := buildTestDB(t)
	targetTestUsers(t, db)
	const link = "registry.example/shared/owners:v1"
	requireBuildNoError(t, ImportImage(context.Background(), db, nil, "builds", targetImport(1, link)))
	requireBuildNoError(t, ImportImage(context.Background(), db, nil, "builds", targetImport(2, link)))
}

func TestImportAndPublicationPreserveHistoricalDuplicates(t *testing.T) {
	db := buildTestDB(t)
	targetTestUsers(t, db)
	requireBuildNoError(t, db.AutoMigrate(&model.ImageUser{}, &model.ImageAccount{}))
	const link = "registry.example/alice/history:v1"
	first, second := targetImport(1, link), targetImport(1, link)
	first.TaskType = model.JobTypeJupyter
	description := "different metadata"
	second.Description = &description
	second.IsPublic = true
	requireBuildNoError(t, db.Create(first).Error)
	requireBuildNoError(t, db.Create(second).Error)
	grant := model.ImageUser{ImageID: first.ID, UserID: 2}
	revoked := model.ImageUser{ImageID: second.ID, UserID: 2}
	requireBuildNoError(t, db.Create(&grant).Error)
	requireBuildNoError(t, db.Create(&revoked).Error)
	requireBuildNoError(t, db.Delete(&revoked).Error)
	var before []model.Image
	var grantsBefore []model.ImageUser
	requireBuildNoError(t, db.Order("id").Find(&before).Error)
	requireBuildNoError(t, db.Unscoped().Order("id").Find(&grantsBefore).Error)
	requireTargetConflict(t, ImportImage(context.Background(), db, nil, "builds", targetImport(1, link)))
	build := model.Kaniko{UserID: 1, ImageLink: link, ImagePackName: "legacy", Status: model.BuildJobFinished}
	requireTargetConflict(t, PublishBuild(context.Background(), db, &build))
	requireBuildNoError(t, ImportImage(context.Background(), db, nil, "builds", targetImport(1, "registry.example/alice/new:v1")))
	var after []model.Image
	var grantsAfter []model.ImageUser
	requireBuildNoError(t, db.Where("image_link = ?", link).Order("id").Find(&after).Error)
	requireBuildNoError(t, db.Unscoped().Order("id").Find(&grantsAfter).Error)
	if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(grantsBefore, grantsAfter) {
		t.Fatal("new writes modified historical metadata or grants")
	}
}
