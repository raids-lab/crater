//go:build agent

package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/service"
)

func TestAgentAccountsKeepMembershipAndAdminScope(t *testing.T) {
	db := newExecutionTestDB(t, &model.User{}, &model.Account{}, &model.UserAccount{})
	accounts := []model.Account{
		{Model: gorm.Model{ID: 101}, Name: "member", Nickname: "Lab A", Space: "/fixture/member"},
		{Model: gorm.Model{ID: 102}, Name: "other", Nickname: "Lab B", Space: "/fixture/other"},
		{Model: gorm.Model{ID: 103}, Name: "retired", Nickname: "Lab C", Space: "/fixture/retired"},
	}
	if err := db.Create(&accounts).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&[]model.UserAccount{
		{UserID: 21, AccountID: 101, Role: model.RoleAdmin},
		{UserID: 22, AccountID: 102, Role: model.RoleUser},
		{UserID: 21, AccountID: 103, Role: model.RoleUser},
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&accounts[2]).Error; err != nil {
		t.Fatal(err)
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	claims := &service.AgentContextClaims{UserID: 21, AccountID: 101, IdentityScope: service.AgentIdentityUser}
	page := agentCatalogPage{Page: 1, PageSize: 1, Search: "lAb"}
	data, err := agentListMyAccounts(c, claims, page)
	if err != nil {
		t.Fatal(err)
	}
	items := data.(gin.H)["items"].([]agentAccountItem)
	if len(items) != 1 || items[0].ID != 101 || !items[0].Active || items[0].Role != model.RoleAdmin || data.(gin.H)["hasMore"] != false {
		t.Fatalf("unexpected accounts for member: %v", data)
	}
	if _, err := agentAdminAccounts(c, claims, page); err == nil {
		t.Fatal("administrator accounts are visible in user scope")
	}
	claims.IdentityScope = service.AgentIdentityAdmin
	data, err = agentAdminAccounts(c, claims, page)
	if err != nil {
		t.Fatal(err)
	}
	items = data.(gin.H)["items"].([]agentAccountItem)
	if len(items) != 1 || items[0].ID != 102 || data.(gin.H)["hasMore"] != true {
		t.Fatalf("unexpected first administrator page: %v", data)
	}
}

func TestAgentDownloadTasksKeepCreatorAndRequesterScope(t *testing.T) {
	db := newExecutionTestDB(t, &model.User{}, &model.ModelDownload{}, &model.UserModelDownload{})
	rows := []model.ModelDownload{
		{Model: gorm.Model{ID: 101}, Name: "Model owned", CreatorID: 21, Category: model.DownloadCategoryModel, Status: model.ModelDownloadStatusReady},
		{Model: gorm.Model{ID: 102}, Name: "Model requested", CreatorID: 22, Category: model.DownloadCategoryModel, Status: model.ModelDownloadStatusReady},
		{Model: gorm.Model{ID: 103}, Name: "Model unrelated", CreatorID: 22, Category: model.DownloadCategoryModel, Status: model.ModelDownloadStatusReady},
		{Model: gorm.Model{ID: 104}, Name: "Model pending", CreatorID: 21, Category: model.DownloadCategoryModel, Status: model.ModelDownloadStatusPending},
		{Model: gorm.Model{ID: 105}, Name: "Model dataset", CreatorID: 21, Category: model.DownloadCategoryDataset, Status: model.ModelDownloadStatusReady},
		{Model: gorm.Model{ID: 106}, Name: "Unmatched", CreatorID: 21, Category: model.DownloadCategoryModel, Status: model.ModelDownloadStatusReady},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.UserModelDownload{UserID: 21, ModelDownloadID: 102}).Error; err != nil {
		t.Fatal(err)
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	for _, tc := range []struct {
		name     string
		identity service.AgentIdentity
		page     int
		wantID   uint
		hasMore  bool
	}{
		{"requester first page", service.AgentIdentityUser, 1, 102, true},
		{"owner second page", service.AgentIdentityUser, 2, 101, false},
		{"admin sees unrelated task", service.AgentIdentityAdmin, 1, 103, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims := &service.AgentContextClaims{UserID: 21, AccountID: 2, IdentityScope: tc.identity}
			data, err := agentDownloadTasks(c, claims, &agentDownloadPage{
				agentCatalogPage: agentCatalogPage{Page: tc.page, PageSize: 1, Search: "mOdEl"},
				Category:         string(model.DownloadCategoryModel), Status: string(model.ModelDownloadStatusReady),
			})
			if err != nil {
				t.Fatal(err)
			}
			items := data.(gin.H)["items"].([]agentDownloadItem)
			if len(items) != 1 || items[0].ID != tc.wantID || data.(gin.H)["hasMore"] != tc.hasMore {
				t.Fatalf("unexpected download page: %v", data)
			}
		})
	}
}
