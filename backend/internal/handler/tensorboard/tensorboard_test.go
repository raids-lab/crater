/*
Copyright 2026 The Crater Project Team, RAIDS-Lab

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package tensorboard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	tensorboardservice "github.com/raids-lab/crater/internal/service/tensorboard"
	interutil "github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/crclient"
)

func TestCreateRejectsMissingName(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mgr := &TensorboardMgr{}
	for _, body := range []string{`{"logDir":"/home/alice/logs"}`, `{"name":"","logDir":"/home/alice/logs"}`} {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tensorboard", strings.NewReader(body))
		ctx.Request.Header.Set("Content-Type", "application/json")
		mgr.UserCreate(ctx)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("missing name returned %d, want 400", recorder.Code)
		}
		if !strings.Contains(recorder.Body.String(), "name is required") {
			t.Fatalf("missing name response lacks an actionable message: %s", recorder.Body.String())
		}
	}
}

func TestBearerToken(t *testing.T) {
	tests := []struct {
		name   string
		header string
		want   string
		ok     bool
	}{
		{name: "valid", header: "Bearer signed-token", want: "signed-token", ok: true},
		{name: "extra spaces", header: "  Bearer   signed-token ", want: "signed-token", ok: true},
		{name: "wrong scheme", header: "Basic signed-token"},
		{name: "missing token", header: "Bearer"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := bearerToken(tt.header)
			if got != tt.want || ok != tt.ok {
				t.Fatalf("bearerToken(%q) = (%q, %v), want (%q, %v)", tt.header, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestIsOwnedTensorboardURL(t *testing.T) {
	tests := []struct {
		name     string
		rawURL   string
		username string
		want     bool
	}{
		{
			name:     "panel root",
			rawURL:   "https://crater.example/ingress/alice-12ab34cd/",
			username: "alice",
			want:     true,
		},
		{
			name:     "panel asset",
			rawURL:   "https://crater.example/ingress/alice-12ab34cd/data/plugin/scalars/scalars?run=demo",
			username: "alice",
			want:     true,
		},
		{
			name:     "hyphenated username",
			rawURL:   "/ingress/alice-lab-deadbeef/static/index.js",
			username: "alice-lab",
			want:     true,
		},
		{
			name:     "different owner",
			rawURL:   "/ingress/bob-12ab34cd/",
			username: "alice",
		},
		{
			name:     "invalid panel id",
			rawURL:   "/ingress/alice-not-an-id/",
			username: "alice",
		},
		{
			name:     "prefix confusion",
			rawURL:   "/ingress/alice2-12ab34cd/",
			username: "alice",
		},
		{
			name:     "encoded traversal",
			rawURL:   "/ingress/alice-12ab34cd%2f..%2fbob-deadbeef/",
			username: "alice",
		},
		{name: "missing original URL", username: "alice"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isOwnedTensorboardURL(tt.rawURL, tt.username); got != tt.want {
				t.Fatalf("isOwnedTensorboardURL(%q, %q) = %v, want %v", tt.rawURL, tt.username, got, tt.want)
			}
		})
	}
}

func TestAuthorizeIngress(t *testing.T) {
	previousMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(previousMode) })
	t.Setenv("CRATER_DEBUG_CONFIG_PATH", "testdata/config.yaml")
	// Load the fake test configuration before Gin test mode selects the deployment config path.
	gin.SetMode(gin.DebugMode)
	config.GetConfig()
	gin.SetMode(gin.TestMode)
	db, user := ingressUserFixture(t)
	accessToken, _, err := interutil.GetTokenMgr().CreateTokens(&interutil.JWTMessage{
		UserID: user.ID, Username: user.Name, AccountID: model.DefaultAccountID, RolePlatform: model.RoleAdmin,
	})
	if err != nil {
		t.Fatalf("create access token: %v", err)
	}

	tests := []struct {
		name        string
		originalURL string
		cookie      string
		wantStatus  int
		status      model.Status
		role        model.Role
	}{
		{
			name:        "owned panel",
			originalURL: "https://crater.example/ingress/alice-12ab34cd/",
			cookie:      accessToken,
			wantStatus:  http.StatusNoContent,
			status:      model.StatusActive, role: model.RoleUser,
		},
		{
			name:        "different owner",
			originalURL: "https://crater.example/ingress/bob-12ab34cd/",
			cookie:      accessToken,
			wantStatus:  http.StatusUnauthorized,
			status:      model.StatusActive, role: model.RoleUser,
		},
		{
			name:        "missing cookie",
			originalURL: "https://crater.example/ingress/alice-12ab34cd/",
			wantStatus:  http.StatusUnauthorized,
			status:      model.StatusActive, role: model.RoleUser,
		},
		{
			name: "pending administrator", originalURL: "/ingress/alice-12ab34cd/", cookie: accessToken,
			wantStatus: http.StatusNoContent, status: model.StatusPending, role: model.RoleAdmin,
		},
		{
			name: "demoted pending administrator", originalURL: "/ingress/alice-12ab34cd/", cookie: accessToken,
			wantStatus: http.StatusForbidden, status: model.StatusPending, role: model.RoleUser,
		},
		{
			name: "disabled user", originalURL: "/ingress/alice-12ab34cd/", cookie: accessToken,
			wantStatus: http.StatusForbidden, status: model.StatusInactive, role: model.RoleUser,
		},
	}

	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatalf("add Kubernetes scheme: %v", err)
	}
	if err := batch.AddToScheme(scheme); err != nil {
		t.Fatalf("add Volcano scheme: %v", err)
	}
	panel := &batch.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "tb-12ab34cd",
			Namespace: config.GetConfig().Namespaces.Job,
			Labels: map[string]string{
				crclient.LabelKeyTaskUser: "alice",
			},
		},
		Status: batch.JobStatus{State: batch.JobState{Phase: batch.Pending}},
	}
	client := fake.NewClientBuilder().WithScheme(scheme).WithObjects(panel).Build()
	mgr := &TensorboardMgr{service: tensorboardservice.NewTensorboardService(client, nil)}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := db.Model(&user).Updates(map[string]any{"status": tt.status, "role": tt.role}).Error; err != nil {
				t.Fatal(err)
			}
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			request := httptest.NewRequest(http.MethodGet, "/api/tensorboard/auth", http.NoBody)
			request.Header.Set("X-Original-URL", tt.originalURL)
			if tt.cookie != "" {
				request.AddCookie(&http.Cookie{Name: tensorboardAccessCookie, Value: tt.cookie})
			}
			context.Request = request

			mgr.AuthorizeIngress(context)
			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
		})
	}
}

func ingressUserFixture(t *testing.T) (*gorm.DB, model.User) {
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
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	previous := *query.Q
	query.SetDefault(db)
	t.Cleanup(func() { *query.Q = previous })
	user := model.User{Name: "alice", Space: "alice", Status: model.StatusActive, Role: model.RoleUser}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	return db, user
}

func TestUserCreateAccessSessionCookieSecurity(t *testing.T) {
	previousMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(previousMode) })
	t.Setenv("CRATER_DEBUG_CONFIG_PATH", "testdata/config.yaml")
	gin.SetMode(gin.DebugMode)
	jobNamespace := config.GetConfig().Namespaces.Job

	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatalf("add Kubernetes scheme: %v", err)
	}
	if err := batch.AddToScheme(scheme); err != nil {
		t.Fatalf("add Volcano scheme: %v", err)
	}
	panel := &batch.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "tb-12ab34cd",
			Namespace: jobNamespace,
			Labels: map[string]string{
				crclient.LabelKeyTaskUser: "alice",
			},
		},
		Status: batch.JobStatus{State: batch.JobState{Phase: batch.Running}},
	}
	client := fake.NewClientBuilder().WithScheme(scheme).WithObjects(panel).Build()
	mgr := &TensorboardMgr{service: tensorboardservice.NewTensorboardService(client, nil)}

	tests := []struct {
		name       string
		mode       string
		xfp        string
		wantSecure bool
	}{
		{name: "debug plain http allows insecure cookie", mode: gin.DebugMode, wantSecure: false},
		{name: "debug https keeps secure cookie", mode: gin.DebugMode, xfp: "https", wantSecure: true},
		{name: "release always requires secure cookie", mode: gin.ReleaseMode, wantSecure: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(tt.mode)
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Params = gin.Params{{Key: "id", Value: "12ab34cd"}}
			interutil.SetJWTContext(context, interutil.JWTMessage{Username: "alice"})
			request := httptest.NewRequest(http.MethodPost, "/api/v1/tensorboard/12ab34cd/access", http.NoBody)
			request.Header.Set("Authorization", "Bearer signed-token")
			if tt.xfp != "" {
				request.Header.Set("X-Forwarded-Proto", tt.xfp)
			}
			context.Request = request

			mgr.UserCreateAccessSession(context)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", recorder.Code)
			}
			cookies := recorder.Result().Cookies()
			if len(cookies) != 1 {
				t.Fatalf("expected 1 cookie, got %d", len(cookies))
			}
			if cookies[0].Secure != tt.wantSecure {
				t.Fatalf("cookie.Secure = %v, want %v", cookies[0].Secure, tt.wantSecure)
			}
		})
	}
}
