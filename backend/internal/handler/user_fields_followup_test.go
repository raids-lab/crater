// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"k8s.io/utils/ptr"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

func TestUserFieldsProjectCandidatePrivacy(t *testing.T) {
	mgr, _ := newFirstLoginHarness(t, false, false)
	user, err := mgr.createUser(t.Context(), "outside-project", nil, &model.UserAttribute{Phone: ptr.To("private-phone"), Nickname: "project candidate"})
	if err != nil {
		t.Fatal(err)
	}
	config.GetConfig().UserFields = map[string]config.UserFieldConfig{"phone": {}, "nickname": {}}
	for _, tc := range []struct {
		name            string
		role            model.Role
		id              uint
		public, visible bool
	}{
		{"private to other", model.RoleUser, user.ID + 1, false, false},
		{"admin", model.RoleAdmin, user.ID + 1, false, true},
		{"self", model.RoleUser, user.ID, false, true},
		{"public", model.RoleUser, user.ID + 1, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config.GetConfig().UserFields["phone"] = config.UserFieldConfig{ShowToAll: tc.public}
			config.GetConfig().UserFields["nickname"] = config.UserFieldConfig{ShowToAll: tc.public}
			wantNickname := user.Name
			if tc.visible {
				wantNickname = "project candidate"
			}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			util.SetJWTContext(c, util.JWTMessage{UserID: tc.id, RolePlatform: tc.role})
			rows, err := (&AccountMgr{}).getUsersOutOfAccount(c, model.DefaultAccountID+1)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != 1 || rows[0].ID != user.ID {
				t.Fatalf("unexpected candidates: %+v", rows)
			}
			attr := rows[0].Attributes.Data()
			if (attr.Phone != nil) != tc.visible || attr.Nickname != wantNickname {
				t.Fatalf("unexpected profile: %+v", attr)
			}

			c.Request = httptest.NewRequest(http.MethodGet, "/?page=1&page_size=1", http.NoBody)
			request, err := bindAccountMembersPageQuery(c)
			if err != nil {
				t.Fatal(err)
			}
			members, total, err := (&AccountMgr{}).getUsersInAccountPage(c, model.DefaultAccountID, request)
			if err != nil {
				t.Fatal(err)
			}
			if total != 1 || len(members) != 1 {
				t.Fatalf("unexpected members: %+v, total=%d, err=%v", members, total, err)
			}
			member := members[0].Attributes.Data()
			if (member.Phone != nil) != tc.visible || member.Nickname != wantNickname {
				t.Fatalf("paged member disclosed wrong profile: %+v", member)
			}
		})
	}
}

func TestUserFieldsDatasetCandidatesUseCanonicalColumns(t *testing.T) {
	mgr, db := newFirstLoginHarness(t, false, false)
	if err := db.AutoMigrate(&model.Dataset{}, &model.UserDataset{}); err != nil {
		t.Fatal(err)
	}
	dataset := model.Dataset{Name: "candidate-test"}
	if err := db.Create(&dataset).Error; err != nil {
		t.Fatal(err)
	}
	user, err := mgr.createUser(t.Context(), "canonical-user", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	config.GetConfig().UserFields = map[string]config.UserFieldConfig{"nickname": {}}
	// No copied ID/name; stale nickname and private fields must never drive this response.
	if err := db.Model(user).Updates(map[string]any{"nickname": "canonical nickname", "attributes": datatypes.NewJSONType(model.UserAttribute{Nickname: "stale", Phone: ptr.To("private")})}).Error; err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{UserID: user.ID, RolePlatform: model.RoleAdmin})
		c.Next()
	})
	r.GET("/dataset/:datasetId/usersNotIn", (&DatasetMgr{}).ListUsersOutOfDataset)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/dataset/1/usersNotIn", http.NoBody))
	var body struct{ Data []map[string]any }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data) != 1 {
		t.Fatalf("unexpected response: %s", rec.Body.String())
	}
	row := body.Data[0]
	if len(row) != 3 || row["id"] != float64(user.ID) || row["name"] != user.Name || row["nickname"] != "canonical nickname" {
		t.Fatalf("unexpected candidate: %v", row)
	}
	if err := db.Create(&model.UserDataset{UserID: user.ID, DatasetID: dataset.ID}).Error; err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/dataset/1/usersNotIn", http.NoBody))
	var empty struct{ Data json.RawMessage }
	if err := json.Unmarshal(rec.Body.Bytes(), &empty); err != nil {
		t.Fatal(err)
	}
	if string(empty.Data) != "[]" {
		t.Fatalf("empty candidates must remain an array: %s", rec.Body.String())
	}
}

func TestAuthenticationExpiryByMethod(t *testing.T) {
	mgr, db := newFirstLoginHarness(t, false, false)
	config.GetConfig().Auth.LDAP.AttributeMapping.ExpiredAt = "accountExpires"
	old := "2030-01-01T00:00:00Z"
	next := "2030-01-02T00:00:00Z"
	user, err := mgr.createUser(t.Context(), "expiry-test", nil, &model.UserAttribute{ExpiredAt: &old})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name           string
		method         AuthMethod
		incoming, want *string
	}{
		{"local preserves", AuthMethodNormal, nil, &old},
		{"LDAP updates", AuthMethodLDAP, &next, &next},
		{"LDAP clears", AuthMethodLDAP, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := mgr.updateUserIfNeeded(t.Context(), user, &model.UserAttribute{ExpiredAt: tc.incoming}, tc.method); err != nil {
				t.Fatal(err)
			}
			if err := db.First(user, user.ID).Error; err != nil {
				t.Fatal(err)
			}
			actual := user.Attributes.Data().ExpiredAt
			if (actual == nil) != (tc.want == nil) || actual != nil && *actual != *tc.want {
				t.Fatalf("expiry = %v, want %v", actual, tc.want)
			}
		})
	}
}
