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
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/imageregistry"
)

const uploadImagePath = "/api/v1/images/image"

func TestImageUploadUsesVerifiedArchitectures(t *testing.T) {
	for _, tc := range []struct {
		name          string
		hint          []string
		resolveErr    error
		architectures []string
		wantStatus    int
	}{
		{
			name: "no client architecture", architectures: []string{"linux/arm64"},
			wantStatus: http.StatusOK,
		},
		{
			name: "ignores conflicting client architecture", hint: []string{"linux/amd64"},
			architectures: []string{"linux/arm64"}, wantStatus: http.StatusOK,
		},
		{
			name: "private registry architecture stays unknown", hint: []string{"linux/amd64"},
			resolveErr: imageregistry.ErrRegistryUnauthorized, architectures: []string{}, wantStatus: http.StatusOK,
		},
		{
			name: "invalid reference", resolveErr: imageregistry.ErrInvalidImageReference, wantStatus: http.StatusBadRequest,
		},
		{
			name: "image not found", resolveErr: imageregistry.ErrImageNotFound, wantStatus: http.StatusNotFound,
		},
		{
			name: "unsupported platform", resolveErr: imageregistry.ErrNoSupportedPlatforms, wantStatus: http.StatusBadRequest,
		},
		{
			name: "ambiguous platforms", resolveErr: imageregistry.ErrAmbiguousPlatforms, wantStatus: http.StatusBadRequest,
		},
		{
			name: "registry unavailable", resolveErr: imageregistry.ErrRegistryUnavailable, wantStatus: http.StatusServiceUnavailable,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupImageUploadDB(t)
			const link = "harbor.example.test:4443/proxy/library/example:v1"
			resolved := imageregistry.ResolvedImage{
				ImageLink: "harbor.example.test:4443/proxy/library/example@sha256:" + strings.Repeat("a", 64),
				Archs:     []string{"linux/arm64"},
			}
			probes := 0
			router := imageUploadRouter(&ImagePackMgr{resolvePlatforms: func(_ context.Context, reference string) (imageregistry.ResolvedImage, error) {
				probes++
				if reference != link {
					t.Fatalf("resolve reference = %q, want final registry reference %q", reference, link)
				}
				return resolved, tc.resolveErr
			}})
			values := map[string]any{
				"imageLink": link, "description": "example", "tags": []string{"test"},
			}
			if tc.hint != nil {
				values["archs"] = tc.hint
			}
			response := postImageUpload(t, router, values)
			if probes != 1 || response.Code != tc.wantStatus {
				t.Fatalf("probes=%d response=%d %s, want %d", probes, response.Code, response.Body, tc.wantStatus)
			}
			var rows []model.Image
			if err := db.Find(&rows).Error; err != nil {
				t.Fatal(err)
			}
			if tc.wantStatus != http.StatusOK {
				if len(rows) != 0 {
					t.Fatalf("failed registration wrote rows: %+v", rows)
				}
				return
			}
			if len(rows) != 1 || rows[0].ImageLink != link || !reflect.DeepEqual(rows[0].Archs.Data(), tc.architectures) {
				t.Fatalf("unexpected image registration: %+v, want original reference with %v", rows, tc.architectures)
			}

			images := listUploadTestAvailableImages(t, router)
			if len(images) != 1 || images[0].ImageLink != link || !reflect.DeepEqual(images[0].Archs, tc.architectures) {
				t.Fatalf("unexpected available images: %+v", images)
			}
		})
	}
}

