//go:build agent

package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/middleware"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/constants"
)

func newExecutionTestDB(t *testing.T, entities ...any) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "agent.db")+"?_busy_timeout=5000"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(entities...); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	query.SetDefault(db)
	return db
}

//nolint:gocyclo // Exercise policy persistence, permissions and audit in the same fixture.
func TestAgentExecutionPolicyRoutes(t *testing.T) {
	db := newExecutionTestDB(t, &model.SystemConfig{}, &model.User{}, &model.OperationLog{})
	previousLog := service.OpLog
	service.OpLog = service.NewOperationLogService(db)
	t.Cleanup(func() { service.OpLog = previousLog })
	platform := service.NewConfigService(query.Use(db))
	mgr := &SystemConfigMgr{service: platform}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		role := model.RoleUser
		if c.GetHeader("X-Test-Role") == "platform-admin" {
			role = model.RoleAdmin
		}
		util.SetJWTContext(c, util.JWTMessage{RolePlatform: role, RoleAccount: model.RoleAdmin, Username: "fixture"})
		c.Next()
	})
	mgr.RegisterAdmin(router.Group("/api/v1/admin/system-config", middleware.AuthAdmin()))
	request := func(method, role string, value any) *httptest.ResponseRecorder {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, "/api/v1/admin/system-config/agent-execution", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Role", role)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}
	defaults := service.DefaultAgentExecutionPolicy()
	response := request(http.MethodGet, "platform-admin", nil)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"maxSteps":10`) {
		t.Fatalf("defaults %d: %s", response.Code, response.Body.String())
	}
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		if response := request(method, "account-admin", defaults); response.Code != http.StatusForbidden {
			t.Fatalf("account admin %s: %d", method, response.Code)
		}
	}
	low := service.AgentExecutionPolicy{
		MaxSteps: 2, MaxToolCalls: 1, MaxRepeatedToolCalls: 1, MaxConcurrentToolCalls: 1,
		TotalTimeoutSeconds: 60, StepTimeoutSeconds: 5, SummaryReserveSeconds: 40,
	}
	invalid := low
	invalid.SummaryReserveSeconds++
	if response := request(http.MethodPut, "platform-admin", invalid); response.Code != http.StatusBadRequest {
		t.Fatalf("invalid policy returned %d: %s", response.Code, response.Body.String())
	}
	if response := request(http.MethodPut, "platform-admin", low); response.Code != http.StatusOK {
		t.Fatalf("valid policy returned %d: %s", response.Code, response.Body.String())
	}
	policy, err := service.NewConfigService(query.Use(db)).GetAgentExecutionPolicy(t.Context())
	if err != nil || policy != low {
		t.Fatalf("policy on next service instance: %+v, %v", policy, err)
	}
	var audit []model.OperationLog
	if err := db.Where("operation_type = ?", constants.OpTypeUpdateAgentExecutionPolicy).Order("id").Find(&audit).Error; err != nil {
		t.Fatal(err)
	}
	if len(audit) != 2 || audit[0].Status != constants.OpStatusFailed || audit[1].Status != constants.OpStatusSuccess || string(audit[1].Details) != "{}" {
		t.Fatalf("unexpected safe audit entries: %+v", audit)
	}

	var writers sync.WaitGroup
	for _, replacement := range []service.AgentExecutionPolicy{defaults, low} {
		writers.Add(1)
		go func() {
			defer writers.Done()
			if err := platform.UpdateAgentExecutionPolicy(t.Context(), replacement); err != nil {
				t.Errorf("concurrent write: %v", err)
			}
		}()
	}
	writers.Wait()
	policy, err = platform.GetAgentExecutionPolicy(t.Context())
	if err != nil || (policy != low && policy != defaults) {
		t.Fatalf("policy after concurrent writes: %+v, %v", policy, err)
	}
	if err := db.Model(&model.SystemConfig{}).Where("key = ?", model.ConfigKeyAgentExecutionPolicy).Update("value", "invalid json").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := platform.GetAgentExecutionPolicy(t.Context()); err == nil {
		t.Fatal("corrupt configuration must fail without falling back")
	}
}

func TestAgentChatPassesTrustedExecutionPolicySnapshot(t *testing.T) {
	db := newExecutionTestDB(t, &model.SystemConfig{}, &model.UserLLMConfig{}, &model.AgentConversation{}, &model.AgentRun{},
		&model.AgentMessage{}, &model.User{}, &model.UserAccount{}, &model.Account{})
	platform := service.NewConfigService(query.Use(db))
	for key, value := range map[string]string{
		model.ConfigKeyLLMBaseURL: "https://example.invalid/v1", model.ConfigKeyLLMModelName: "fixture-model",
		model.ConfigKeyLLMAPIKey: "fixture-key",
	} {
		if err := db.Model(&model.SystemConfig{}).Where("key = ?", key).Update("value", value).Error; err != nil {
			t.Fatal(err)
		}
	}
	captured := make(chan service.AgentExecutionPolicy, 2)
	resume := make(chan struct{})
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ExecutionPolicy service.AgentExecutionPolicy `json:"executionPolicy"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode runtime request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: start\n\n"))
		w.(http.Flusher).Flush()
		captured <- request.ExecutionPolicy
		<-resume
	}))
	defer runtime.Close()
	defer close(resume)
	mgr := &AgentMgr{
		runtimeURL: runtime.URL, internalToken: strings.Repeat("i", 32), contextSigningKey: strings.Repeat("s", 32),
		executionPolicy: platform, service: service.NewAgentConfigService(db, platform),
		conversations: service.NewAgentConversationService(db),
	}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{UserID: 42, AccountID: 1, RolePlatform: model.RoleUser})
		c.Next()
	})
	mgr.RegisterProtected(router.Group("/api/v1/agent"))
	send := func(id string) service.AgentExecutionPolicy {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/agent/chat", strings.NewReader(`{
			"conversationId":"`+id+`","mode":"append",
			"message":{"id":"q-`+id+`","role":"user","parts":[{"type":"text","text":"read capacities"}]},
			"executionPolicy":{"maxSteps":99}
		}`))
		recorder := httptest.NewRecorder()
		ended := make(chan struct{})
		go func() {
			router.ServeHTTP(recorder, req)
			close(ended)
		}()
		select {
		case policy := <-captured:
			return policy
		case <-ended:
			t.Fatalf("chat returned %d before reaching the runtime: %s", recorder.Code, recorder.Body)
		case <-time.After(5 * time.Second):
			t.Fatal("chat did not reach the runtime")
		}
		return service.AgentExecutionPolicy{}
	}
	first := send("8ddd911f-be62-451f-8b6d-37091955c930")
	second := first
	second.MaxSteps = 2
	if err := platform.UpdateAgentExecutionPolicy(t.Context(), second); err != nil {
		t.Fatal(err)
	}
	if got := send("80f40a97-bd36-4f43-8c78-048315b46743"); first.MaxSteps != 10 || got != second {
		t.Fatalf("expected default and updated server snapshots, got %+v and %+v", first, got)
	}
}
