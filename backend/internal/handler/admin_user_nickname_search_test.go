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
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"k8s.io/utils/ptr"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/middleware"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/utils"
)

const nicknameSearchUserList = "/api/v1/admin/users"

func TestAdminUserNicknameSearch(t *testing.T) {
	previousMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(previousMode) })
	gin.SetMode(gin.TestMode)
	db := newNicknameSearchTestDB(t)
	const (
		username = "profile-user"
		oldName  = "OldDisplay"
		newName  = "NewDisplay"
	)
	longName := strings.Repeat("长", 65)
	createdAt := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	users := []model.User{
		{Name: username, Nickname: oldName, ContainerSysAdminEnabled: true},
		{Name: "administrator", Role: model.RoleAdmin},
		{Name: "same-display"},
		{Name: "historical-user", Nickname: "StaleOnly"},
		{Name: "mix-by-name"},
		{Name: "by-display"},
		{Name: "mix-role-mismatch", Role: model.RoleGuest},
		{Name: "role-mismatch", Role: model.RoleGuest},
		{Name: "mix-status-mismatch", Status: model.StatusInactive},
		{Name: "status-mismatch", Status: model.StatusInactive},
		{Name: "mix-banned"},
		{Name: "banned"},
		{Name: "mix-deleted"},
		{Name: "deleted"},
		{Name: "empty-display"},
		{Name: "missing-display", Nickname: "MissingStale"},
		{Name: "json-user", Nickname: "NullStale"},
		{Name: "long-display"},
		{Name: "Name%_\\end"},
		{Name: "NameXY\\end"},
		{Name: "literal-display"},
		{Name: "wildcard-decoy"},
		{Name: "lowercase-display", Nickname: "élodie casefold"},
	}
	nextID := uint(1)
	for i := range users {
		user := &users[i]
		user.ID = nextID
		nextID++
		user.Space = "/" + user.Name
		user.CreatedAt = createdAt
		if user.Role == 0 {
			user.Role = model.RoleUser
		}
		if user.Status == 0 {
			user.Status = model.StatusActive
		}
	}
	users[0].Attributes = datatypes.NewJSONType(model.UserAttribute{
		ID: 81, Nickname: oldName, UID: ptr.To("1001"), GID: ptr.To("1002"),
	})
	// A lower ID and newer creation time distinguish the two default sorts.
	users[4].CreatedAt = createdAt.Add(time.Hour)
	bannedUntil := utils.GetLocalTime().Add(time.Hour)
	users[10].BannedTimestamp, users[11].BannedTimestamp = &bannedUntil, &bannedUntil
	requireListSuccess(t, db.Create(&users).Error)
	for id, attributes := range map[uint]string{
		3: `{"nickname":"OldDisplay"}`, 4: `{"nickname":"Élodie VisibleHistory"}`,
		5: `{"nickname":"mix-both"}`, 6: `{"nickname":"mix-display"}`, 8: `{"nickname":"mix-role-mismatch"}`,
		10: `{"nickname":"mix-status-mismatch"}`, 12: `{"nickname":"mix-banned"}`, 14: `{"nickname":"mix-deleted"}`,
		15: `{"nickname":""}`, 17: `{"nickname":null}`,
		18: fmt.Sprintf(`{"nickname":%q}`, longName),
		21: `{"nickname":"中文 O'Reilly%_\\end .*()|^$+?[]{}"}`, 22: `{"nickname":"中文 O'ReillyXY\\end"}`,
		23: `{"nickname":"élodie casefold ΟΣ"}`,
	} {
		requireListSuccess(t, db.Exec("UPDATE users SET attributes = ? WHERE id = ?", attributes, id).Error)
	}
	requireListSuccess(t, db.Delete(&model.User{}, []uint{13, 14}).Error)
	requireListSuccess(t, db.Create(&model.Account{
		Model: gorm.Model{ID: model.DefaultAccountID}, Name: "test-project", Space: "/test-project",
	}).Error)
	requireListSuccess(t, db.Create(&[]model.UserAccount{
		{UserID: 1, AccountID: model.DefaultAccountID, Role: model.RoleUser, AccessMode: model.AccessModeRW},
		{UserID: 2, AccountID: model.DefaultAccountID, Role: model.RoleAdmin, AccessMode: model.AccessModeRW},
	}).Error)

	router := gin.New()
	(&ContextMgr{}).RegisterProtected(router.Group("/api/v1/context", middleware.AuthProtected(nil)))
	(&UserMgr{}).RegisterAdmin(router.Group(nicknameSearchUserList, middleware.AuthProtected(nil), middleware.AuthAdmin()))
	makeToken := func(id uint) string {
		token, _, err := util.GetTokenMgr().CreateTokens(&util.JWTMessage{UserID: id, AccountID: model.DefaultAccountID})
		requireListSuccess(t, err)
		return token
	}
	ordinary, admin := makeToken(1), makeToken(2)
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
		if tx.Statement.Table == "users" && strings.Contains(strings.ToLower(statement), " like ") {
			searchQueries = append(searchQueries, sqlQuery{statement, append([]any(nil), tx.Statement.Vars...)})
		}
	}))

	t.Run("username case folding", func(t *testing.T) {
		readNicknameSearchPage(t, userList(strings.ToUpper(username), "&page=1"), 1, 10, 1, []uint{1})
	})
	t.Run("nickname case folding", func(t *testing.T) {
		readNicknameSearchPage(t, userList("ÉLODIE CASEFOLD", "&page=1"), 1, 10, 1, []uint{23})
	})
	t.Run("invalid UTF-8 search", func(t *testing.T) {
		searchQueries = nil
		requireAuthResponse(t, userList(string([]byte{0xff}), "&page=1"), http.StatusBadRequest, bizerr.BadRequest.ParameterError)
		requireListField(t, "search SELECT count", len(searchQueries), 0)
	})
	t.Run("NUL in search", func(t *testing.T) {
		searchQueries = nil
		requireAuthResponse(t, userList("alice\x00", "&page=1"), http.StatusBadRequest, bizerr.BadRequest.ParameterError)
		requireListField(t, "search SELECT count", len(searchQueries), 0)
	})

	t.Run("profile PUT", func(t *testing.T) {
		before := readNicknameSearchPage(t, userList(username, "&page_size=1"), 1, 1, 1, []uint{1})
		requireListField(t, "initial nickname", before[0].Attributes.Data().Nickname, oldName)
		requireAuthResponse(t, request(http.MethodPut, "/api/v1/context/attributes", ordinary,
			`{"nickname":"NewDisplay","id":99,"uid":"9999","gid":"9999","containerSysAdminEnabled":false}`), http.StatusOK, resputil.OK)
		var saved model.User
		requireListSuccess(t, db.First(&saved, 1).Error)
		attributes := saved.Attributes.Data()
		requireListField(t, "attribute ID", attributes.ID, uint(81))
		requireListField(t, "UID", ptr.Deref(attributes.UID, ""), "1001")
		requireListField(t, "GID", ptr.Deref(attributes.GID, ""), "1002")
		requireListField(t, "role", saved.Role, model.RoleUser)
		requireListField(t, "container grant", saved.ContainerSysAdminEnabled, true)
		requireListField(t, "existing column value", saved.Nickname, oldName)

		for _, tc := range []struct {
			search, visible string
			id              uint
		}{
			{username, newName, 1},
			{newName, newName, 1},
			{oldName, oldName, 3},
		} {
			t.Run(tc.search, func(t *testing.T) {
				rows := readNicknameSearchPage(t, userList(tc.search, "&page=1"), 1, 10, 1, []uint{tc.id})
				requireListField(t, "displayed nickname", rows[0].Attributes.Data().Nickname, tc.visible)
			})
		}
	})

	t.Run("matching and escaping", func(t *testing.T) {
		for _, tc := range []struct {
			query string
			ids   []uint
		}{
			{"Élodie VisibleHistory", []uint{4}}, {"  VISIBLEhistory  ", []uint{4}},
			{"élodie visiblehistory", []uint{4}}, {"οσ", []uint{23}}, {"ος", []uint{23}},
			{"StaleOnly", nil}, {"MissingStale", nil}, {"NullStale", nil},
			{"json-user", []uint{17}}, {"null", nil}, {"empty-display", []uint{15}}, {"missing-display", []uint{16}},
			{longName, []uint{18}}, {"中文", []uint{22, 21}},
			{`O'REILLY%_\end`, []uint{21}}, {`NAME%_\END`, []uint{19}},
			{`.*()|^$+?[]{}`, []uint{21}}, {`.*?`, nil},
			{strings.Repeat("长", 128), nil},
		} {
			t.Run(tc.query, func(t *testing.T) {
				readNicknameSearchPage(t, userList(tc.query, "&page=1&sort=-id"), 1, 10, int64(len(tc.ids)), tc.ids)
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
		requireListSlice(t, nicknameSearchIDs(array.Data), []uint{5, 6})
		requireListField(t, "legacy SELECT count", len(searchQueries), 1)
		requireListField(t, "legacy avoids COUNT", strings.Contains(strings.ToLower(searchQueries[0].sql), "count("), false)
		readNicknameSearchPage(t, userList("mix", filters+"&page_size=1"), 1, 1, 2, []uint{5})
		readNicknameSearchPage(t, userList("mix", filters+"&page=1"), 1, 10, 2, []uint{5, 6})
		readNicknameSearchPage(t, userList("mix", filters+"&page=2&page_size=1"), 2, 1, 2, []uint{6})
		readNicknameSearchPage(t, userList("mix", filters+"&page=3&page_size=1"), 3, 1, 2, nil)
		readNicknameSearchPage(t, userList("mix", filters+"&page=1&sort=role"), 1, 10, 2, []uint{6, 5})
		readNicknameSearchPage(t, userList("mix", "&role=2&status=2&banned=true&page=1"), 1, 10, 2, []uint{12, 11})
		unfiltered := userList("   ", "")
		requireAuthResponse(t, unfiltered, http.StatusOK, resputil.OK)
		requireListSuccess(t, json.Unmarshal(unfiltered.Body.Bytes(), &array))
		requireListField(t, "legacy default first ID", array.Data[0].ID, uint(23))
		readNicknameSearchPage(t, userList("", "&page_size=1"), 1, 1, 21, []uint{5})
	})

	t.Run("generated page SQL", func(t *testing.T) {
		searchQueries = nil
		result := userList(`O'Reilly%_\end`, "&role=2&role=3&status=1&status=2&banned=false&page=1&page_size=1")
		requireAuthResponse(t, result, http.StatusOK, resputil.OK)
		requireListField(t, "page SELECT count", len(searchQueries), 2)
		placeholders := regexp.MustCompile(`\$\d+|\?`)
		nicknamePredicate := `(users.attributes ->> 'nickname') collate c ~ bind`
		nicknamePattern := `[Oo]'[Rr][eE][iI][lL][lL][yY]%_\\[eE][nN][dD]`
		if db.Name() == "sqlite" {
			nicknamePredicate = `(users.attributes ->> 'nickname') glob bind`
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

func readNicknameSearchPage(t *testing.T, result *httptest.ResponseRecorder, page, size int, total int64, ids []uint) []UserResp {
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

func newNicknameSearchTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dialect := sqlite.Open("file:" + t.Name() + "?mode=memory&cache=shared")
	dsn := os.Getenv("CRATER_TEST_POSTGRES_DSN")
	if dsn != "" {
		dialect = postgres.Open(dsn)
	}
	db, err := gorm.Open(dialect, &gorm.Config{})
	if err != nil {
		t.Fatal("open isolated nickname search test database failed")
	}
	conn, err := db.DB()
	requireListSuccess(t, err)
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	if dsn != "" {
		var version int
		requireListSuccess(t, db.Raw("SHOW server_version_num").Scan(&version).Error)
		requireListField(t, "PostgreSQL major version", version/10000, 16)
		schema := fmt.Sprintf("admin_user_search_test_%d", time.Now().UnixNano())
		requireListSuccess(t, db.Exec("CREATE SCHEMA "+schema).Error)
		t.Cleanup(func() {
			if err := db.Exec("DROP SCHEMA " + schema + " CASCADE").Error; err != nil {
				t.Error(err)
			}
		})
		requireListSuccess(t, db.Exec("SET search_path TO "+schema).Error)
	}

	requireListSuccess(t, db.AutoMigrate(&model.User{}, &model.Account{}, &model.UserAccount{}))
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
