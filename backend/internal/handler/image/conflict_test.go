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
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	imageservice "github.com/raids-lab/crater/internal/service/image"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/imageregistry"
	"github.com/raids-lab/crater/pkg/packer"
)

type stubImageRegistry struct {
	imageregistry.ImageRegistryInterface
	deletedLinks         []string
	checkOrCreateCalled  int
	deleteImageCallError error
}

func (s *stubImageRegistry) CheckOrCreateProjectForUser(_ context.Context, _ string) error {
	s.checkOrCreateCalled++
	return nil
}

func (s *stubImageRegistry) DeleteImageFromProject(_ context.Context, fullImageURL string) error {
	s.deletedLinks = append(s.deletedLinks, fullImageURL)
	return s.deleteImageCallError
}

func setupImageConflictTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Kaniko{}, &model.Image{}); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	query.SetDefault(db)

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql database: %v", err)
	}
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})

	return db
}

func newTestBatchScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := batchv1.AddToScheme(scheme); err != nil {
		t.Fatalf("add batch scheme: %v", err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("add core scheme: %v", err)
	}
	return scheme
}

func TestBuildHandlersRebuildWithOtherUserUpload(t *testing.T) {
	for _, buildType := range []string{"dockerfile", "envd"} {
		t.Run(buildType, func(t *testing.T) {
			db := setupImageConflictTestDB(t)
			gin.SetMode(gin.TestMode)
			seedUploadTestUsers(t, db)
			targetLink := fmt.Sprintf("%s/user-alice/myimg:v1", config.GetConfig().Registry.Harbor.Server)
			build := model.Kaniko{
				UserID:        1,
				ImagePackName: "alice-original-build",
				ImageLink:     targetLink,
				NameSpace:     UserNameSpace,
				Status:        model.BuildJobFinished,
				BuildSource:   model.Dockerfile,
			}
			if err := db.Create(&build).Error; err != nil {
				t.Fatalf("create original build: %v", err)
			}
			if err := db.Create(&model.Image{
				UserID: 1, ImageLink: targetLink, ImagePackName: &build.ImagePackName,
				ImageSource: model.ImageCreateType, TaskType: model.JobTypeCustom,
			}).Error; err != nil {
				t.Fatalf("create original built image: %v", err)
			}

			reg := &stubImageRegistry{}
			kube := fake.NewClientBuilder().WithScheme(newTestBatchScheme(t)).Build()
			pkr := packer.GetImagePackerMgr(kube, imageservice.NewBuildSubmissionService(db, kube, kube, reg))
			mgr := &ImagePackMgr{imageRegistry: reg, imagePacker: pkr, resolvePlatforms: resolveConflictTestImage}
			imported := postUploadImageForTest(t, mgr, 2, "bob", &UploadImageRequest{ImageLink: targetLink})
			if imported.Code != http.StatusOK {
				t.Fatalf("import another user's image: status=%d, body=%s", imported.Code, imported.Body.String())
			}
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			if ok, msg := mgr.deleteKaniko(ctx, &build); !ok || msg != "" {
				t.Fatalf("delete original build: success=%t, message=%s", ok, msg)
			}
			var importedCount int64
			if err := db.Model(&model.Image{}).Where("user_id = ? AND image_link = ?", 2, targetLink).
				Count(&importedCount).Error; err != nil || importedCount != 1 {
				t.Fatalf("other user's import should remain: count=%d, error=%v", importedCount, err)
			}

			rec := httptest.NewRecorder()
			ctx, _ = gin.CreateTestContext(rec)
			ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/images/"+buildType, http.NoBody)
			util.SetJWTContext(ctx, util.JWTMessage{UserID: 1, Username: "alice"})
			if buildType == "dockerfile" {
				mgr.buildFromDockerfile(ctx, &DockerfileBuildData{
					BaseImage: "registry.example/base/ubuntu:22.04", Dockerfile: "FROM registry.example/base/ubuntu:22.04",
					ImageName: "myimg", ImageTag: "v1", UserName: "alice", UserID: 1,
					BuildSource: model.Dockerfile, Archs: []string{"linux/amd64"},
				})
			} else {
				mgr.buildFromEnvd(ctx, &EnvdBuildData{
					Envd: "def build(): pass", ImageName: "myimg", ImageTag: "v1", UserName: "alice", UserID: 1,
					BuildSource: model.EnvdRaw, Archs: []string{"linux/amd64"},
				})
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("rebuild status=%d, want 200, body=%s", rec.Code, rec.Body.String())
			}
			var jobs batchv1.JobList
			if err := kube.List(context.Background(), &jobs); err != nil || len(jobs.Items) != 1 {
				t.Fatalf("expected one submitted Job, got %d: %v", len(jobs.Items), err)
			}
		})
	}
}

