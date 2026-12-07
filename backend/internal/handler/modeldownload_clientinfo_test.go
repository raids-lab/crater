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

package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/util"
)

func newClientInfoDownloadContext(userAgent string) *gin.Context {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	ctx.Request.Header.Set("User-Agent", userAgent)
	return ctx
}

func requireDownloadClientInfo(
	t *testing.T, raw datatypes.JSON, wantType model.ClientType, wantVersion string,
) {
	t.Helper()
	info := util.DecodeClientInfo(raw)
	if info == nil || info.Type != wantType || info.Version != wantVersion {
		t.Fatalf("client info = %+v, want type %q version %q", info, wantType, wantVersion)
	}
}

func TestDownloadClientInfoIsRecordedOnCreateAndPreservedOnReuse(t *testing.T) {
	db, mgr := newResumePreparationTestManager(t, "download_client_info_reuse")
	if err := db.AutoMigrate(&model.UserModelDownload{}); err != nil {
		t.Fatal(err)
	}
	request := &CreateDownloadReq{Name: "owner/model", Revision: "main"}
	path := "public/Models/owner/model"
	token := util.JWTMessage{UserID: 1, Username: "alice"}

	download, created, err := mgr.getOrCreateDownload(
		newClientInfoDownloadContext("crater-cli/1.2.3"),
		query.Use(db), request, token, model.ModelSourceModelScope,
		model.DownloadCategoryModel, path, "main",
	)
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("first request did not create a download")
	}
	requireDownloadClientInfo(t, download.ClientInfo, model.ClientTypeCLI, "1.2.3")
	response := convertDownloadToResp(download, token)
	if response.ClientInfo == nil || response.ClientInfo.Type != model.ClientTypeCLI ||
		response.ClientInfo.Version != "1.2.3" {
		t.Fatalf("response client info = %+v", response.ClientInfo)
	}

	reused, created, err := mgr.getOrCreateDownload(
		newClientInfoDownloadContext(
			"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "+
				"(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
		),
		query.Use(db), request, util.JWTMessage{UserID: 2, Username: "bob"},
		model.ModelSourceModelScope, model.DownloadCategoryModel, path, "main",
	)
	if err != nil {
		t.Fatal(err)
	}
	if created || reused.ID != download.ID {
		t.Fatalf("second request created=%v id=%d, want reuse of %d", created, reused.ID, download.ID)
	}
	var stored model.ModelDownload
	if err := db.First(&stored, download.ID).Error; err != nil {
		t.Fatal(err)
	}
	requireDownloadClientInfo(t, stored.ClientInfo, model.ClientTypeCLI, "1.2.3")
}

func TestDownloadClientInfoRecordsWebOnFirstCreate(t *testing.T) {
	db, mgr := newResumePreparationTestManager(t, "download_client_info_web")
	if err := db.AutoMigrate(&model.UserModelDownload{}); err != nil {
		t.Fatal(err)
	}

	download, created, err := mgr.getOrCreateDownload(
		newClientInfoDownloadContext(
			"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "+
				"(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
		),
		query.Use(db), &CreateDownloadReq{Name: "owner/web", Revision: "main"},
		util.JWTMessage{UserID: 1, Username: "alice"},
		model.ModelSourceModelScope, model.DownloadCategoryModel,
		"public/Models/owner/web", "main",
	)
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("first web request did not create a download")
	}
	requireDownloadClientInfo(t, download.ClientInfo, model.ClientTypeWeb, "")
}

func TestDownloadClientInfoSurvivesResume(t *testing.T) {
	db, mgr := newResumePreparationTestManager(t, "download_client_info_resume")
	download := model.ModelDownload{
		Name: "owner/resume", Source: model.ModelSourceModelScope,
		Category: model.DownloadCategoryModel, Revision: "main",
		Path: "public/Models/owner/resume", Status: model.ModelDownloadStatusPaused,
		CreatorID: 1,
		ClientInfo: datatypes.JSON(util.EncodeClientInfo(
			util.ClientInfo{Type: model.ClientTypeCLI, Version: "2.0.0"},
		)),
	}
	if err := db.Create(&download).Error; err != nil {
		t.Fatal(err)
	}

	updated, err := mgr.prepareResumeDownload(
		newClientInfoDownloadContext(
			"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 "+
				"(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
		),
		query.Use(db), download.ID, util.JWTMessage{UserID: 1, Username: "alice"},
	)
	if err != nil {
		t.Fatal(err)
	}
	requireDownloadClientInfo(t, updated.ClientInfo, model.ClientTypeCLI, "2.0.0")
	var stored model.ModelDownload
	if err := db.First(&stored, download.ID).Error; err != nil {
		t.Fatal(err)
	}
	requireDownloadClientInfo(t, stored.ClientInfo, model.ClientTypeCLI, "2.0.0")
}

func TestDownloadClientInfoHistoricalRecordIsUnknown(t *testing.T) {
	download := &model.ModelDownload{CreatorID: 1}
	response := convertDownloadToResp(download, util.JWTMessage{UserID: 1})
	if response.ClientInfo != nil {
		t.Fatalf("historical client info = %+v, want nil", response.ClientInfo)
	}
}
