package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/constants"
)

func newNoticeTestRouter(t *testing.T) (*gin.Engine, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dsn := fmt.Sprintf(
		"file:notice_%s?mode=memory&cache=shared",
		strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()),
	)
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.Notice{}, &model.OperationLog{}); err != nil {
		t.Fatal(err)
	}

	mgr := &NoticeMgr{name: "notices", service: service.NewNoticeService(db)}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{
			Username:     "notice-admin",
			RolePlatform: model.RoleAdmin,
		})
		c.Next()
	})
	api := router.Group("/api/v1")
	mgr.RegisterProtected(api.Group("/notices"))
	mgr.RegisterAdmin(api.Group("/admin/notices"))
	return router, db
}

func requestNotice(
	t *testing.T,
	router *gin.Engine,
	method, path, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body == "" {
		reader = bytes.NewReader(nil)
	} else {
		reader = bytes.NewReader([]byte(body))
	}
	request := httptest.NewRequest(method, path, reader)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func decodeNoticeResponse(t *testing.T, recorder *httptest.ResponseRecorder) NoticeResp {
	t.Helper()
	var response resputil.Response[NoticeResp]
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal notice response: %v", err)
	}
	return response.Data
}

func decodeNoticeList(t *testing.T, recorder *httptest.ResponseRecorder) []NoticeResp {
	t.Helper()
	var response resputil.Response[[]NoticeResp]
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal notice list: %v", err)
	}
	if response.Data == nil {
		t.Fatal("notice list must be an empty array, got null")
	}
	return response.Data
}

func TestNoticeRoutesPublishUpdateWithdraw(t *testing.T) {
	router, db := newNoticeTestRouter(t)

	publish := requestNotice(t, router, http.MethodPost, "/api/v1/admin/notices",
		`{"title":"机房停电通知","content":"12 月 8 日 22:00-24:00 计划停电"}`)
	if publish.Code != http.StatusOK {
		t.Fatalf("publish returned HTTP %d: %s", publish.Code, publish.Body)
	}
	created := decodeNoticeResponse(t, publish)
	if created.ID == 0 || !created.Active || created.Title != "机房停电通知" {
		t.Fatalf("unexpected created notice: %+v", created)
	}

	active := decodeNoticeList(t, requestNotice(t, router, http.MethodGet, "/api/v1/notices", ""))
	if len(active) != 1 || active[0].Content != "12 月 8 日 22:00-24:00 计划停电" {
		t.Fatalf("active notices = %+v", active)
	}

	update := requestNotice(t, router, http.MethodPut, fmt.Sprintf("/api/v1/admin/notices/%d", created.ID),
		`{"title":"机房停电通知（更新）","content":"停电时间调整为 23:00-24:00"}`)
	if update.Code != http.StatusOK {
		t.Fatalf("update returned HTTP %d: %s", update.Code, update.Body)
	}
	updated := decodeNoticeResponse(t, update)
	if updated.Title != "机房停电通知（更新）" || updated.Content != "停电时间调整为 23:00-24:00" {
		t.Fatalf("unexpected updated notice: %+v", updated)
	}

	withdraw := requestNotice(t, router, http.MethodDelete,
		fmt.Sprintf("/api/v1/admin/notices/%d", created.ID), "")
	if withdraw.Code != http.StatusOK {
		t.Fatalf("withdraw returned HTTP %d: %s", withdraw.Code, withdraw.Body)
	}
	withdrawn := decodeNoticeResponse(t, withdraw)
	if withdrawn.Active {
		t.Fatal("withdrawn notice is still active")
	}

	active = decodeNoticeList(t, requestNotice(t, router, http.MethodGet, "/api/v1/notices", ""))
	if len(active) != 0 {
		t.Fatalf("withdrawn notice remains visible to users: %+v", active)
	}

	all := decodeNoticeList(t, requestNotice(t, router, http.MethodGet, "/api/v1/admin/notices", ""))
	if len(all) != 1 || all[0].Active || all[0].Title != "机房停电通知（更新）" {
		t.Fatalf("admin notices = %+v", all)
	}

	var logs []model.OperationLog
	if err := db.Order("id").Find(&logs).Error; err != nil {
		t.Fatal(err)
	}
	wantTypes := []string{
		constants.OpTypePublishNotice,
		constants.OpTypeUpdateNotice,
		constants.OpTypeWithdrawNotice,
	}
	if len(logs) != len(wantTypes) {
		t.Fatalf("operation logs = %d, want %d: %+v", len(logs), len(wantTypes), logs)
	}
	for index, log := range logs {
		if log.OperationType != wantTypes[index] || log.Operator != "notice-admin" ||
			log.OperatorRole != model.RoleAdmin.String() || log.Target == "" ||
			log.CreatedAt.IsZero() || log.Status != constants.OpStatusSuccess {
			t.Fatalf("log %d = %+v", index, log)
		}
		var details struct {
			NoticeID      uint   `json:"noticeId"`
			Title         string `json:"title"`
			PreviousTitle string `json:"previousTitle"`
		}
		if err := json.Unmarshal(log.Details, &details); err != nil {
			t.Fatalf("log %d details: %v", index, err)
		}
		if details.NoticeID != created.ID || details.Title != log.Target {
			t.Fatalf("log %d details = %+v", index, details)
		}
		if index == 1 && details.PreviousTitle != "机房停电通知" {
			t.Fatalf("update log previous title = %q", details.PreviousTitle)
		}
	}
}