func TestImageUploadReturnsWriteErrors(t *testing.T) {
	db := setupImageUploadDB(t)
	err := db.Callback().Create().Before("gorm:create").Register("test:fail_image_upload", func(tx *gorm.DB) {
		if tx.Statement.Table == "images" {
			_ = tx.AddError(gorm.ErrInvalidTransaction)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	router := imageUploadRouter(&ImagePackMgr{resolvePlatforms: func(context.Context, string) (imageregistry.ResolvedImage, error) {
		return imageregistry.ResolvedImage{Archs: []string{"linux/arm64"}}, nil
	}})
	response := postImageUpload(t, router, map[string]any{"imageLink": "registry.example.test/team/image:v1"})
	if response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), "Failed to coordinate the image target") {
		t.Fatalf("write failure returned %d %s", response.Code, response.Body)
	}
	if images := listUploadTestAvailableImages(t, router); len(images) != 0 {
		t.Fatalf("failed write produced available images: %+v", images)
	}
}

func TestImageDirectoryShowsHistoricalUnknownArchitecture(t *testing.T) {
	db := setupImageUploadDB(t)
	const known = "registry.example.test/team/known:v1"
	const unknown = "registry.example.test/team/unknown:v1"
	records := []model.Image{
		{UserID: 1, ImageLink: known, ImageSource: model.ImageUploadType, Archs: datatypes.NewJSONType([]string{"linux/arm64"})},
		{UserID: 1, ImageLink: unknown, ImageSource: model.ImageUploadType},
	}
	if err := db.Create(&records).Error; err != nil {
		t.Fatal(err)
	}
	router := imageUploadRouter(&ImagePackMgr{})
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, uploadImagePath, http.NoBody))
	var listed resputil.Response[ListImageResponse]
	if err := json.Unmarshal(resp.Body.Bytes(), &listed); resp.Code != http.StatusOK || err != nil {
		t.Fatalf("directory returned %d %s (%v)", resp.Code, resp.Body, err)
	}
	want := map[string][]string{known: {"linux/arm64"}, unknown: {}}
	for _, directory := range [][]*ImageInfo{listed.Data.ImageInfoList, listUploadTestAvailableImages(t, router)} {
		got := make(map[string][]string, len(directory))
		for _, info := range directory {
			got[info.ImageLink] = info.Archs
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("directory architectures = %#v, want %#v", got, want)
		}
	}

	payload, err := json.Marshal(UpdateImageArchRequest{ID: records[1].ID, Archs: []string{"linux/amd64"}})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/images/arch", bytes.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	updated := httptest.NewRecorder()
	router.ServeHTTP(updated, request)
	if updated.Code != http.StatusOK {
		t.Fatalf("manual architecture edit returned %d %s", updated.Code, updated.Body)
	}
	want[unknown] = []string{"linux/amd64"}
	after := make(map[string][]string)
	for _, info := range listUploadTestAvailableImages(t, router) {
		after[info.ImageLink] = info.Archs
	}
	if !reflect.DeepEqual(after, want) {
		t.Fatalf("architectures after manual edit = %#v, want %#v", after, want)
	}
}

func setupImageUploadDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupKanikoListTestDB(t)
	if err := db.AutoMigrate(&model.Image{}, &model.ImageAccount{}, &model.ImageUser{}); err != nil {
		t.Fatal(err)
	}
	createKanikoListTestUsers(t, db, "alice")
	return db
}

func imageUploadRouter(mgr *ImagePackMgr) *gin.Engine {
	router := gin.New()
	router.Use(func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{UserID: 1, AccountID: 1})
		c.Next()
	})
	mgr.RegisterProtected(router.Group("/api/v1/images"))
	return router
}

func postImageUpload(t *testing.T, router http.Handler, data map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, uploadImagePath, bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func listUploadTestAvailableImages(t *testing.T, router http.Handler) []*ImageInfo {
	t.Helper()
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/images/available", http.NoBody))
	var parsed resputil.Response[ListAvailableImageResponse]
	if err := json.Unmarshal(response.Body.Bytes(), &parsed); response.Code != http.StatusOK || err != nil {
		t.Fatalf("available images returned %d %s (%v)", response.Code, response.Body, err)
	}
	return parsed.Data.Images
}

func TestImageUploadLongDigestPostgres(t *testing.T) {
	dsn := os.Getenv("CRATER_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("CRATER_TEST_POSTGRES_DSN is not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	tx := db.Begin()
	defer tx.Rollback()
	schema := fmt.Sprintf("image_import_%d", time.Now().UnixNano())
	if err := tx.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.Exec("SET LOCAL search_path TO " + schema).Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.AutoMigrate(&model.User{}, &model.Kaniko{}, &model.Image{}, &model.ImageAccount{}, &model.ImageUser{}); err != nil {
		t.Fatal(err)
	}
	q := query.Use(tx)
	oldUser, oldImage, oldQ := query.User, query.Image, query.Q
	query.Q = q
	query.User, query.Image = &q.User, &q.Image
	defer func() { query.User, query.Image, query.Q = oldUser, oldImage, oldQ }()
	createKanikoListTestUsers(t, tx, "alice")
	link := "registry.example/team/" + strings.Repeat("notebook-", 9) + "v1@sha256:" + strings.Repeat("a", 64)
	router := imageUploadRouter(&ImagePackMgr{resolvePlatforms: func(_ context.Context, ref string) (imageregistry.ResolvedImage, error) {
		if ref != link {
			t.Fatalf("unexpected registry lookup %q", ref)
		}
		return imageregistry.ResolvedImage{ImageLink: ref, Archs: []string{"linux/arm64"}}, nil
	}})
	if resp := postImageUpload(t, router, map[string]any{"imageLink": link}); resp.Code != http.StatusOK {
		t.Fatalf("import failed: %d %s", resp.Code, resp.Body)
	}
	if resp := postImageUpload(t, router, map[string]any{"imageLink": strings.Repeat("x", 513)}); resp.Code != http.StatusBadRequest {
		t.Fatalf("oversize reference: %d %s", resp.Code, resp.Body)
	}
	var images []model.Image
	if err := tx.Find(&images).Error; err != nil || len(images) != 1 || images[0].ImageLink != link {
		t.Fatalf("stored images=%v err=%v", images, err)
	}
}
