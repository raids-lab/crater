package handler

import (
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
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/storage"
	"github.com/raids-lab/crater/internal/util"
)

const (
	uploadOrderURL      = "/api/v1/approvalorder"
	adminUploadOrderURL = "/api/v1/admin/approvalorder"
	testUploadDigest    = "88a4a91c4af49a8b14b6a5548ae3f1e5bd3468770b44d6241cc589b60ce7ceda"
	testUploadRequest   = `{
		"type":"large-file-upload","status":"Approved","approvalOrderReason":"Run data preprocessing",
		"largeFileUpload":{"fileName":"归档.tar","sizeBytes":2147483648,"targetDir":"/user/研究数据/","sha256":"` + testUploadDigest + `"}
	}`
	approveUploadRequest = `{"status":"Approved","reviewNotes":"Approved for preprocessing"}`
)

func TestFileUploadApprovalLifecycle(t *testing.T) {
	db, router := newFileUploadFixture(t)
	id := submitFileUploadOrder(t, router)
	orderURL := fmt.Sprintf("%s/%d", uploadOrderURL, id)
	adminOrderURL := fmt.Sprintf("%s/%d", adminUploadOrderURL, id)
	pending := readFileUploadOrder(t, router, orderURL, "owner")
	if pending.Status != model.ApprovalOrderStatusPending || pending.UploadSession != nil ||
		pending.Content.LargeFileUpload == nil || pending.Content.LargeFileUpload.TargetDir != "user/研究数据" {
		t.Fatalf("submitted order = %+v, want pending order with normalized destination", pending)
	}

	assertUploadHTTPStatus(t, uploadOrderRequest(t, router, http.MethodPut, adminOrderURL+"/review",
		approveUploadRequest, "owner"), http.StatusForbidden)
	assertUploadHTTPStatus(t, uploadOrderRequest(t, router, http.MethodGet, orderURL, "", "other"), http.StatusForbidden)
	assertUploadHTTPStatus(t, uploadOrderRequest(t, router, http.MethodPut, orderURL,
		`{"name":"renamed","type":"large-file-upload"}`, "owner"), http.StatusBadRequest)
	assertUploadHTTPStatus(t, uploadOrderRequest(t, router, http.MethodPut, adminOrderURL+"/review",
		approveUploadRequest, "reviewer"), http.StatusOK)

	for _, viewer := range []struct{ url, actor string }{{orderURL, "owner"}, {adminOrderURL, "reviewer"}} {
		order := readFileUploadOrder(t, router, viewer.url, viewer.actor)
		assertApprovedFileUploadOrder(t, &order, viewer.actor)
	}
	var stored model.FileUploadSession
	if err := db.Where("order_id = ?", id).Take(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if stored.UserID != 1 || stored.SizeBytes != 2<<30 || stored.TargetPath != "user/研究数据/归档.tar" ||
		stored.SHA256 != testUploadDigest || stored.StagingKey == "" {
		t.Fatalf("upload session = %+v, want 2 GiB file in the owner's personal space", stored)
	}
}

func assertApprovedFileUploadOrder(t *testing.T, order *ApprovalOrderResp, viewer string) {
	t.Helper()
	if order.Status != model.ApprovalOrderStatusApproved || order.ReviewerID != 2 ||
		order.UploadSession == nil || order.UploadSession.Status != model.FileUploadSessionWaiting ||
		order.UploadSession.ConfirmedBytes != 0 {
		t.Fatalf("order for %s = %+v, want approval and a waiting session", viewer, order)
	}
}

func TestFileUploadOrderRejectsInvalidMetadata(t *testing.T) {
	_, router := newFileUploadFixture(t)
	for _, test := range []struct{ name, old, replacement string }{
		{"missing reason", "Run data preprocessing", ""},
		{"empty file", "2147483648", "0"},
		{"missing SHA-256", testUploadDigest, ""},
		{"invalid SHA-256", testUploadDigest, strings.Repeat("z", 64)},
		{"non-personal directory", "/user/研究数据/", "/public/models"},
		{"parent directory segments", "/user/研究数据/", "user/../other"},
		{"filename contains directory separators", "归档.tar", "other/归档.tar"},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := strings.Replace(testUploadRequest, test.old, test.replacement, 1)
			assertUploadHTTPStatus(t, uploadOrderRequest(t, router, http.MethodPost,
				uploadOrderURL, body, "owner"), http.StatusBadRequest)
		})
	}
}

