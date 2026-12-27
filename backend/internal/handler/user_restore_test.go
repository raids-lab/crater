// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

func restoreTestRequest(t *testing.T, admin bool, body string) *httptest.ResponseRecorder {
	t.Helper()
	role := model.RoleUser
	if admin {
		role = model.RoleAdmin
	}
	router := gin.New()
	router.POST("/users/:name/restore", func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{UserID: 99, Username: "test-admin", RolePlatform: role})
		(&UserMgr{}).AdminRestoreUser(c)
	})
	request := httptest.NewRequest("POST", "/users/"+firstLoginUsername+"/restore", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	result := httptest.NewRecorder()
	router.ServeHTTP(result, request)
	return result
}
func recoveryBody(t *testing.T, id uint) string {
	t.Helper()
	body, err := json.Marshal(RestoreUserReq{UserID: id, Reason: "Verified directory owner, space and project access against administrator records", IdentityVerified: true, SpaceVerified: true, ProjectsVerified: true})
	requireRecoveryNoError(t, err)
	return string(body)
}

func TestAuthenticationDeletedLDAPAccountAndRestoration(t *testing.T) {
	mgr, db := newFirstLoginHarness(t, true, false)
	requireRecoveryNoError(t, db.AutoMigrate(&model.OperationLog{}))
	session := firstSession(t, mgr)
	var original model.User
	requireRecoveryNoError(t, db.First(&original, session.User.ID).Error)
	if original.LDAPIdentity == "" {
		t.Fatal("stable directory identity was not persisted")
	}
	var originalAssociation model.UserAccount
	requireRecoveryNoError(t, db.First(&originalAssociation).Error)
	// Use the actual administrator deletion handler.
	router := gin.New()
	router.DELETE("/users/:name", (&UserMgr{}).DeleteUser)
	deleted := httptest.NewRecorder()
	router.ServeHTTP(deleted, httptest.NewRequest("DELETE", "/users/"+original.Name, http.NoBody))
	requireAuthResponse(t, deleted, 200, 0)
	requireAuthResponse(t, requestFirstLDAPLogin(t, mgr, firstLoginPassword), 403, bizerr.Forbidden.AccountDeleted)
	assertFirstLoginRowCounts(t, db, 1, 1)
	var afterDeletedLogin model.UserAccount
	requireRecoveryNoError(t, db.First(&afterDeletedLogin).Error)
	if !reflect.DeepEqual(originalAssociation, afterDeletedLogin) {
		t.Fatal("deleted login changed project membership or billing")
	}
	assertDeletedUserVisibility(t, &original)
	body := recoveryBody(t, original.ID)
	requireAuthResponse(t, restoreTestRequest(t, false, body), 403, bizerr.Forbidden.PermissionDenied)
	requireAuthResponse(t, restoreTestRequest(t, true, strings.Replace(body, "true", "false", 1)), 400, bizerr.BadRequest.ParameterError)
	requireAuthResponse(t, restoreTestRequest(t, true, body), 200, 0)
	var restored model.User
	requireRecoveryNoError(t, db.First(&restored, original.ID).Error)
	if restored.ID != original.ID || restored.Space != original.Space || restored.ExtraBalance != original.ExtraBalance || restored.SessionVersion != original.SessionVersion+1 {
		t.Fatal("restoration changed ownership/balance or failed to revoke sessions")
	}
	for _, path := range []string{"check", "probe"} {
		requireAuthResponse(t, authRequest(t, mgr, path, "", session.AccessToken), 401, bizerr.Auth.TokenInvalid)
	}
	requireAuthResponse(t, authRequest(t, mgr, "refresh", `{"refreshToken":"`+session.RefreshToken+`"}`, ""), 401, bizerr.Auth.TokenInvalid)
	next := firstSession(t, mgr)
	if next.User.ID != original.ID {
		t.Fatal("restoration created a new account")
	}
	requireAuthResponse(t, authRequest(t, mgr, "probe", "", next.AccessToken), 200, 0)
	requireAuthResponse(t, authRequest(t, mgr, "refresh", `{"refreshToken":"`+next.RefreshToken+`"}`, ""), 200, 0)
	var afterLogin model.User
	requireRecoveryNoError(t, db.First(&afterLogin, original.ID).Error)
	if afterLogin.ExtraBalance != original.ExtraBalance {
		t.Fatal("login reissued initial credit")
	}
	assertFirstLoginRowCounts(t, db, 1, 1)
	var restoredAssociation model.UserAccount
	requireRecoveryNoError(t, db.First(&restoredAssociation).Error)
	if !reflect.DeepEqual(originalAssociation, restoredAssociation) {
		t.Fatal("restoration or fresh login changed project membership or reissued credit")
	}
	var logs []model.OperationLog
	if err := db.Find(&logs).Error; err != nil || len(logs) != 1 || logs[0].OperationType != "restore_user" || !strings.Contains(string(logs[0].Details), "99") {
		t.Fatal("missing recovery audit record", err)
	}
	requireAuthResponse(t, restoreTestRequest(t, true, body), 409, bizerr.Conflict.ResourceStatusError)
}

