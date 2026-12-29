package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/constants"
)

type noticeTestEnv struct {
	router *gin.Engine
	db     *gorm.DB
	user   model.User
}

func newNoticeTestEnv(t *testing.T) *noticeTestEnv {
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
	if err := db.AutoMigrate(&model.User{}, &model.Notice{}, &model.NoticeRead{}, &model.OperationLog{}); err != nil {
		t.Fatal(err)
	}
	user := createNoticeUser(t, db, "notice-admin", model.RoleAdmin)
	return &noticeTestEnv{router: noticeRouterFor(t, db, &user), db: db, user: user}
}

func createNoticeUser(t *testing.T, db *gorm.DB, name string, role model.Role) model.User {
	t.Helper()
	user := model.User{
		Name:     name,
		Nickname: name,
		Role:     role,
		Status:   model.StatusActive,
		Space:    "/home/" + name,
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	return user
}

func noticeRouterFor(t *testing.T, db *gorm.DB, user *model.User) *gin.Engine {
	t.Helper()
	mgr := &NoticeMgr{name: "notices", service: service.NewNoticeService(db)}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{
			UserID:       user.ID,
			Username:     user.Name,
			RolePlatform: user.Role,
		})
		c.Next()
	})
	api := router.Group("/api/v1")
	mgr.RegisterProtected(api.Group("/notices"))
	mgr.RegisterAdmin(api.Group("/admin/notices"))
	return router
}

func requestNotice(
	t *testing.T,
	router *gin.Engine,
	method, path, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	reader := strings.NewReader(body)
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

func decodeUserNoticeList(t *testing.T, recorder *httptest.ResponseRecorder) NoticeListResp {
	t.Helper()
	var response resputil.Response[NoticeListResp]
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal notice list: %v", err)
	}
	if response.Data.Items == nil {
		t.Fatal("notice list must be an empty array, got null")
	}
	return response.Data
}

func decodeAdminNoticeList(t *testing.T, recorder *httptest.ResponseRecorder) []NoticeResp {
	t.Helper()
	var response resputil.Response[[]NoticeResp]
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal admin notice list: %v", err)
	}
	if response.Data == nil {
		t.Fatal("admin notice list must be an empty array, got null")
	}
	return response.Data
}

func TestNoticePlatformPublishUpdateWithdraw(t *testing.T) {
	env := newNoticeTestEnv(t)
	created := publishPlatformNotice(t, env)
	assertPlatformNoticeVisible(t, env)
	updated := updatePlatformNotice(t, env, &created)
	if updated.Title != "机房停电通知（更新）" || updated.Severity != "important" {
		t.Fatalf("unexpected updated notice: %+v", updated)
	}
	withdrawPlatformNotice(t, env, &created)
	assertPlatformNoticeWithdrawn(t, env)
	assertNoticeAuditLogs(t, env, &created)
}

func TestNoticeUpdateRequiresVersion(t *testing.T) {
	env := newNoticeTestEnv(t)
	created := publishPlatformNotice(t, env)
	response := requestNotice(t, env.router, http.MethodPut,
		fmt.Sprintf("/api/v1/admin/notices/%d", created.ID),
		`{"title":"缺少版本","content":"不应写入","severity":"normal"}`)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("update without version returned HTTP %d: %s", response.Code, response.Body)
	}
	var stored model.Notice
	if err := env.db.First(&stored, created.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Title != created.Title {
		t.Fatalf("update without version changed title to %q", stored.Title)
	}
	var logs int64
	if err := env.db.Model(&model.OperationLog{}).
		Where("operation_type = ?", constants.OpTypeUpdateNotice).
		Count(&logs).Error; err != nil {
		t.Fatal(err)
	}
	if logs != 0 {
		t.Fatalf("update without version wrote %d UpdateNotice logs", logs)
	}
}