func TestConcurrentFileUploadApprovalCreatesOneSession(t *testing.T) {
	db, router := newFileUploadFixture(t)
	id := submitFileUploadOrder(t, router)
	url := fmt.Sprintf("%s/%d/review", adminUploadOrderURL, id)
	start := make(chan struct{})
	results := make(chan int, 2)
	for range 2 {
		go func() {
			<-start
			results <- uploadOrderRequest(t, router, http.MethodPut, url, approveUploadRequest, "reviewer").Code
		}()
	}
	close(start)
	counts := make(map[int]int)
	for range 2 {
		counts[<-results]++
	}
	if counts[http.StatusOK] != 1 || counts[http.StatusConflict] != 1 {
		t.Fatalf("approval response counts = %v, want one approval and one conflict", counts)
	}
	assertFileUploadSessionCount(t, db, id, 1)
}

func TestLargeFileUploadPendingLimitIsPerUserAndReleasesOnReview(t *testing.T) {
	db, router := newFileUploadFixture(t)
	configured := storage.LargeFileUploadLimits{MaxPendingPerUser: 1, MaxActiveTotal: 3}
	if err := storage.UpdateLargeFileUploadLimits(db, configured); err != nil {
		t.Fatal(err)
	}
	if limits, err := storage.GetLargeFileUploadLimits(db); err != nil || limits != configured {
		t.Fatalf("saved limits = %+v, err = %v, want %+v", limits, err, configured)
	}

	statuses := make(chan int, 2)
	for range 2 {
		go func() {
			statuses <- uploadOrderRequest(t, router, http.MethodPost, uploadOrderURL, testUploadRequest, "owner").Code
		}()
	}
	first, second := <-statuses, <-statuses
	if first != http.StatusOK || second != http.StatusOK {
		t.Fatalf("concurrent submissions returned %d and %d, want both requests recorded", first, second)
	}
	assertUploadHTTPStatus(t, uploadOrderRequest(t, router, http.MethodPost,
		uploadOrderURL, testUploadRequest, "other"), http.StatusOK)

	var orders []model.ApprovalOrder
	if err := db.Where("creator_id = ?", 1).Order("id").Find(&orders).Error; err != nil {
		t.Fatal(err)
	}
	if len(orders) != 2 || orders[0].Status != model.ApprovalOrderStatusPending ||
		orders[1].Status != model.ApprovalOrderStatusQueued {
		t.Fatalf("owner's orders = %+v, want oldest pending and second queued", orders)
	}
	order := &orders[0]
	adminURL := fmt.Sprintf("%s/%d/review", adminUploadOrderURL, order.ID)
	assertUploadHTTPStatus(t, uploadOrderRequest(t, router, http.MethodPut,
		adminURL, approveUploadRequest, "reviewer"), http.StatusOK)
	promotedURL := fmt.Sprintf("%s/%d", uploadOrderURL, orders[1].ID)
	if got := readFileUploadOrder(t, router, promotedURL, "owner").Status; got != model.ApprovalOrderStatusPending {
		t.Fatalf("oldest queued order has status %s after approval, want Pending", got)
	}
	history := readFileUploadEvents(t, router, orders[1].ID)
	if len(history) != 3 || history[1].Kind != model.FileUploadApprovalQueued ||
		history[2].Kind != model.FileUploadPendingApproval {
		t.Fatalf("queued order history = %+v, want submitted, queued and pending approval", history)
	}
	assertUploadHTTPStatus(t, uploadOrderRequest(t, router, http.MethodPost,
		uploadOrderURL, testUploadRequest, "owner"), http.StatusOK)
}

func TestFileUploadApprovalRollsBackOnSessionInsertFailure(t *testing.T) {
	db, router := newFileUploadFixture(t)
	id := submitFileUploadOrder(t, router)
	if err := db.Exec(`CREATE TRIGGER reject_session BEFORE INSERT ON file_upload_sessions
		BEGIN SELECT RAISE(ABORT, 'test insert failure'); END`).Error; err != nil {
		t.Fatal(err)
	}
	url := fmt.Sprintf("%s/%d/review", adminUploadOrderURL, id)
	assertUploadHTTPStatus(t, uploadOrderRequest(t, router, http.MethodPut, url,
		approveUploadRequest, "reviewer"), http.StatusInternalServerError)
	order := readFileUploadOrder(t, router, fmt.Sprintf("%s/%d", uploadOrderURL, id), "owner")
	if order.Status != model.ApprovalOrderStatusPending || order.ReviewerID != 0 || order.UploadSession != nil {
		t.Fatalf("order after insert failure = %+v, want pending order with no reviewer or session", order)
	}
	assertFileUploadSessionCount(t, db, id, 0)

	if err := db.Exec("DROP TRIGGER reject_session").Error; err != nil {
		t.Fatal(err)
	}
	assertUploadHTTPStatus(t, uploadOrderRequest(t, router, http.MethodPut, url,
		approveUploadRequest, "reviewer"), http.StatusOK)
	assertFileUploadSessionCount(t, db, id, 1)
}

