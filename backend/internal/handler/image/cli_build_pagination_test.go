//go:build cli_compatibility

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

package image

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/resputil"
)

func TestCLIImageBuildServerPagination(t *testing.T) {
	binary := releasedCompatibilityCLI{"current", os.Getenv("NEW_CLI_BIN")}
	if binary.path == "" {
		t.Skip("NEW_CLI_BIN was not supplied")
	}

	db := setupKanikoListTestDB(t)
	createKanikoListTestUsers(t, db, "alice")
	const total = 201
	older := time.Date(2026, time.September, 7, 13, 0, 0, 0, time.UTC)
	newer := older.Add(time.Hour)
	builds := make([]model.Kaniko, total)
	for i := range builds {
		builds[i] = model.Kaniko{Model: gorm.Model{ID: uint(i + 1), CreatedAt: older}, UserID: 1}
	}
	builds[6].CreatedAt = newer
	builds[18].CreatedAt = newer
	createKanikoListTestRecords(t, db, builds...)

	order := []uint{19, 7}
	for id := uint(total); id > 0; id-- {
		if id != 19 && id != 7 {
			order = append(order, id)
		}
	}

	mgr := &ImagePackMgr{}
	router := gin.New()
	const userPath = "/api/v1/images/kaniko"
	const adminPath = "/api/v1/admin/images/kaniko"
	router.GET(userPath, func(c *gin.Context) {
		owner := uint(1)
		mgr.listKanikoPageWithDB(c, db, &owner)
	})
	router.GET(adminPath, func(c *gin.Context) {
		mgr.listKanikoPageWithDB(c, db, nil)
	})

	type exchange struct {
		path             string
		page, size, sort string
		status, records  int
	}
	var lock sync.Mutex
	var exchanges []exchange
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, r)
		var reply resputil.Response[resputil.Page[KanikoInfo]]
		if err := json.Unmarshal(recorder.Body.Bytes(), &reply); err != nil {
			t.Errorf("decode Backend test response: %v", err)
		}
		query := r.URL.Query()
		lock.Lock()
		exchanges = append(exchanges, exchange{
			path: r.URL.Path, page: query.Get("page"), size: query.Get("page_size"),
			sort: query.Get("sort"), status: recorder.Code, records: len(reply.Data.Items),
		})
		lock.Unlock()
		for name, values := range recorder.Header() {
			w.Header()[name] = values
		}
		w.WriteHeader(recorder.Code)
		_, _ = w.Write(recorder.Body.Bytes())
	}))
	t.Cleanup(server.Close)

	userArgs := []string{"image", "build", "ls"}
	for _, tc := range []struct {
		name, path  string
		args, flags []string
		first, size int
		rows        []int
		ids         []uint
		allPages    bool
	}{
		{"user first page", userPath, userArgs, []string{"--page-size", "1"}, 1, 1, []int{1}, order[:1], false},
		{"user second page", userPath, userArgs, []string{"--page", "2", "--page-size", "1"}, 2, 1, []int{1}, order[1:2], false},
		{"user out of range", userPath, userArgs, []string{"--page", "202", "--page-size", "1"}, 202, 1, []int{0}, order[:0], false},
		{"admin second page", adminPath, []string{"admin", "image", "build-ls"}, []string{"--page", "2", "--page-size", "1"}, 2, 1, []int{1}, order[1:2], false},
		{"all pages", userPath, userArgs, []string{"--all-pages"}, 1, 200, []int{200, 1}, order, true},
		{"all pages with batch size", userPath, userArgs, []string{"--all-pages", "--page-size", "100"}, 1, 100, []int{100, 100, 1}, order, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lock.Lock()
			exchanges = nil
			lock.Unlock()
			args := append(slices.Concat(tc.args, tc.flags), "--json", "--no-interactive")
			cmd := binary.command(t, args...)
			home := t.TempDir()
			cmd.Env = []string{
				"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_CONFIG_HOME=" + home,
				"CRATER_LANG=en", "CRATER_TEST_SANDBOX=1", "CRATER_TEST_SANDBOX_HTTP=passthrough",
				"CRATER_TEST_SANDBOX_PLATFORM_URL=" + server.URL,
			}
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			stdout, err := cmd.Output()
			if err != nil || stderr.Len() != 0 {
				t.Fatalf("image build command: %v, stderr=%s", err, stderr.String())
			}
			var response struct {
				Data struct {
					Builds     []KanikoInfo               `json:"builds"`
					Pagination *resputil.Page[KanikoInfo] `json:"pagination"`
				} `json:"data"`
			}
			if err := json.Unmarshal(stdout, &response); err != nil {
				t.Fatal(err)
			}
			ids := kanikoInfoIDs(response.Data.Builds)
			lock.Lock()
			got := slices.Clone(exchanges)
			lock.Unlock()
			t.Logf("HTTP exchanges (%d) = %+v; CLI output rows = %d", len(got), got, len(ids))
			if response.Data.Builds == nil || !slices.Equal(ids, tc.ids) {
				t.Fatalf("output IDs = %v, want %v", ids, tc.ids)
			}
			page := response.Data.Pagination
			if tc.allPages && page != nil {
				t.Fatalf("--all-pages included pagination: %+v", page)
			}
			if !tc.allPages && (page == nil || page.Page != tc.first || page.PageSize != tc.size || page.Total != total) {
				t.Fatalf("unexpected output pagination: %+v", page)
			}
			var want []exchange
			for i, rows := range tc.rows {
				want = append(want, exchange{
					path: tc.path, page: fmt.Sprint(tc.first + i), size: fmt.Sprint(tc.size),
					sort: "-createdAt", status: http.StatusOK, records: rows,
				})
			}
			if !slices.Equal(got, want) {
				t.Fatalf("expected HTTP exchanges %+v; got %+v", want, got)
			}
		})
	}
}
