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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
)

func TestLegacyKanikoWrapperIsCompleteAndPermissionScoped(t *testing.T) {
	db := setupKanikoListTestDB(t)
	readCounts := recordImageListCounts(t, db)
	createKanikoListTestUsers(t, db, "alice", "bob")
	for id := uint(1); id <= 14; id++ {
		owner := uint(1)
		if id == 14 {
			owner = 2
		}
		createKanikoListTestRecords(t, db, model.Kaniko{Model: gorm.Model{ID: id}, UserID: owner})
	}
	for _, test := range []struct {
		name  string
		owner *uint
		count int
	}{
		{name: "ordinary user", owner: uintPointer(1), count: 13},
		{name: "administrator", count: 14},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/api/v1/images/kaniko", http.NoBody)
			(&ImagePackMgr{}).listKanikoPageWithDB(ctx, db, test.owner)
			if counts := readCounts(); counts != 0 {
				t.Fatalf("legacy builds executed %d counts", counts)
			}
			var response resputil.Response[ListKanikoResponse]
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil || len(response.Data.KanikoInfoList) != test.count {
				t.Fatalf("legacy wrapper truncated or changed: %s; %v", recorder.Body.String(), err)
			}
			if test.owner != nil {
				for _, build := range response.Data.KanikoInfoList {
					if build.UserInfo.Username != "alice" {
						t.Fatalf("another user's build leaked: %+v", build)
					}
				}
			}
		})
	}
	page := requestKanikoListPage(t, db, uintPointer(1), "page=2&page_size=5")
	if page.Total != 13 || len(page.Items) != 5 {
		t.Fatalf("explicit pagination changed: %+v", page)
	}
}

func uintPointer(value uint) *uint { return &value }

func recordImageListCounts(t *testing.T, db *gorm.DB) func() int {
	t.Helper()
	counts := 0
	if err := db.Callback().Query().After("gorm:query").Register("test:image_list_counts", func(result *gorm.DB) {
		if strings.Contains(strings.ToUpper(result.Statement.SQL.String()), "COUNT(") {
			counts++
		}
	}); err != nil {
		t.Fatal(err)
	}
	return func() int { return counts }
}

func TestImageListCountsOnlyExplicitPages(t *testing.T) {
	db := setupKanikoListTestDB(t)
	if err := db.AutoMigrate(&model.Image{}, &model.ImageAccount{}, &model.ImageUser{}); err != nil {
		t.Fatal(err)
	}
	createKanikoListTestUsers(t, db, "owner", "other")
	if err := db.Create(&[]model.Image{
		{UserID: 1, ImageLink: "registry/own", ImageSource: model.ImageUploadType},
		{UserID: 2, ImageLink: "registry/other", ImageSource: model.ImageUploadType},
	}).Error; err != nil {
		t.Fatal(err)
	}
	counts := recordImageListCounts(t, db)
	for _, tc := range []struct {
		name                 string
		admin                bool
		query                string
		wantItems, wantTotal int
	}{
		{"user wrapper", false, "", 1, 0},
		{"admin wrapper", true, "", 2, 0},
		{"user empty page", false, "?page=2&page_size=1", 0, 1},
		{"admin first page", true, "?page_size=1", 1, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := counts()
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/"+tc.query, http.NoBody)
			util.SetJWTContext(ctx, util.JWTMessage{UserID: 1, AccountID: 1})
			(&ImagePackMgr{}).listImagePage(ctx, tc.admin)
			if recorder.Code != http.StatusOK {
				t.Fatalf("unexpected HTTP response %s", recorder.Body)
			}
			calls := counts() - before
			if tc.query == "" {
				var envelope resputil.Response[ListImageResponse]
				if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
					t.Fatal(err)
				}
				if calls != 0 || len(envelope.Data.ImageInfoList) != tc.wantItems {
					t.Fatalf("legacy counts=%d response=%s", calls, recorder.Body)
				}
				return
			}
			var envelope resputil.Response[resputil.Page[ImageInfo]]
			if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
				t.Fatal(err)
			}
			if calls != 1 || envelope.Data.Total != int64(tc.wantTotal) || len(envelope.Data.Items) != tc.wantItems {
				t.Fatalf("page counts=%d response=%s", calls, recorder.Body)
			}
		})
	}
}