func TestRejectedFileUploadOrderDoesNotCreateSession(t *testing.T) {
	db, router := newFileUploadFixture(t)
	id := submitFileUploadOrder(t, router)
	url := fmt.Sprintf("%s/%d/review", adminUploadOrderURL, id)
	assertUploadHTTPStatus(t, uploadOrderRequest(t, router, http.MethodPut, url,
		`{"status":"Rejected","reviewNotes":"Use an existing dataset"}`, "reviewer"), http.StatusOK)
	order := readFileUploadOrder(t, router, fmt.Sprintf("%s/%d", uploadOrderURL, id), "owner")
	if order.Status != model.ApprovalOrderStatusRejected || order.UploadSession != nil {
		t.Fatalf("rejected order = %+v, want rejection with no session", order)
	}
	assertFileUploadSessionCount(t, db, id, 0)
}

func TestFileUploadTasksShowProgressAndKeepHistoryPrivate(t *testing.T) {
	db, router := newFileUploadFixture(t)
	id := submitFileUploadOrder(t, router)
	adminURL := fmt.Sprintf("%s/%d/review", adminUploadOrderURL, id)
	assertUploadHTTPStatus(t, uploadOrderRequest(t, router, http.MethodPut,
		adminURL, approveUploadRequest, "reviewer"), http.StatusOK)

	const offset = 16 << 20
	if err := db.Model(&model.FileUploadSession{}).Where("order_id = ?", id).
		Update("confirmed_bytes", offset).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.FileUploadEvent{
		OrderID: id, Kind: model.FileUploadTransferPaused, ConfirmedBytes: offset,
	}).Error; err != nil {
		t.Fatal(err)
	}

	list := uploadOrderRequest(t, router, http.MethodGet, uploadOrderURL+"/uploads", "", "owner")
	assertUploadHTTPStatus(t, list, http.StatusOK)
	var result resputil.Response[[]FileUploadTaskResp]
	if err := json.Unmarshal(list.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Data) != 1 || result.Data[0].ID != id ||
		result.Data[0].UploadSession == nil || result.Data[0].UploadSession.ConfirmedBytes != offset {
		t.Fatalf("upload tasks = %s, want the owner's task and confirmed offset %d", list.Body, offset)
	}
	history := readFileUploadEvents(t, router, id)
	if len(history) != 3 || history[0].Kind != model.FileUploadSubmitted ||
		history[1].Kind != model.FileUploadApproved || history[2].Kind != model.FileUploadTransferPaused ||
		history[2].ConfirmedBytes != offset {
		t.Fatalf("history = %+v, want submitted, approved and paused with %d bytes", history, offset)
	}
	assertUploadHTTPStatus(t, uploadOrderRequest(t, router, http.MethodGet,
		fmt.Sprintf("%s/%d/upload-events", uploadOrderURL, id), "", "other"), http.StatusNotFound)
}

func readFileUploadEvents(t *testing.T, router *gin.Engine, id uint) []model.FileUploadEvent {
	t.Helper()
	url := fmt.Sprintf("%s/%d/upload-events", uploadOrderURL, id)
	reply := uploadOrderRequest(t, router, http.MethodGet, url, "", "owner")
	assertUploadHTTPStatus(t, reply, http.StatusOK)
	var history resputil.Response[[]model.FileUploadEvent]
	if err := json.Unmarshal(reply.Body.Bytes(), &history); err != nil {
		t.Fatal(err)
	}
	return history.Data
}

func newFileUploadFixture(t *testing.T) (*gorm.DB, *gin.Engine) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{DisableForeignKeyConstraintWhenMigrating: true})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() {
		if err := sqlDB.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := db.AutoMigrate(&model.User{}, &model.ApprovalOrder{}, &model.FileUploadSession{},
		&model.FileUploadEvent{}, &model.SystemConfig{}); err != nil {
		t.Fatal(err)
	}
	useApprovalOrderTestAudit(t, db)
	users := []model.User{
		{Name: "owner", Space: "/owner", Role: model.RoleUser},
		{Name: "reviewer", Space: "/reviewer", Role: model.RoleAdmin},
		{Name: "other", Space: "/other", Role: model.RoleUser},
	}
	if err := db.Create(&users).Error; err != nil {
		t.Fatal(err)
	}
	query.SetDefault(db)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		for i := range users {
			user := &users[i]
			if user.Name == c.GetHeader("X-Test-Actor") {
				util.SetJWTContext(c, util.JWTMessage{UserID: user.ID, RolePlatform: user.Role})
				return
			}
		}
		c.AbortWithStatus(http.StatusUnauthorized)
	})
	mgr := &ApprovalOrderMgr{}
	mgr.RegisterProtected(router.Group(uploadOrderURL))
	mgr.RegisterAdmin(router.Group(adminUploadOrderURL))
	return db, router
}

