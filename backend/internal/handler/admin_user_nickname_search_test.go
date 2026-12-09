// Copyright 2026 The Crater Project Team, RAIDS-Lab
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"k8s.io/utils/ptr"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/middleware"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/testpostgres"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/utils"
)

const nicknameSearchUserList = "/api/v1/admin/users"

func TestAdminUserNicknameSearch(t *testing.T) {
	previousMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(previousMode) })
	gin.SetMode(gin.TestMode)
	db := newNicknameSearchTestDB(t)
	const (
		username       = "profile-user"
		adminName      = "administrator"
		oldName        = "OldDisplay"
		newName        = "NewDisplay"
		otherUser      = "same-display"
		historical     = "historical-user"
		matchByName    = "mix-by-name"
		matchByNick    = "by-display"
		lowercase      = "lowercase-display"
		literal        = "literal-display"
		emptyDisplay   = "empty-display"
		missingDisplay = "missing-display"
		jsonUser       = "json-user"
		deletedMatch   = "mix-deleted"
		bannedMatch    = "mix-banned"
	)
	longName := strings.Repeat("长", 64)
	createdAt := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	bannedUntil := utils.GetLocalTime().Add(time.Hour)
	users := []model.User{
		{Name: username, Nickname: oldName, ContainerSysAdminEnabled: true, Attributes: datatypes.NewJSONType(model.UserAttribute{
			ID: 81, Nickname: oldName, UID: ptr.To("1001"), GID: ptr.To("1002"),
		})},
		{Name: adminName, Role: model.RoleAdmin},
		{Name: otherUser, Nickname: oldName},
		{Name: historical, Nickname: "Élodie VisibleHistory"},
		// A newer creation time overrides the ID order in a paged response.
		{Name: matchByName, Nickname: "mix-both", Model: gorm.Model{CreatedAt: createdAt.Add(time.Hour)}},
		{Name: matchByNick, Nickname: "mix-display"},
		{Name: "mix-role-mismatch", Role: model.RoleGuest},
		{Name: "role-mismatch", Nickname: "mix-role-mismatch", Role: model.RoleGuest},
		{Name: "mix-status-mismatch", Status: model.StatusInactive},
		{Name: "status-mismatch", Nickname: "mix-status-mismatch", Status: model.StatusInactive},
		{Name: bannedMatch, BannedTimestamp: &bannedUntil},
		{Name: "banned", Nickname: bannedMatch, BannedTimestamp: &bannedUntil},
		{Name: deletedMatch},
		{Name: "deleted", Nickname: deletedMatch},
		{Name: emptyDisplay},
		{Name: missingDisplay, Nickname: "ColumnWithoutKey"},
		{Name: jsonUser, Nickname: "ColumnWithNull"},
		{Name: "long-display", Nickname: longName},
		{Name: "Name%_\\end"},
		{Name: "NameXY\\end"},
		{Name: literal, Nickname: `中文 O'Reilly%_\end .*()|^$+?[]{}`},
		{Name: "wildcard-decoy", Nickname: `中文 O'ReillyXY\end`},
		{Name: lowercase, Nickname: "élodie casefold ΟΣ"},
	}
	ids := insertNicknameSearchUsers(t, db, users, createdAt)
	for name, attributes := range map[string]string{
		historical: `{"nickname":"StaleOnly"}`, emptyDisplay: `{"nickname":"JsonOnly"}`,
		missingDisplay: `{}`, jsonUser: `{"nickname":null}`,
	} {
		requireListSuccess(t, db.Exec("UPDATE users SET attributes = ? WHERE id = ?", attributes, ids[name]).Error)
	}
	requireListSuccess(t, db.Delete(&model.User{}, []uint{ids[deletedMatch], ids["deleted"]}).Error)
	requireListSuccess(t, db.Create(&model.Account{
		Model: gorm.Model{ID: model.DefaultAccountID}, Name: "test-project", Space: "/test-project",
	}).Error)
	requireListSuccess(t, db.Create(&[]model.UserAccount{
		{UserID: ids[username], AccountID: model.DefaultAccountID, Role: model.RoleUser, AccessMode: model.AccessModeRW},
		{UserID: ids[adminName], AccountID: model.DefaultAccountID, Role: model.RoleAdmin, AccessMode: model.AccessModeRW},
	}).Error)

	router := gin.New()
	(&UserMgr{}).RegisterAdmin(router.Group(nicknameSearchUserList, middleware.AuthProtected(nil), middleware.AuthAdmin()))
	makeToken := func(id uint) string {
		token, _, err := util.GetTokenMgr().CreateTokens(&util.JWTMessage{UserID: id, AccountID: model.DefaultAccountID})
		requireListSuccess(t, err)
		return token
	}
	ordinary, admin := makeToken(ids[username]), makeToken(ids[adminName])
	request := func(method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		result := httptest.NewRecorder()
		router.ServeHTTP(result, req)
		return result
	}
	userList := func(search, params string) *httptest.ResponseRecorder {
		return request(http.MethodGet, nicknameSearchUserList+"?search="+url.QueryEscape(search)+params, admin, "")
	}
	requireAuthResponse(t, request(http.MethodGet, nicknameSearchUserList, ordinary, ""),
		http.StatusForbidden, bizerr.Forbidden.PermissionDenied)

	type sqlQuery struct {
		sql  string
		args []any
	}
	var searchQueries []sqlQuery
	requireListSuccess(t, db.Callback().Query().After("gorm:query").Register("test:capture_admin_user_search", func(tx *gorm.DB) {
		statement := tx.Statement.SQL.String()
		if tx.Statement.Table == query.User.TableName() && strings.Contains(strings.ToLower(statement), " like ") {
			searchQueries = append(searchQueries, sqlQuery{statement, append([]any(nil), tx.Statement.Vars...)})
		}
	}))

	for _, search := range []string{"\xff", "alice\x00"} {
		t.Run(fmt.Sprintf("reject search %q", search), func(t *testing.T) {
			searchQueries = nil
			requireAuthResponse(t, userList(search, "&page=1"), http.StatusBadRequest, bizerr.BadRequest.ParameterError)
			requireListField(t, "search SELECT count", len(searchQueries), 0)
		})
	}

	t.Run("administrator renames user", func(t *testing.T) {
		cfg := config.GetConfig()
		previousFields := cfg.UserFields
		cfg.UserFields = map[string]config.UserFieldConfig{"nickname": {}}
		t.Cleanup(func() { cfg.UserFields = previousFields })
		before := readNicknameSearchPage(t, userList(username, "&page_size=1"), 1, 1, 1, ids[username])
		requireListField(t, "initial nickname", before[0].Attributes.Data().Nickname, oldName)
		route := nicknameSearchUserList + "/" + username + "/attributes"
		body := fmt.Sprintf(`{"nickname":%q}`, newName)
		requireAuthResponse(t, request(http.MethodPut, route, ordinary, body), http.StatusForbidden, bizerr.Forbidden.PermissionDenied)
		requireAuthResponse(t, request(http.MethodPut, route, admin, body), http.StatusOK, resputil.OK)
		var saved model.User
		requireListSuccess(t, db.First(&saved, ids[username]).Error)
		attributes := saved.Attributes.Data()
		requireListField(t, "attribute ID", attributes.ID, uint(81))
		requireListField(t, "UID", ptr.Deref(attributes.UID, ""), "1001")
		requireListField(t, "GID", ptr.Deref(attributes.GID, ""), "1002")
		requireListField(t, "role", saved.Role, model.RoleUser)
		requireListField(t, "container grant", saved.ContainerSysAdminEnabled, true)
		requireListField(t, "canonical nickname", saved.Nickname, newName)
		requireListField(t, "existing extension nickname", attributes.Nickname, newName)

		for _, tc := range []struct {
			search, visible string
			id              uint
		}{
			{username, newName, ids[username]},
			{newName, newName, ids[username]},
			{oldName, oldName, ids[otherUser]},
		} {
			t.Run(tc.search, func(t *testing.T) {
				rows := readNicknameSearchPage(t, userList(tc.search, "&page=1"), 1, 10, 1, tc.id)
				requireListField(t, "displayed nickname", rows[0].Attributes.Data().Nickname, tc.visible)
			})
		}
	})

	t.Run("matching and escaping", func(t *testing.T) {
		for _, tc := range []struct {
			query string
			ids   []uint
		}{
			{strings.ToUpper(username), []uint{ids[username]}},
			{"ÉLODIE CASEFOLD", []uint{ids[lowercase]}},
			{"Élodie VisibleHistory", []uint{ids[historical]}}, {"  VISIBLEhistory  ", []uint{ids[historical]}},
			{"élodie visiblehistory", []uint{ids[historical]}}, {"οσ", []uint{ids[lowercase]}}, {"ος", []uint{ids[lowercase]}},
			{"StaleOnly", nil}, {"JsonOnly", nil}, {"ColumnWithoutKey", []uint{ids[missingDisplay]}},
			{"ColumnWithNull", []uint{ids[jsonUser]}}, {jsonUser, []uint{ids[jsonUser]}},
			{emptyDisplay, []uint{ids[emptyDisplay]}}, {missingDisplay, []uint{ids[missingDisplay]}},
			{longName, []uint{ids["long-display"]}}, {"中文", []uint{ids["wildcard-decoy"], ids[literal]}},
			{`O'REILLY%_\end`, []uint{ids[literal]}}, {`NAME%_\END`, []uint{ids["Name%_\\end"]}},
			{`.*()|^$+?[]{}`, []uint{ids[literal]}}, {".*?", nil},
			{strings.Repeat("长", 128), nil},
		} {
			t.Run(tc.query, func(t *testing.T) {
				readNicknameSearchPage(t, userList(tc.query, "&page=1&sort=-id"), 1, 10, int64(len(tc.ids)), tc.ids...)
			})
		}
		requireAuthResponse(t, userList(strings.Repeat("长", 129), ""), http.StatusBadRequest, bizerr.BadRequest.ParameterError)
	})

	t.Run("array paging sorting and filter scope", func(t *testing.T) {
		const filters = "&role=2&status=2&banned=false"
		searchQueries = nil
		legacy := userList("mix", filters)
		requireAuthResponse(t, legacy, http.StatusOK, resputil.OK)
		var array resputil.Response[[]UserResp]
		requireListSuccess(t, json.Unmarshal(legacy.Body.Bytes(), &array))
		requireListSlice(t, nicknameSearchIDs(array.Data), []uint{ids[matchByName], ids[matchByNick]})
		requireListField(t, "legacy SELECT count", len(searchQueries), 1)
		requireListField(t, "legacy avoids COUNT", strings.Contains(strings.ToLower(searchQueries[0].sql), "count("), false)
		readNicknameSearchPage(t, userList("mix", filters+"&page_size=1"), 1, 1, 2, ids[matchByName])
		readNicknameSearchPage(t, userList("mix", filters+"&page=1"), 1, 10, 2, ids[matchByName], ids[matchByNick])
		readNicknameSearchPage(t, userList("mix", filters+"&page=2&page_size=1"), 2, 1, 2, ids[matchByNick])
		readNicknameSearchPage(t, userList("mix", filters+"&page=3&page_size=1"), 3, 1, 2)
		readNicknameSearchPage(t, userList("mix", filters+"&page=1&sort=role"), 1, 10, 2, ids[matchByNick], ids[matchByName])
		readNicknameSearchPage(t, userList("mix", "&role=2&status=2&banned=true&page=1"), 1, 10, 2, ids["banned"], ids[bannedMatch])
	})

	t.Run("generated page SQL", func(t *testing.T) {
		searchQueries = nil
		result := userList(`O'Reilly%_\end`, "&role=2&role=3&status=1&status=2&banned=false&page=1&page_size=1")
		requireAuthResponse(t, result, http.StatusOK, resputil.OK)
		requireListField(t, "page SELECT count", len(searchQueries), 2)
		placeholders := regexp.MustCompile(`\$\d+|\?`)
		nicknamePredicate := `users.nickname collate c ~ bind`
		nicknamePattern := `[Oo]'[Rr][eE][iI][lL][lL][yY]%_\\[eE][nN][dD]`
		if db.Name() == "sqlite" {
			nicknamePredicate = `users.nickname glob bind`
			nicknamePattern = `*[Oo]'[Rr][eE][iI][lL][lL][yY]%_\[eE][nN][dD]*`
		}
		for _, statement := range searchQueries {
			t.Logf("SQL: %s; args: %#v", statement.sql, statement.args)
			sql := strings.NewReplacer("\"", "", "`", "").Replace(strings.ToLower(statement.sql))
			sql = placeholders.ReplaceAllString(sql, "bind")
			for _, fragment := range []string{
				`(lower(users.name) like bind escape bind or ` + nicknamePredicate + `)`,
				" and users.role in ", " and users.status in ", " and (users.banned_timestamp is null or ",
				" and users.deleted_at is null",
			} {
				if !strings.Contains(sql, fragment) {
					t.Errorf("SQL missing %q", fragment)
				}
			}
			const goPattern = `%o'reilly\%\_\\end%`
			wantArgs := []any{goPattern, `\`, nicknamePattern}
			if len(statement.args) < len(wantArgs) {
				t.Fatalf("SQL should bind both search patterns and escape characters, got %#v", statement.args)
			}
			requireListSlice(t, statement.args[:len(wantArgs)], wantArgs)
		}
	})
}

func readNicknameSearchPage(t *testing.T, result *httptest.ResponseRecorder, page, size int, total int64, ids ...uint) []UserResp {
	t.Helper()
	requireAuthResponse(t, result, http.StatusOK, resputil.OK)
	var response resputil.Response[resputil.Page[UserResp]]
	requireListSuccess(t, json.Unmarshal(result.Body.Bytes(), &response))
	requireListField(t, "page", response.Data.Page, page)
	requireListField(t, "page size", response.Data.PageSize, size)
	requireListField(t, "total", response.Data.Total, total)
	requireListField(t, "items is a JSON array", response.Data.Items != nil, true)
	requireListSlice(t, nicknameSearchIDs(response.Data.Items), ids)
	return response.Data.Items
}

func nicknameSearchIDs(rows []UserResp) []uint {
	ids := make([]uint, len(rows))
	for i := range rows {
		ids[i] = rows[i].ID
	}
	return ids
}

func insertNicknameSearchUsers(t *testing.T, db *gorm.DB, users []model.User, createdAt time.Time) map[string]uint {
	t.Helper()
	for i := range users {
		user := &users[i]
		user.Space = "/" + user.Name
		if user.CreatedAt.IsZero() {
			user.CreatedAt = createdAt
		}
		if user.Role == 0 {
			user.Role = model.RoleUser
		}
		if user.Status == 0 {
			user.Status = model.StatusActive
		}
	}
	requireListSuccess(t, db.Create(&users).Error)
	ids := make(map[string]uint, len(users))
	for i := range users {
		user := &users[i]
		ids[user.Name] = user.ID
	}
	return ids
}

func newNicknameSearchTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	models := []any{&model.User{}, &model.Account{}, &model.UserAccount{}}
	var db *gorm.DB
	if os.Getenv("CRATER_TEST_POSTGRES_DSN") != "" {
		db = testpostgres.Open(t, models...)
		var version int
		requireListSuccess(t, db.Raw("SHOW server_version_num").Scan(&version).Error)
		requireListField(t, "PostgreSQL major version", version/10000, 16)
	} else {
		var err error
		db, err = gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
		requireListSuccess(t, err)
		conn, err := db.DB()
		requireListSuccess(t, err)
		conn.SetMaxOpenConns(1)
		t.Cleanup(func() { requireListSuccess(t, conn.Close()) })
		requireListSuccess(t, db.AutoMigrate(models...))
	}

	localQuery := query.Use(db)
	previousQuery := query.Q
	query.Q = localQuery
	previousUser, previousAccount, previousUserAccount := query.User, query.Account, query.UserAccount
	query.User, query.Account, query.UserAccount = &localQuery.User, &localQuery.Account, &localQuery.UserAccount
	t.Cleanup(func() {
		query.Q = previousQuery
		query.User, query.Account, query.UserAccount = previousUser, previousAccount, previousUserAccount
	})
	return db
}
