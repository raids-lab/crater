package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

func TestUserFieldsEndpoint(t *testing.T) {
	cfg := config.GetConfig()
	previous := *cfg
	t.Cleanup(func() { *cfg = previous })
	cfg.UserFields = map[string]config.UserFieldConfig{
		"identity": {Labels: map[string]string{"en": "Position"}},
	}
	cfg.Auth.LDAP.Server.BindPassword = "must-not-appear-in-presentation"
	recorder := httptest.NewRecorder()
	router := gin.New()
	(&SystemConfigMgr{}).RegisterAdmin(router.Group("/v1/admin/system-config"))
	router.ServeHTTP(recorder, httptest.NewRequest("GET", "/v1/admin/system-config/user-fields", http.NoBody))
	var response resputil.Response[map[string]config.UserFieldPresentation]
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != 200 || response.Code != 0 || !response.Data["identity"].Editable || response.Data["identity"].Labels["en"] != "Position" {
		t.Fatalf("unexpected field configuration: %s", recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "must-not-appear") {
		t.Fatal("configuration exposed a credential")
	}
	if len(response.Data) != 1 {
		t.Fatal("endpoint must return only supported presentation fields")
	}
}

func TestUserFieldsNicknameDisclosure(t *testing.T) {
	cfg := config.GetConfig()
	previous := *cfg
	t.Cleanup(func() { *cfg = previous })
	for _, tc := range []struct {
		name            string
		enabled, public bool
		viewer          uint
		role            model.Role
		nickname, want  string
	}{
		{"private to other", true, false, 2, model.RoleUser, "private name", "login"},
		{"visible to self", true, false, 1, model.RoleUser, "private name", "private name"},
		{"visible to admin", true, false, 2, model.RoleAdmin, "private name", "private name"},
		{"public", true, true, 2, model.RoleUser, "public name", "public name"},
		{"disabled", false, false, 1, model.RoleUser, "private name", "login"},
		{"empty", true, true, 2, model.RoleUser, "", "login"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg.UserFields = map[string]config.UserFieldConfig{}
			if tc.enabled {
				cfg.UserFields["nickname"] = config.UserFieldConfig{ShowToAll: tc.public}
			}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			util.SetJWTContext(c, util.JWTMessage{UserID: tc.viewer, RolePlatform: tc.role})
			original := model.UserAttribute{Nickname: "stale copied nickname"}
			got := visibleUserAttributes(c, 1, "login", tc.nickname, &original)
			if got.Nickname != tc.want {
				t.Fatalf("nickname = %q, want %q", got.Nickname, tc.want)
			}
			if original.Nickname != "stale copied nickname" {
				t.Fatal("filter changed stored attributes")
			}
		})
	}
}