func TestNoticeUpdateRejectsStaleVersion(t *testing.T) {
	env := newNoticeTestEnv(t)
	created := publishPlatformNotice(t, env)
	updated := updatePlatformNotice(t, env, &created)
	response := requestNotice(t, env.router, http.MethodPut,
		fmt.Sprintf("/api/v1/admin/notices/%d", created.ID),
		fmt.Sprintf(
			`{"title":"旧表单覆盖","content":"不应写入","severity":"normal","updatedAt":%q}`,
			created.UpdatedAt.Format(time.RFC3339Nano),
		))
	if response.Code != http.StatusConflict {
		t.Fatalf("stale update returned HTTP %d: %s", response.Code, response.Body)
	}
	var stored model.Notice
	if err := env.db.First(&stored, created.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Title != updated.Title {
		t.Fatalf("stale update changed title to %q, want %q", stored.Title, updated.Title)
	}
	var logs int64
	if err := env.db.Model(&model.OperationLog{}).
		Where("operation_type = ?", constants.OpTypeUpdateNotice).
		Count(&logs).Error; err != nil {
		t.Fatal(err)
	}
	if logs != 1 {
		t.Fatalf("update logs = %d, want 1 after rejected stale update", logs)
	}
}

func publishPlatformNotice(t *testing.T, env *noticeTestEnv) NoticeResp {
	t.Helper()
	publish := requestNotice(t, env.router, http.MethodPost, "/api/v1/admin/notices",
		`{"title":"机房停电通知","content":"12 月 8 日 22:00-24:00 计划停电","category":"运维","severity":"urgent","audience":"platform"}`)
	if publish.Code != http.StatusOK {
		t.Fatalf("publish returned HTTP %d: %s", publish.Code, publish.Body)
	}
	created := decodeNoticeResponse(t, publish)
	if created.ID == 0 || !created.Active || created.Title != "机房停电通知" ||
		created.Category != "运维" || created.Severity != "urgent" {
		t.Fatalf("unexpected created notice: %+v", created)
	}
	return created
}

func assertPlatformNoticeVisible(t *testing.T, env *noticeTestEnv) {
	t.Helper()
	visible := decodeUserNoticeList(t, requestNotice(t, env.router, http.MethodGet, "/api/v1/notices", ""))
	if len(visible.Items) != 1 || visible.Items[0].Content != "12 月 8 日 22:00-24:00 计划停电" ||
		visible.UnreadCount != 0 {
		t.Fatalf("visible notices = %+v", visible)
	}
}

func updatePlatformNotice(t *testing.T, env *noticeTestEnv, created *NoticeResp) NoticeResp {
	t.Helper()
	update := requestNotice(t, env.router, http.MethodPut, fmt.Sprintf("/api/v1/admin/notices/%d", created.ID),
		fmt.Sprintf(
			`{"title":"机房停电通知（更新）","content":"停电时间调整为 23:00-24:00","category":"运维","severity":"important","updatedAt":%q}`,
			created.UpdatedAt.Format(time.RFC3339Nano),
		))
	if update.Code != http.StatusOK {
		t.Fatalf("update returned HTTP %d: %s", update.Code, update.Body)
	}
	return decodeNoticeResponse(t, update)
}

func withdrawPlatformNotice(t *testing.T, env *noticeTestEnv, created *NoticeResp) {
	t.Helper()
	withdraw := requestNotice(t, env.router, http.MethodDelete,
		fmt.Sprintf("/api/v1/admin/notices/%d", created.ID), "")
	if withdraw.Code != http.StatusOK {
		t.Fatalf("withdraw returned HTTP %d: %s", withdraw.Code, withdraw.Body)
	}
	if decodeNoticeResponse(t, withdraw).Active {
		t.Fatal("withdrawn notice is still active")
	}
}

func assertPlatformNoticeWithdrawn(t *testing.T, env *noticeTestEnv) {
	t.Helper()
	visible := decodeUserNoticeList(t, requestNotice(t, env.router, http.MethodGet, "/api/v1/notices", ""))
	if len(visible.Items) != 0 {
		t.Fatalf("withdrawn notice remains visible to users: %+v", visible)
	}
	all := decodeAdminNoticeList(t, requestNotice(t, env.router, http.MethodGet, "/api/v1/admin/notices", ""))
	if len(all) != 1 || all[0].Active || all[0].Title != "机房停电通知（更新）" {
		t.Fatalf("admin notices = %+v", all)
	}
}

func assertNoticeAuditLogs(t *testing.T, env *noticeTestEnv, created *NoticeResp) {
	t.Helper()
	var logs []model.OperationLog
	if err := env.db.Order("id").Find(&logs).Error; err != nil {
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
	for index := range logs {
		assertNoticeLogEntry(t, index, &logs[index], env.user.Name, created.ID)
	}
}

func assertNoticeLogEntry(t *testing.T, index int, log *model.OperationLog, operator string, noticeID uint) {
	t.Helper()
	wantTypes := []string{
		constants.OpTypePublishNotice,
		constants.OpTypeUpdateNotice,
		constants.OpTypeWithdrawNotice,
	}
	if log.OperationType != wantTypes[index] || log.Operator != operator ||
		log.OperatorRole != model.RoleAdmin.String() || log.Target == "" ||
		log.CreatedAt.IsZero() || log.Status != constants.OpStatusSuccess {
		t.Fatalf("log %d = %+v", index, log)
	}
	var details struct {
		NoticeID      uint   `json:"noticeId"`
		Title         string `json:"title"`
		PreviousTitle string `json:"previousTitle"`
		Category      string `json:"category"`
		Severity      string `json:"severity"`
	}
	if err := json.Unmarshal(log.Details, &details); err != nil {
		t.Fatalf("log %d details: %v", index, err)
	}
	if details.NoticeID != noticeID || details.Title != log.Target || details.Category == "" {
		t.Fatalf("log %d details = %+v", index, details)
	}
	if index == 1 && details.PreviousTitle != "机房停电通知" {
		t.Fatalf("update log previous title = %q", details.PreviousTitle)
	}
}

type personalNoticeScenario struct {
	env            *noticeTestEnv
	target         model.User
	other          model.User
	targetRouter   *gin.Engine
	platformNotice NoticeResp
	personalNotice NoticeResp
}

func setupPersonalNoticeScenario(t *testing.T) personalNoticeScenario {
	t.Helper()
	env := newNoticeTestEnv(t)
	target := createNoticeUser(t, env.db, "target-user", model.RoleUser)
	other := createNoticeUser(t, env.db, "other-user", model.RoleUser)
	platform := requestNotice(t, env.router, http.MethodPost, "/api/v1/admin/notices",
		`{"title":"平台公告","content":"平台公告正文","severity":"normal","audience":"platform"}`)
	if platform.Code != http.StatusOK {
		t.Fatalf("platform publish returned HTTP %d: %s", platform.Code, platform.Body)
	}
	personal := requestNotice(t, env.router, http.MethodPost, "/api/v1/admin/notices",
		fmt.Sprintf(`{"title":"个人通知","content":"个人通知正文","severity":"important","audience":"user","userId":%d}`, target.ID))
	if personal.Code != http.StatusOK {
		t.Fatalf("personal publish returned HTTP %d: %s", personal.Code, personal.Body)
	}
	return personalNoticeScenario{
		env: env, target: target, other: other,
		targetRouter:   noticeRouterFor(t, env.db, &target),
		platformNotice: decodeNoticeResponse(t, platform),
		personalNotice: decodeNoticeResponse(t, personal),
	}
}

func TestNoticePersonalVisibilityAndRead(t *testing.T) {
	scenario := setupPersonalNoticeScenario(t)
	adminView := decodeUserNoticeList(t, requestNotice(t, scenario.env.router, http.MethodGet, "/api/v1/notices", ""))
	if len(adminView.Items) != 1 || adminView.Items[0].ID != scenario.platformNotice.ID {
		t.Fatalf("admin saw another user's personal notice: %+v", adminView)
	}

	assertPersonalInbox(t, &scenario)
	assertPersonalMarkRead(t, &scenario)
	assertPersonalReadIsolation(t, &scenario)
	assertPersonalMarkAllRead(t, &scenario)
}

func assertPersonalInbox(t *testing.T, scenario *personalNoticeScenario) {
	t.Helper()
	targetView := decodeUserNoticeList(t, requestNotice(t, scenario.targetRouter, http.MethodGet, "/api/v1/notices", ""))
	if len(targetView.Items) != 2 || targetView.UnreadCount != 1 {
		t.Fatalf("target inbox = %+v", targetView)
	}
	for index := range targetView.Items {
		item := &targetView.Items[index]
		if item.ID == scenario.platformNotice.ID && item.Read {
			t.Fatal("platform announcement must not have read state")
		}
		if item.ID == scenario.personalNotice.ID &&
			(item.Read || item.UserID == nil || *item.UserID != scenario.target.ID) {
			t.Fatalf("target personal notice = %+v", item)
		}
	}
}

func assertPersonalMarkRead(t *testing.T, scenario *personalNoticeScenario) {
	t.Helper()
	path := fmt.Sprintf("/api/v1/notices/%d/read", scenario.personalNotice.ID)
	if marked := requestNotice(t, scenario.targetRouter, http.MethodPut, path, ""); marked.Code != http.StatusOK {
		t.Fatalf("mark read returned HTTP %d: %s", marked.Code, marked.Body)
	}
	targetView := decodeUserNoticeList(t, requestNotice(t, scenario.targetRouter, http.MethodGet, "/api/v1/notices", ""))
	if targetView.UnreadCount != 0 {
		t.Fatalf("unread count after read = %d", targetView.UnreadCount)
	}
	if repeated := requestNotice(t, scenario.targetRouter, http.MethodPut, path, ""); repeated.Code != http.StatusOK {
		t.Fatalf("repeated mark read returned HTTP %d: %s", repeated.Code, repeated.Body)
	}
}

func assertPersonalReadIsolation(t *testing.T, scenario *personalNoticeScenario) {
	t.Helper()
	path := fmt.Sprintf("/api/v1/notices/%d/read", scenario.personalNotice.ID)
	if forbidden := requestNotice(t, noticeRouterFor(t, scenario.env.db, &scenario.other), http.MethodPut, path, ""); forbidden.Code != http.StatusNotFound {
		t.Fatalf("other user mark read returned HTTP %d", forbidden.Code)
	}
	platformPath := fmt.Sprintf("/api/v1/notices/%d/read", scenario.platformNotice.ID)
	if platformRead := requestNotice(t, scenario.targetRouter, http.MethodPut, platformPath, ""); platformRead.Code != http.StatusNotFound {
		t.Fatalf("platform mark read returned HTTP %d", platformRead.Code)
	}
}

func assertPersonalMarkAllRead(t *testing.T, scenario *personalNoticeScenario) {
	t.Helper()
	if err := scenario.env.db.Create(&model.Notice{
		Title: "第二条个人通知", Content: "正文", Severity: model.NoticeSeverityNormal,
		Audience: model.NoticeAudienceUser, UserID: &scenario.target.ID, Source: model.NoticeSourceAdmin, Active: true,
	}).Error; err != nil {
		t.Fatal(err)
	}
	readAll := requestNotice(t, scenario.targetRouter, http.MethodPut, "/api/v1/notices/read-all", "")
	if readAll.Code != http.StatusOK {
		t.Fatalf("read all returned HTTP %d: %s", readAll.Code, readAll.Body)
	}
	targetView := decodeUserNoticeList(t, requestNotice(t, scenario.targetRouter, http.MethodGet, "/api/v1/notices", ""))
	if targetView.UnreadCount != 0 {
		t.Fatalf("unread count after read all = %d", targetView.UnreadCount)
	}
}

func TestNoticePersonalCannotBeUpdatedAndCanBeWithdrawn(t *testing.T) {
	env := newNoticeTestEnv(t)
	target := createNoticeUser(t, env.db, "personal-target", model.RoleUser)
	publish := requestNotice(t, env.router, http.MethodPost, "/api/v1/admin/notices",
		fmt.Sprintf(`{"title":"个人通知","content":"正文","severity":"normal","audience":"user","userId":%d}`, target.ID))
	created := decodeNoticeResponse(t, publish)
	path := fmt.Sprintf("/api/v1/admin/notices/%d", created.ID)
	updateBody := fmt.Sprintf(
		`{"title":"修改","content":"修改正文","severity":"urgent","updatedAt":%q}`,
		created.UpdatedAt.Format(time.RFC3339Nano),
	)
	if update := requestNotice(t, env.router, http.MethodPut, path,
		updateBody); update.Code != http.StatusConflict {
		t.Fatalf("personal update returned HTTP %d: %s", update.Code, update.Body)
	}
	if withdraw := requestNotice(t, env.router, http.MethodDelete, path, ""); withdraw.Code != http.StatusOK {
		t.Fatalf("personal withdraw returned HTTP %d: %s", withdraw.Code, withdraw.Body)
	}
	if duplicate := requestNotice(t, env.router, http.MethodDelete, path, ""); duplicate.Code != http.StatusConflict {
		t.Fatalf("duplicate withdraw returned HTTP %d: %s", duplicate.Code, duplicate.Body)
	}
	if update := requestNotice(t, env.router, http.MethodPut, path,
		updateBody); update.Code != http.StatusConflict {
		t.Fatalf("update withdrawn personal notice returned HTTP %d: %s", update.Code, update.Body)
	}
}

func TestNoticeValidation(t *testing.T) {
	env := newNoticeTestEnv(t)
	for name, body := range map[string]string{
		"blank title":      `{"title":"   ","content":"正文","audience":"platform"}`,
		"invalid severity": `{"title":"标题","content":"正文","severity":"bad","audience":"platform"}`,
		"invalid audience": `{"title":"标题","content":"正文","audience":"account"}`,
		"missing target":   `{"title":"标题","content":"正文","audience":"user"}`,
		"platform target":  `{"title":"标题","content":"正文","audience":"platform","userId":1}`,
		"missing user":     `{"title":"标题","content":"正文","audience":"user","userId":99999}`,
		"long category":    fmt.Sprintf(`{"title":"标题","content":"正文","audience":"platform","category":%q}`, strings.Repeat("a", 65)),
	} {
		t.Run(name, func(t *testing.T) {
			response := requestNotice(t, env.router, http.MethodPost, "/api/v1/admin/notices", body)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("returned HTTP %d: %s", response.Code, response.Body)
			}
		})
	}
}

func TestNoticeSystemIdempotency(t *testing.T) {
	env := newNoticeTestEnv(t)
	target := createNoticeUser(t, env.db, "system-target", model.RoleUser)
	svc := service.NewNoticeService(env.db)
	input := service.SystemNoticeInput{
		Title:       "作业因违规占用 GPU 资源被停止",
		Content:     "经管理员核实，作业 job-1 因违规占用 GPU 资源已被停止。",
		Severity:    model.NoticeSeverityImportant,
		UserID:      target.ID,
		SourceKey:   "gpu-analysis:1:confirm-stop",
		TemplateKey: "notice.system.gpuStopped",
		RelatedType: model.NoticeRelatedTypeJob,
		RelatedID:   "job-1",
	}
	first, created, err := svc.CreateSystem(context.Background(), &input)
	if err != nil || !created {
		t.Fatalf("first system notice = %+v, created=%v, err=%v", first, created, err)
	}
	second, created, err := svc.CreateSystem(context.Background(), &input)
	if err != nil || created || second.ID != first.ID {
		t.Fatalf("duplicate system notice = %+v, created=%v, err=%v", second, created, err)
	}
}

func TestNoticeAuditFailureRollsBack(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		env := newNoticeTestEnv(t)
		if err := env.db.Migrator().DropTable(&model.OperationLog{}); err != nil {
			t.Fatal(err)
		}
		response := requestNotice(t, env.router, http.MethodPost, "/api/v1/admin/notices",
			`{"title":"无法审计的通知","content":"正文","audience":"platform"}`)
		if response.Code != http.StatusInternalServerError {
			t.Fatalf("create returned HTTP %d: %s", response.Code, response.Body)
		}
		var count int64
		if err := env.db.Model(&model.Notice{}).Count(&count).Error; err != nil {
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
			body:   `{"title":"修改后的标题","content":"修改后的正文","severity":"normal","updatedAt":%q}`,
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
			env := newNoticeTestEnv(t)
			notice := model.Notice{
				Title: "原始标题", Content: "原始正文", Severity: model.NoticeSeverityNormal,
				Audience: model.NoticeAudiencePlatform, Source: model.NoticeSourceAdmin, Active: true,
			}
			if err := env.db.Create(&notice).Error; err != nil {
				t.Fatal(err)
			}
			if err := env.db.Migrator().DropTable(&model.OperationLog{}); err != nil {
				t.Fatal(err)
			}
			body := tc.body
			if tc.method == http.MethodPut {
				body = fmt.Sprintf(body, notice.UpdatedAt.Format(time.RFC3339Nano))
			}
			response := requestNotice(t, env.router, tc.method,
				fmt.Sprintf("/api/v1/admin/notices/%d", notice.ID), body)
			if response.Code != http.StatusInternalServerError {
				t.Fatalf("%s returned HTTP %d: %s", tc.name, response.Code, response.Body)
			}
			tc.check(t, env.db, notice)
		})
	}
}
