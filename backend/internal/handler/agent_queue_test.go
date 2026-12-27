//go:build agent

package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/service/jobqueue"
)

func TestAgentQueueUsesSignedAccountAndUser(t *testing.T) {
	t.Parallel()
	mgr := &AgentMgr{
		queueDB:           newAgentQueueTestDB(t),
		internalToken:     strings.Repeat("a", 32),
		contextSigningKey: strings.Repeat("b", 32),
	}
	router := gin.New()
	mgr.RegisterPublic(router.Group("/api/agent"))
	for _, tc := range []struct {
		name      string
		query     string
		account   uint
		pending   int64
		admitted  int64
		mine      bool
		signature string
		status    int
	}{
		{name: "account", account: 10, pending: 2, admitted: 2, status: http.StatusOK},
		{name: "mine uses signed user and account", query: "?mine=true&accountId=20&userId=2",
			account: 10, pending: 1, admitted: 1, mine: true, status: http.StatusOK},
		{name: "after account switch", query: "?mine=true", account: 20, pending: 1, mine: true, status: http.StatusOK},
		{name: "valid empty queue", account: 30, status: http.StatusOK},
		{name: "missing signed context", signature: "missing", status: http.StatusUnauthorized},
		{name: "invalid signed context", signature: "invalid", status: http.StatusUnauthorized},
		{name: "no active account", query: "?accountId=10", status: http.StatusForbidden},
		{name: "invalid detail limit", query: "?limit=21", account: 10, status: http.StatusBadRequest},
		{name: "negative detail limit", query: "?limit=-1", account: 10, status: http.StatusBadRequest},
		{name: "invalid page", query: "?limit=1&page=0", account: 10, status: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/api/agent/account-queue"+tc.query, http.NoBody)
			request.Header.Set("Authorization", "Bearer "+mgr.internalToken)
			switch tc.signature {
			case "invalid":
				request.Header.Set("X-Crater-Agent-Context", "invalid")
			case "missing":
			default:
				signed, err := service.SignAgentContext(1, tc.account, service.AgentIdentityUser, mgr.contextSigningKey)
				if err != nil {
					t.Fatal(err)
				}
				request.Header.Set("X-Crater-Agent-Context", signed)
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != tc.status {
				t.Fatalf("HTTP %d, want %d: %s", response.Code, tc.status, response.Body.String())
			}
			if tc.status != http.StatusOK {
				return
			}
			assertAgentQueueCounts(t, response.Body.Bytes(), &jobqueue.AgentQueueSnapshot{
				Source: "Crater account queue", AccountID: tc.account, Mine: tc.mine,
				Pending: tc.pending, Admitted: tc.admitted, Page: 1, Jobs: []jobqueue.AgentQueueJob{},
				ReasonsAvailable: true,
			})
		})
	}
}

func assertAgentQueueCounts(t *testing.T, body []byte, want *jobqueue.AgentQueueSnapshot) {
	t.Helper()
	var result resputil.Response[jobqueue.AgentQueueSnapshot]
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	got := result.Data
	if result.Code != 0 || got.ObservedAt.IsZero() {
		t.Fatalf("expected a successful observed snapshot, got %+v", result)
	}
	want.ObservedAt = got.ObservedAt
	if !reflect.DeepEqual(got, *want) {
		t.Fatalf("queue snapshot = %+v, want %+v", got, want)
	}
}

func newAgentQueueTestDB(t *testing.T) *gorm.DB {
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
	for _, statement := range []string{
		"CREATE TABLE accounts (id int primary key, deleted_at datetime)",
		"CREATE TABLE users (id int primary key, deleted_at datetime)",
		"INSERT INTO accounts (id) VALUES (10), (20), (30)",
		"INSERT INTO users (id) VALUES (1), (2)",
		`CREATE TABLE jobs (id int primary key, account_id int, user_id int, status text, pod_group_phase text,
			job_type text, deleted_at datetime)`,
		`INSERT INTO jobs VALUES
			(1,10,1,'Pending','Pending','custom',NULL), (2,10,1,'Pending','Inqueue','custom',NULL),
			(3,10,2,'',NULL,'custom',NULL), (4,10,2,'Pending','Inqueue','custom',NULL),
			(5,20,1,'Prequeue',NULL,'custom',NULL), (6,20,1,'Pending','Running','custom',NULL)`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}