func TestNoticeRoutesRejectInvalidState(t *testing.T) {
	router, _ := newNoticeTestRouter(t)

	emptyTitle := requestNotice(t, router, http.MethodPost, "/api/v1/admin/notices",
		`{"title":"   ","content":"正文"}`)
	if emptyTitle.Code != http.StatusBadRequest {
		t.Fatalf("empty title returned HTTP %d: %s", emptyTitle.Code, emptyTitle.Body)
	}

	badID := requestNotice(t, router, http.MethodDelete, "/api/v1/admin/notices/not-a-number", "")
	if badID.Code != http.StatusBadRequest {
		t.Fatalf("invalid id returned HTTP %d: %s", badID.Code, badID.Body)
	}

	missing := requestNotice(t, router, http.MethodDelete, "/api/v1/admin/notices/999", "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing notice returned HTTP %d: %s", missing.Code, missing.Body)
	}

	publish := requestNotice(t, router, http.MethodPost, "/api/v1/admin/notices",
		`{"title":"节点维护","content":"节点将在今晚维护"}`)
	created := decodeNoticeResponse(t, publish)
	if created.ID == 0 {
		t.Fatal("publish did not create a notice")
	}
	path := fmt.Sprintf("/api/v1/admin/notices/%d", created.ID)
	if withdraw := requestNotice(t, router, http.MethodDelete, path, ""); withdraw.Code != http.StatusOK {
		t.Fatalf("first withdraw returned HTTP %d: %s", withdraw.Code, withdraw.Body)
	}
	if duplicate := requestNotice(t, router, http.MethodDelete, path, ""); duplicate.Code != http.StatusConflict {
		t.Fatalf("duplicate withdraw returned HTTP %d: %s", duplicate.Code, duplicate.Body)
	}
	if update := requestNotice(t, router, http.MethodPut, path,
		`{"title":"节点维护","content":"修改已撤下通知"}`); update.Code != http.StatusConflict {
		t.Fatalf("update withdrawn notice returned HTTP %d: %s", update.Code, update.Body)
	}
}

func TestNoticeAuditFailureRollsBack(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		router, db := newNoticeTestRouter(t)
		if err := db.Migrator().DropTable(&model.OperationLog{}); err != nil {
			t.Fatal(err)
		}
		response := requestNotice(t, router, http.MethodPost, "/api/v1/admin/notices",
			`{"title":"无法审计的通知","content":"正文"}`)
		if response.Code != http.StatusInternalServerError {
			t.Fatalf("create returned HTTP %d: %s", response.Code, response.Body)
		}
		var count int64
		if err := db.Model(&model.Notice{}).Count(&count).Error; err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("notice was created without an audit log: %d", count)
		}
	})

	for _, tc := range []struct {
		name   string
		method string
		body   string
		check  func(*testing.T, *gorm.DB, model.Notice)
	}{
		{
			name:   "update",
			method: http.MethodPut,
			body:   `{"title":"修改后的标题","content":"修改后的正文"}`,
			check: func(t *testing.T, db *gorm.DB, notice model.Notice) {
				var stored model.Notice
				if err := db.First(&stored, notice.ID).Error; err != nil {
					t.Fatal(err)
				}
				if stored.Title != notice.Title || stored.Content != notice.Content {
					t.Fatalf("update was not rolled back: %+v", stored)
				}
			},
		},
		{
			name:   "withdraw",
			method: http.MethodDelete,
			check: func(t *testing.T, db *gorm.DB, notice model.Notice) {
				var stored model.Notice
				if err := db.First(&stored, notice.ID).Error; err != nil {
					t.Fatal(err)
				}
				if !stored.Active {
					t.Fatal("withdraw was not rolled back")
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router, db := newNoticeTestRouter(t)
			notice := model.Notice{Title: "原始标题", Content: "原始正文", Active: true}
			if err := db.Create(&notice).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Migrator().DropTable(&model.OperationLog{}); err != nil {
				t.Fatal(err)
			}
			response := requestNotice(t, router, tc.method,
				fmt.Sprintf("/api/v1/admin/notices/%d", notice.ID), tc.body)
			if response.Code != http.StatusInternalServerError {
				t.Fatalf("%s returned HTTP %d: %s", tc.name, response.Code, response.Body)
			}
			tc.check(t, db, notice)
		})
	}
}
