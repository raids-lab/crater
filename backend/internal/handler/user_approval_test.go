package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/constants"
)

func setUserApprovalRequired(t *testing.T, mgr *AuthMgr, required bool) {
	t.Helper()
	if err := mgr.configService.SetUserApprovalRequired(t.Context(), required); err != nil {
		t.Fatal(err)
	}
}

func loadApprovalUser(t *testing.T, db *gorm.DB, name string) model.User {
	t.Helper()
	var user model.User
	if err := db.Where("name = ?", name).First(&user).Error; err != nil {
		t.Fatal(err)
	}
	return user
}

func TestUserApprovalSignupAndLogin(t *testing.T) {
	for _, required := range []bool{false, true} {
		t.Run(map[bool]string{false: "disabled", true: "enabled"}[required], func(t *testing.T) {
			mgr, db := newFirstLoginHarness(t, false, false)
			config.GetConfig().Auth.Normal.AllowRegister = true
			config.GetConfig().Auth.Normal.AllowLogin = true
			setUserApprovalRequired(t, mgr, required)
			status, code := http.StatusOK, bizerr.BizCode(0)
			if required {
				status, code = http.StatusForbidden, bizerr.Forbidden.UserPendingApproval
			}
			response := authRequest(t, mgr, "signup", `{"username":"signup-user","password":"password"}`, "")
			requireAuthResponse(t, response, status, code)
			user := loadApprovalUser(t, db, "signup-user")
			if (user.Status == model.StatusPending) != required {
				t.Fatalf("new user status=%s, required=%t", user.Status, required)
			}
			body := `{"auth":"normal","username":"signup-user","password":"password"}`
			requireAuthResponse(t, authRequest(t, mgr, "login", body, ""), status, code)
			setUserApprovalRequired(t, mgr, false)
			requireAuthResponse(t, authRequest(t, mgr, "login", body, ""), http.StatusOK, 0)
			if loadApprovalUser(t, db, user.Name).Status != model.StatusActive {
				t.Fatal("login did not persist automatic approval")
			}
			setUserApprovalRequired(t, mgr, true)
			requireAuthResponse(t, authRequest(t, mgr, "login", body, ""), http.StatusOK, 0)
		})
	}
}

func TestUserApprovalLDAPAndAttributeSync(t *testing.T) {
	mgr, db := newFirstLoginHarness(t, false, false)
	setUserApprovalRequired(t, mgr, true)
	requireAuthResponse(t, requestFirstLDAPLogin(t, mgr, firstLoginPassword), http.StatusForbidden, bizerr.Forbidden.UserPendingApproval)
	user := loadApprovalUser(t, db, firstLoginUsername)
	if user.Status != model.StatusPending {
		t.Fatal("LDAP account was automatically approved")
	}
	attr := user.Attributes.Data()
	attr.Nickname = "Updated LDAP nickname"
	if err := mgr.updateUserIfNeeded(t.Context(), &user, &attr); err != nil {
		t.Fatal(err)
	}
	if loadApprovalUser(t, db, user.Name).Status != model.StatusPending {
		t.Fatal("LDAP attribute synchronization changed approval")
	}
}

func TestUserApprovalSessionGates(t *testing.T) {
	for _, path := range []string{"check", "refresh"} {
		for _, required := range []bool{false, true} {
			t.Run(path+map[bool]string{false: "/disabled", true: "/enabled"}[required], func(t *testing.T) {
				mgr, db := newFirstLoginHarness(t, false, false)
				session := firstSession(t, mgr)
				if err := db.Model(&model.User{}).Where("id = ?", session.User.ID).Update("status", model.StatusPending).Error; err != nil {
					t.Fatal(err)
				}
				setUserApprovalRequired(t, mgr, required)
				body := `{"refreshToken":"` + session.RefreshToken + `"}`
				status, code := http.StatusOK, bizerr.BizCode(0)
				if required {
					status, code = http.StatusForbidden, bizerr.Forbidden.UserPendingApproval
				}
				requireAuthResponse(t, authRequest(t, mgr, path, body, session.AccessToken), status, code)
				if (loadApprovalUser(t, db, firstLoginUsername).Status == model.StatusPending) != required {
					t.Fatal("session approval was not persisted as expected")
				}
			})
		}
	}
}

func TestUserApprovalUsesCurrentDatabaseRole(t *testing.T) {
	mgr, db := newFirstLoginHarness(t, false, false)
	session := firstSession(t, mgr)
	setUserApprovalRequired(t, mgr, true)
	user := db.Model(&model.User{}).Where("id = ?", session.User.ID)
	if err := user.Updates(map[string]any{"status": model.StatusPending, "role": model.RoleAdmin}).Error; err != nil {
		t.Fatal(err)
	}
	requireAuthResponse(t, authRequest(t, mgr, "check", "", session.AccessToken), http.StatusOK, 0)
	adminSession := firstSession(t, mgr)
	if err := user.Update("role", model.RoleUser).Error; err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"check", "refresh", "switch", "probe"} {
		body := `{"refreshToken":"` + adminSession.RefreshToken + `","accountID":1}`
		requireAuthResponse(t, authRequest(t, mgr, path, body, adminSession.AccessToken), http.StatusForbidden, bizerr.Forbidden.UserPendingApproval)
	}
}