func TestAuthenticationRecoveryIdentityMismatchAndAuditRollback(t *testing.T) {
	for _, state := range []string{"identity mismatch", "audit failure", recoveryLegacyCase} {
		t.Run(state, func(t *testing.T) {
			mgr, db := newFirstLoginHarness(t, false, false)
			requireRecoveryNoError(t, db.AutoMigrate(&model.OperationLog{}))
			session := firstSession(t, mgr)
			requireRecoveryNoError(t, db.Delete(&model.User{}, session.User.ID).Error)
			if state == "identity mismatch" {
				requireRecoveryNoError(t, db.Unscoped().Model(&model.User{}).Where("id = ?", session.User.ID).Update("ldap_identity", "another-directory-person").Error)
			}
			if state == recoveryLegacyCase {
				requireRecoveryNoError(t, db.Unscoped().Model(&model.User{}).Where("id = ?", session.User.ID).Update("ldap_identity", "").Error)
			}
			if state == "audit failure" {
				requireRecoveryNoError(t, db.Callback().Create().Before("gorm:create").Register("test:audit-failure", func(tx *gorm.DB) {
					if tx.Statement.Table == "operation_logs" {
						_ = tx.AddError(authTestError("audit unavailable"))
					}
				}))
			}
			status, code := 403, bizerr.Forbidden.DirectoryIdentityMismatch
			if state == "audit failure" {
				status, code = 500, bizerr.Internal.DatabaseError
			}
			if state == recoveryLegacyCase {
				status, code = 200, 0
			}
			requireAuthResponse(t, restoreTestRequest(t, true, recoveryBody(t, session.User.ID)), status, code)
			var user model.User
			requireRecoveryNoError(t, db.Unscoped().First(&user, session.User.ID).Error)
			if state != recoveryLegacyCase && (!user.DeletedAt.Valid || user.SessionVersion != 0) {
				t.Fatal("failed recovery changed the account")
			}
			if state == recoveryLegacyCase && (user.DeletedAt.Valid || user.LDAPIdentity == "") {
				t.Fatal("verified legacy recovery did not bind stable identity")
			}
			requireAuthResponse(t, requestFirstLDAPLogin(t, mgr, firstLoginPassword), map[bool]int{true: 200, false: 403}[state == recoveryLegacyCase], map[bool]bizerr.BizCode{true: 0, false: bizerr.Forbidden.AccountDeleted}[state == recoveryLegacyCase])
		})
	}
}

func TestAuthenticationReassignedDirectoryCannotLogin(t *testing.T) {
	mgr, db := newFirstLoginHarness(t, false, false)
	session := firstSession(t, mgr)
	requireRecoveryNoError(t, db.Model(&model.User{}).Where("id = ?", session.User.ID).Update("ldap_identity", "original-person-id").Error)
	requireAuthResponse(t, requestFirstLDAPLogin(t, mgr, firstLoginPassword), 403, bizerr.Forbidden.DirectoryIdentityMismatch)
	// A profile update cannot supply or overwrite the authentication identity.
	var attr model.UserAttribute
	if err := json.Unmarshal([]byte(`{"DirectoryIdentity":"attacker","directoryIdentity":"attacker"}`), &attr); err != nil || attr.DirectoryIdentity != "" {
		t.Fatal("profile JSON can inject directory identity")
	}
	config.GetConfig().Auth.Normal.AllowRegister = true
	requireAuthResponse(t, authRequest(t, mgr, "signup", `{"username":"ab","password":"valid-password"}`, ""), 200, 0)
	requireAuthResponse(t, authRequest(t, mgr, "signup", `{"username":"ab","password":"valid-password"}`, ""), 409, bizerr.Conflict.ResourceAlreadyExists)
}

const recoveryLegacyCase = "legacy"

func requireRecoveryNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func assertDeletedUserVisibility(t *testing.T, original *model.User) {
	t.Helper()
	list := gin.New()
	list.GET("/users", (&UserMgr{}).AdminListUsers)
	for _, includeDeleted := range []bool{false, true} {
		result := httptest.NewRecorder()
		path := "/users"
		if includeDeleted {
			path += "?includeDeleted=true"
		}
		list.ServeHTTP(result, httptest.NewRequest("GET", path, http.NoBody))
		requireAuthResponse(t, result, 200, 0)
		var response struct {
			Data []UserResp `json:"data"`
		}
		requireRecoveryNoError(t, json.Unmarshal(result.Body.Bytes(), &response))
		if (!includeDeleted && len(response.Data) != 0) || (includeDeleted && (len(response.Data) != 1 || response.Data[0].DeletedAt == nil || response.Data[0].Space != original.Space)) {
			t.Fatal("deleted user visibility is incorrect")
		}
	}
}

func TestAuthenticationDirectoryMigration(t *testing.T) {
	mgr, db := newFirstLoginHarness(t, false, false)
	requireRecoveryNoError(t, db.AutoMigrate(&model.OperationLog{}))
	session := firstSession(t, mgr)
	server := &config.GetConfig().Auth.LDAP.Server
	server.Address = startFirstLoginLDAP(t, firstLoginEntry(firstLoginUsername, false))
	if next := firstSession(t, mgr); next.User.ID != session.User.ID {
		t.Fatal("endpoint change created another account")
	}

	base := server.BaseDN
	server.BaseDN = "dc=other"
	requireAuthResponse(t, requestFirstLDAPLogin(t, mgr, firstLoginPassword), 403, bizerr.Forbidden.DirectoryIdentityMismatch)
	server.BaseDN = base
	server.DirectoryID = "independent-directory"
	requireAuthResponse(t, requestFirstLDAPLogin(t, mgr, firstLoginPassword), 403, bizerr.Forbidden.DirectoryIdentityMismatch)

	requireRecoveryNoError(t, db.Delete(&model.User{}, session.User.ID).Error)
	body := recoveryBody(t, session.User.ID)
	requireAuthResponse(t, restoreTestRequest(t, true, body), 403, bizerr.Forbidden.DirectoryIdentityMismatch)
	server.DirectoryID = ""
	requireAuthResponse(t, restoreTestRequest(t, true, body), 200, 0)
}
