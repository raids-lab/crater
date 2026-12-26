package image

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/imageregistry"
)

type quotaRegistry struct {
	imageregistry.ImageRegistryInterface
	writes int
}

func (r *quotaRegistry) UpdateQuotaForProject(context.Context, string, int64) error {
	r.writes++
	return nil
}

func (r *quotaRegistry) GetProjectDetail(_ context.Context, username string) (imageregistry.PorjetcDetail, error) {
	return imageregistry.PorjetcDetail{ProjectName: "user-" + username, UsedSize: 1 << 30, TotalSize: 8 << 30}, nil
}

func TestUserProjectQuotaIsReadOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	registry := &quotaRegistry{}
	mgr := &ImagePackMgr{imageRegistry: registry}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{Username: "alice", RolePlatform: model.RoleUser})
	})
	mgr.RegisterProtected(router.Group("/api/v1/images"))

	const path = "/api/v1/images/quota"
	for _, body := range []string{`{"size":10737418240}`, `{`} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		var resp resputil.Response[any]
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if w.Code != http.StatusForbidden || resp.Code != bizerr.Forbidden.PermissionDenied || resp.Message == "" {
			t.Errorf("POST %q: status=%d body=%s", body, w.Code, w.Body)
		}
	}
	if registry.writes != 0 {
		t.Errorf("unexpected Harbor quota writes: %d", registry.writes)
	}

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, http.NoBody))
	var resp resputil.Response[GetProjectDetailResponse]
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	want := GetProjectDetailResponse{Project: "user-alice", Used: 1, Quota: 8}
	if w.Code != http.StatusOK || resp.Code != resputil.OK || resp.Data != want {
		t.Errorf("GET: status=%d body=%s", w.Code, w.Body)
	}
}

func TestCudaBaseImageWriteRoutesAreAdminOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	mgr := &ImagePackMgr{}
	mgr.RegisterProtected(router.Group("/api/v1/images"))
	mgr.RegisterAdmin(router.Group("/api/v1/admin/images"))

	routes := make(map[string]bool)
	for _, route := range router.Routes() {
		routes[route.Method+" "+route.Path] = true
	}

	want := []string{
		http.MethodGet + " /api/v1/images/cudabaseimage",
		http.MethodPost + " /api/v1/admin/images/cudabaseimage",
		http.MethodDelete + " /api/v1/admin/images/cudabaseimage/:id",
	}
	for _, route := range want {
		if !routes[route] {
			t.Errorf("missing route %s", route)
		}
	}

	forbidden := []string{
		http.MethodPost + " /api/v1/images/cudabaseimage",
		http.MethodDelete + " /api/v1/images/cudabaseimage/:id",
	}
	for _, route := range forbidden {
		if routes[route] {
			t.Errorf("user route must not expose CUDA mutation: %s", route)
		}
	}
}