func TestBuildHandlersRejectDuplicateImageLink(t *testing.T) {
	db := setupImageConflictTestDB(t)
	gin.SetMode(gin.TestMode)

	harborServer := config.GetConfig().Registry.Harbor.Server
	existingLink := fmt.Sprintf("%s/user-alice/myimg:v1", harborServer)
	if err := db.Create(&model.Kaniko{
		UserID:        1,
		ImagePackName: "existing-build",
		ImageLink:     existingLink,
		NameSpace:     UserNameSpace,
		Status:        model.BuildJobFinished,
		BuildSource:   model.Dockerfile,
	}).Error; err != nil {
		t.Fatalf("create existing kaniko: %v", err)
	}

	reg := &stubImageRegistry{}
	kube := fake.NewClientBuilder().WithScheme(newTestBatchScheme(t)).Build()
	pkr := packer.GetImagePackerMgr(kube, imageservice.NewBuildSubmissionService(db, kube, kube, reg))
	mgr := &ImagePackMgr{
		imageRegistry: reg,
		imagePacker:   pkr,
	}

	// Dockerfile build conflict
	rec1 := httptest.NewRecorder()
	ctx1, _ := gin.CreateTestContext(rec1)
	ctx1.Request = httptest.NewRequest(http.MethodPost, "/v1/images/dockerfile", http.NoBody)
	util.SetJWTContext(ctx1, util.JWTMessage{
		UserID:            1,
		Username:          "alice",
		RoleAccount:       model.RoleUser,
		RolePlatform:      model.RoleUser,
		AccountAccessMode: model.AccessModeRW,
		PublicAccessMode:  model.AccessModeRO,
	})
	mgr.buildFromDockerfile(ctx1, &DockerfileBuildData{
		BaseImage:   "registry.example/base/ubuntu:22.04",
		Description: "dup dockerfile",
		Dockerfile:  "FROM registry.example/base/ubuntu:22.04",
		ImageName:   "myimg",
		ImageTag:    "v1",
		UserName:    "alice",
		UserID:      1,
		BuildSource: model.Dockerfile,
		Archs:       []string{"linux/amd64"},
	})
	if rec1.Code != http.StatusConflict {
		t.Fatalf("dockerfile build status = %d, want %d, body=%s", rec1.Code, http.StatusConflict, rec1.Body.String())
	}
	var resp1 resputil.Response[any]
	if err := json.Unmarshal(rec1.Body.Bytes(), &resp1); err != nil {
		t.Fatalf("unmarshal dockerfile response: %v", err)
	}
	if resp1.Code != bizerr.Conflict.ResourceAlreadyExists {
		t.Fatalf("dockerfile error code = %d, want %d", resp1.Code, bizerr.Conflict.ResourceAlreadyExists)
	}

	// Envd build conflict
	rec2 := httptest.NewRecorder()
	ctx2, _ := gin.CreateTestContext(rec2)
	ctx2.Request = httptest.NewRequest(http.MethodPost, "/v1/images/envd", http.NoBody)
	mgr.buildFromEnvd(ctx2, &EnvdBuildData{
		Description: "dup envd",
		Envd:        "def build(): pass",
		ImageName:   "myimg",
		ImageTag:    "v1",
		UserName:    "alice",
		UserID:      1,
		BuildSource: model.EnvdRaw,
		Archs:       []string{"linux/amd64"},
	})
	if rec2.Code != http.StatusConflict {
		t.Fatalf("envd build status = %d, want %d, body=%s", rec2.Code, http.StatusConflict, rec2.Body.String())
	}
	var jobs batchv1.JobList
	if err := kube.List(context.Background(), &jobs); err != nil {
		t.Fatal(err)
	}
	if reg.checkOrCreateCalled != 0 || len(jobs.Items) != 0 {
		t.Fatal("duplicate admission caused external side effects")
	}
}

func postUploadImageForTest(
	t *testing.T,
	mgr *ImagePackMgr,
	userID uint,
	username string,
	req any,
) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal upload request: %v", err)
	}
	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/images/image", bytes.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	util.SetJWTContext(ctx, util.JWTMessage{
		UserID:            userID,
		Username:          username,
		RoleAccount:       model.RoleUser,
		RolePlatform:      model.RoleUser,
		AccountAccessMode: model.AccessModeRW,
		PublicAccessMode:  model.AccessModeRO,
	})
	mgr.UserUploadImage(ctx)
	return rec
}

func seedUploadTestUsers(t *testing.T, db *gorm.DB) {
	t.Helper()
	users := []model.User{
		{Model: gorm.Model{ID: 1}, Name: "alice", Nickname: "Alice", Role: model.RoleUser, Status: model.StatusActive, Space: "/tmp/alice"},
		{Model: gorm.Model{ID: 2}, Name: "bob", Nickname: "Bob", Role: model.RoleUser, Status: model.StatusActive, Space: "/tmp/bob"},
	}
	for i := range users {
		if err := db.Create(&users[i]).Error; err != nil {
			t.Fatalf("create user %s: %v", users[i].Name, err)
		}
	}
}