func submitFileUploadOrder(t *testing.T, router *gin.Engine) uint {
	t.Helper()
	response := uploadOrderRequest(t, router, http.MethodPost, uploadOrderURL, testUploadRequest, "owner")
	assertUploadHTTPStatus(t, response, http.StatusOK)
	var reply resputil.Response[CreateFileUploadOrderResp]
	if err := json.Unmarshal(response.Body.Bytes(), &reply); err != nil || reply.Data.ID == 0 {
		t.Fatalf("submit response = %s, want order id, decode error = %v", response.Body, err)
	}
	return reply.Data.ID
}

func readFileUploadOrder(t *testing.T, router *gin.Engine, url, actor string) ApprovalOrderResp {
	t.Helper()
	response := uploadOrderRequest(t, router, http.MethodGet, url, "", actor)
	assertUploadHTTPStatus(t, response, http.StatusOK)
	var reply resputil.Response[ApprovalOrderResp]
	if err := json.Unmarshal(response.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	return reply.Data
}

func uploadOrderRequest(t *testing.T, router *gin.Engine, method, url, body, actor string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, url, strings.NewReader(body))
	req.Header.Set("X-Test-Actor", actor)
	req.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)
	return response
}

func assertUploadHTTPStatus(t *testing.T, response *httptest.ResponseRecorder, want int) {
	t.Helper()
	if response.Code != want {
		t.Fatalf("HTTP status = %d, want %d, body = %s", response.Code, want, response.Body)
	}
}

func assertFileUploadSessionCount(t *testing.T, db *gorm.DB, id uint, want int64) {
	t.Helper()
	var count int64
	if err := db.Model(&model.FileUploadSession{}).Where("order_id = ?", id).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != want {
		t.Fatalf("order %d has %d sessions, want %d", id, count, want)
	}
}

func TestFileUploadTaskPagesScopeAndSearchBeforeCounting(t *testing.T) {
	db, router := newFileUploadFixture(t)
	const tasks = 23
	seedUploadHistory(t, db, tasks)
	page := func(queryString string) resputil.Page[FileUploadTaskResp] {
		t.Helper()
		w := uploadOrderRequest(t, router, http.MethodGet, uploadOrderURL+"/uploads?"+queryString, "", "owner")
		assertUploadHTTPStatus(t, w, http.StatusOK)
		var reply resputil.Response[resputil.Page[FileUploadTaskResp]]
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
		return reply.Data
	}
	first := page("page=1&page_size=10")
	last := page("page=3&page_size=10")
	if first.Total != tasks || len(first.Items) != 10 || first.Items[0].FileName != "sample-23.bin" || len(last.Items) != 3 || last.Items[2].FileName != "sample-01.bin" {
		t.Fatalf("unexpected scoped page: first=%+v last=%+v", first, last)
	}
	match := page("page=2&page_size=1&search=SAMPLE-1&sort=fileName")
	if match.Total != 10 || len(match.Items) != 1 || match.Items[0].FileName != "sample-11.bin" {
		t.Fatalf("search was not applied before pagination: %+v", match)
	}
	empty := page("page=99&page_size=10")
	if empty.Total != tasks || len(empty.Items) != 0 {
		t.Fatalf("empty page = %+v", empty)
	}
	assertUploadHTTPStatus(t, uploadOrderRequest(t, router, http.MethodGet, uploadOrderURL+"/uploads?page=0", "", "owner"), http.StatusBadRequest)
}

func seedUploadHistory(t *testing.T, db *gorm.DB, tasks int) {
	t.Helper()
	for i := 1; i <= tasks+2; i++ {
		owner, kind := 1, model.ApprovalOrderTypeLargeFileUpload
		if i == tasks+1 {
			owner = 3
		}
		if i == tasks+2 {
			kind = model.ApprovalOrderTypeJob
		}
		name := fmt.Sprintf("sample-%02d.bin", i)
		content := fmt.Sprintf(`{"largeFileUpload":{"fileName":%q,"targetDir":"user/data","sizeBytes":32}}`, name)
		if err := db.Exec("INSERT INTO approval_orders (name,type,status,creator_id,content,created_at) VALUES (?,?,?,?,?,CURRENT_TIMESTAMP)", name, kind, "Approved", owner, content).Error; err != nil {
			t.Fatal(err)
		}
	}
}