func TestUserApprovalConfigFailureStopsAuthentication(t *testing.T) {
	mgr, db := newFirstLoginHarness(t, false, false)
	session := firstSession(t, mgr)
	if err := db.Migrator().DropTable(&model.SystemConfig{}); err != nil {
		t.Fatal(err)
	}
	requireAuthResponse(t, authRequest(t, mgr, "check", "", session.AccessToken), http.StatusInternalServerError, bizerr.Internal.DatabaseError)
	body := `{"refreshToken":"` + session.RefreshToken + `"}`
	requireAuthResponse(t, authRequest(t, mgr, "refresh", body, ""), http.StatusInternalServerError, bizerr.Internal.DatabaseError)
	requireAuthResponse(t, requestFirstLDAPLogin(t, mgr, firstLoginPassword), http.StatusInternalServerError, bizerr.Internal.DatabaseError)
	config.GetConfig().Auth.Normal.AllowRegister = true
	requireAuthResponse(t, authRequest(t, mgr, "signup", `{"username":"blocked-user","password":"password"}`, ""), http.StatusInternalServerError, bizerr.Internal.DatabaseError)
	var count int64
	if err := db.Model(&model.User{}).Where("name = ?", "blocked-user").Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("failed signup created user: count=%d err=%v", count, err)
	}
}

//nolint:gocyclo // Keep configuration, filtering, approval and audit rollback on one HTTP fixture.
func TestUserApprovalAdminRoutesAndAudit(t *testing.T) {
	mgr, db := newFirstLoginHarness(t, false, false)
	if err := db.AutoMigrate(&model.OperationLog{}); err != nil {
		t.Fatal(err)
	}
	setUserApprovalRequired(t, mgr, true)
	requireAuthResponse(t, requestFirstLDAPLogin(t, mgr, firstLoginPassword), http.StatusForbidden, bizerr.Forbidden.UserPendingApproval)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{Username: "reviewer", RolePlatform: model.RoleAdmin})
	})
	(&UserMgr{}).RegisterAdmin(router.Group("/users"))
	(&SystemConfigMgr{service: mgr.configService}).RegisterAdmin(router.Group("/config"))
	request := func(method, path, body string, status int, code bizerr.BizCode) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, r)
		requireAuthResponse(t, w, status, code)
		return w
	}
	request(http.MethodPut, "/config/user-approval", `{}`, http.StatusBadRequest, bizerr.BadRequest.ParameterError)
	request(http.MethodPut, "/config/user-approval", `{"enabled":"true"}`, http.StatusBadRequest, bizerr.BadRequest.ParameterError)
	for _, enabled := range []string{"false", "true"} {
		request(http.MethodPut, "/config/user-approval", `{"enabled":`+enabled+`}`, http.StatusOK, 0)
		w := request(http.MethodGet, "/config/user-approval", "", http.StatusOK, 0)
		var response resputil.Response[UserApprovalConfigResp]
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Data.Enabled != (enabled == "true") {
			t.Fatalf("configuration readback: %s, %v", w.Body.String(), err)
		}
	}
	w := request(http.MethodGet, "/users?page=1&status=1", "", http.StatusOK, 0)
	var page resputil.Response[resputil.Page[UserResp]]
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || len(page.Data.Items) != 1 || page.Data.Items[0].Status != model.StatusPending {
		t.Fatalf("pending filter: %s, %v", w.Body.String(), err)
	}
	request(http.MethodGet, "/users?status=invalid", "", http.StatusBadRequest, bizerr.BadRequest.ParameterError)
	request(http.MethodPut, "/users/missing/approval", "", http.StatusNotFound, bizerr.NotFound.DataBaseNotFound)
	request(http.MethodPut, "/users/"+firstLoginUsername+"/approval", "", http.StatusOK, 0)
	if loadApprovalUser(t, db, firstLoginUsername).Status != model.StatusActive {
		t.Fatal("approval was not saved")
	}
	var log model.OperationLog
	if err := db.First(&log).Error; err != nil {
		t.Fatal(err)
	}
	if log.Operator != "reviewer" || log.OperationType != constants.OpTypeApproveUser || log.Target != firstLoginUsername {
		t.Fatalf("approval audit = %+v", log)
	}
	if err := db.Model(&model.User{}).Where("name = ?", firstLoginUsername).Update("status", model.StatusInactive).Error; err != nil {
		t.Fatal(err)
	}
	request(http.MethodPut, "/users/"+firstLoginUsername+"/approval", "", http.StatusBadRequest, bizerr.BadRequest.ParameterError)
	if loadApprovalUser(t, db, firstLoginUsername).Status != model.StatusInactive {
		t.Fatal("approval reactivated a disabled user")
	}
	if err := db.Model(&model.User{}).Where("name = ?", firstLoginUsername).Update("status", model.StatusPending).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Migrator().DropTable(&model.OperationLog{}); err != nil {
		t.Fatal(err)
	}
	request(http.MethodPut, "/users/"+firstLoginUsername+"/approval", "", http.StatusInternalServerError, bizerr.Internal.DatabaseError)
	if loadApprovalUser(t, db, firstLoginUsername).Status != model.StatusPending {
		t.Fatal("audit failure did not roll back approval")
	}
}