func resolveConflictTestImage(_ context.Context, ref string) (imageregistry.ResolvedImage, error) {
	return imageregistry.ResolvedImage{ImageLink: ref, Archs: []string{"linux/amd64"}}, nil
}

func TestUserUploadImageRejectsDuplicatesAndPreservesTenantIsolation(t *testing.T) {
	db := setupImageConflictTestDB(t)
	gin.SetMode(gin.TestMode)
	seedUploadTestUsers(t, db)

	mgr := &ImagePackMgr{resolvePlatforms: resolveConflictTestImage}
	const sharedUploadLink = "docker.io/pytorch/pytorch:2.4.0"

	// 1. Alice uploads image for the first time.
	rec := postUploadImageForTest(t, mgr, 1, "alice", &UploadImageRequest{
		ImageLink:   sharedUploadLink,
		TaskType:    model.JobTypeCustom,
		Description: "first description",
		Tags:        []string{"PyTorch"},
		Archs:       []string{"linux/amd64"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("first upload status = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}
	var firstImage model.Image
	if err := db.Where("user_id = ? AND image_link = ?", 1, sharedUploadLink).First(&firstImage).Error; err != nil {
		t.Fatalf("query first uploaded image: %v", err)
	}

	// 2. Neither omitted fields nor replacement metadata may change an existing image.
	for _, tc := range []struct {
		name    string
		request any
	}{
		{
			name: "frontend omits task type and architectures",
			request: map[string]any{
				"imageLink": sharedUploadLink, "description": "replacement description", "tags": []string{"Jupyter"},
			},
		},
		{
			name: "replacement metadata is also rejected",
			request: &UploadImageRequest{
				ImageLink: sharedUploadLink, TaskType: model.JobTypeJupyter, Description: "replacement description",
				Tags: []string{"Jupyter"}, Archs: []string{"linux/amd64", "linux/arm64"},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := postUploadImageForTest(t, mgr, 1, "alice", tc.request)
			if rec.Code != http.StatusConflict {
				t.Fatalf("duplicate upload status = %d, want 409, body=%s", rec.Code, rec.Body.String())
			}
			var response resputil.Response[any]
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatalf("decode duplicate response: %v", err)
			}
			if response.Code != bizerr.Conflict.ResourceAlreadyExists {
				t.Fatalf("duplicate code = %d, want %d", response.Code, bizerr.Conflict.ResourceAlreadyExists)
			}
			var images []model.Image
			if err := db.Where("user_id = ? AND image_link = ?", 1, sharedUploadLink).Find(&images).Error; err != nil {
				t.Fatalf("query existing image: %v", err)
			}
			if len(images) != 1 || !reflect.DeepEqual(images[0], firstImage) {
				t.Fatalf("duplicate upload changed existing image: got %+v, want %+v", images, firstImage)
			}
		})
	}

	// 3. Bob uploading the same public link creates Bob's own record.
	rec = postUploadImageForTest(t, mgr, 2, "bob", &UploadImageRequest{
		ImageLink:   sharedUploadLink,
		TaskType:    model.JobTypeCustom,
		Description: "bob image",
		Tags:        []string{"PyTorch"},
		Archs:       []string{"linux/amd64"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("bob upload status = %d, want 200", rec.Code)
	}
	var totalCount int64
	if err := db.Model(&model.Image{}).Where("image_link = ?", sharedUploadLink).Count(&totalCount).Error; err != nil {
		t.Fatalf("count shared link images: %v", err)
	}
	if totalCount != 2 {
		t.Fatalf("expected 2 total records (alice + bob), got %d", totalCount)
	}
}

func TestUserUploadImageAllowsReimportAfterSoftDelete(t *testing.T) {
	db := setupImageConflictTestDB(t)
	gin.SetMode(gin.TestMode)
	seedUploadTestUsers(t, db)
	mgr := &ImagePackMgr{resolvePlatforms: resolveConflictTestImage}
	const imageLink = "registry.example/user-alice/reimport:v1"
	original := model.Image{UserID: 1, ImageLink: imageLink, ImageSource: model.ImageUploadType, TaskType: model.JobTypeCustom}
	if err := db.Create(&original).Error; err != nil {
		t.Fatalf("create original image: %v", err)
	}
	if err := db.Delete(&original).Error; err != nil {
		t.Fatalf("soft-delete original image: %v", err)
	}
	rec := postUploadImageForTest(t, mgr, 1, "alice", &UploadImageRequest{
		ImageLink: imageLink, Description: "reimported image", TaskType: model.JobTypeJupyter,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("reimport status = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}
	var images []model.Image
	if err := db.Unscoped().Where("user_id = ? AND image_link = ?", 1, imageLink).Order("id").Find(&images).Error; err != nil {
		t.Fatalf("query image history: %v", err)
	}
	if len(images) != 2 || images[0].ID != original.ID || !images[0].DeletedAt.Valid || images[1].DeletedAt.Valid {
		t.Fatalf("expected preserved deleted record and one new active record, got %+v", images)
	}
}

func TestUserUploadImageRejectsBuiltImageConflict(t *testing.T) {
	db := setupImageConflictTestDB(t)
	gin.SetMode(gin.TestMode)
	seedUploadTestUsers(t, db)

	mgr := &ImagePackMgr{resolvePlatforms: resolveConflictTestImage}
	builtPackName := "alice-abc12"
	const builtLink = "registry.example/user-alice/custom:v1"
	if err := db.Create(&model.Image{
		UserID:        1,
		ImageLink:     builtLink,
		ImagePackName: &builtPackName,
		TaskType:      model.JobTypeCustom,
		ImageSource:   model.ImageCreateType,
		Tags:          datatypes.NewJSONType([]string{"CUDA"}),
		Archs:         datatypes.NewJSONType([]string{"linux/amd64"}),
	}).Error; err != nil {
		t.Fatalf("create built image: %v", err)
	}

	rec := postUploadImageForTest(t, mgr, 1, "alice", &UploadImageRequest{
		ImageLink:   builtLink,
		TaskType:    model.JobTypeCustom,
		Description: "attempt overwrite built image",
		Tags:        []string{"CUDA"},
		Archs:       []string{"linux/amd64"},
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("upload conflicting with built image status = %d, want %d, body=%s", rec.Code, http.StatusConflict, rec.Body.String())
	}
	var conflictResp resputil.Response[any]
	if err := json.Unmarshal(rec.Body.Bytes(), &conflictResp); err != nil {
		t.Fatalf("unmarshal conflict response: %v", err)
	}
	if conflictResp.Code != bizerr.Conflict.ResourceAlreadyExists {
		t.Fatalf("conflict error code = %d, want %d", conflictResp.Code, bizerr.Conflict.ResourceAlreadyExists)
	}
}

func TestDeleteKanikoSkipsHarborUntilLastFinishedReference(t *testing.T) {
	db := setupImageConflictTestDB(t)
	gin.SetMode(gin.TestMode)

	const sharedLink = "registry.example/user-alice/legacy-dup:v1"
	pack1 := "alice-dup-1"
	pack2 := "alice-dup-2"

	k1 := model.Kaniko{
		UserID:        1,
		ImagePackName: pack1,
		ImageLink:     sharedLink,
		NameSpace:     UserNameSpace,
		Status:        model.BuildJobFinished,
		BuildSource:   model.Dockerfile,
	}
	k2 := model.Kaniko{
		UserID:        1,
		ImagePackName: pack2,
		ImageLink:     sharedLink,
		NameSpace:     UserNameSpace,
		Status:        model.BuildJobFinished,
		BuildSource:   model.Dockerfile,
	}
	if err := db.Create(&k1).Error; err != nil {
		t.Fatalf("create k1: %v", err)
	}
	if err := db.Create(&k2).Error; err != nil {
		t.Fatalf("create k2: %v", err)
	}
	for _, packName := range []string{pack1, pack2} {
		name := packName
		if err := db.Create(&model.Image{
			UserID:        1,
			ImageLink:     sharedLink,
			ImagePackName: &name,
			TaskType:      model.JobTypeCustom,
			ImageSource:   model.ImageCreateType,
		}).Error; err != nil {
			t.Fatalf("create image %s: %v", packName, err)
		}
	}

	reg := &stubImageRegistry{}
	mgr := &ImagePackMgr{imageRegistry: reg}

	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/images/remove", http.NoBody)

	// Deleting the first duplicate must NOT delete the Harbor artifact.
	ok, errMsg := mgr.deleteKaniko(ctx, &k1)
	if !ok || errMsg != "" {
		t.Fatalf("delete k1 failed: ok=%v errMsg=%q", ok, errMsg)
	}
	if len(reg.deletedLinks) != 0 {
		t.Fatalf("expected Harbor deletion to be skipped while k2 exists, got deletedLinks=%v", reg.deletedLinks)
	}

	// Deleting the last remaining finished build MUST delete the Harbor artifact once.
	ok, errMsg = mgr.deleteKaniko(ctx, &k2)
	if !ok || errMsg != "" {
		t.Fatalf("delete k2 failed: ok=%v errMsg=%q", ok, errMsg)
	}
	if len(reg.deletedLinks) != 1 || reg.deletedLinks[0] != sharedLink {
		t.Fatalf("expected Harbor deletion once for %q, got deletedLinks=%v", sharedLink, reg.deletedLinks)
	}
}
