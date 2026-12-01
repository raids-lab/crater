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

package operations

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
)

func TestCLIOperationLogsDuringWrites(t *testing.T) {
	bin := os.Getenv("NEW_CLI_BIN")
	if bin == "" {
		t.Skip("NEW_CLI_BIN was not supplied")
	}
	if !filepath.IsAbs(bin) {
		t.Fatal("NEW_CLI_BIN must be an absolute path")
	}

	const total = 201
	const operator = "review-operator"
	const operation = "ReviewAction"
	const target = "review-target"
	const burst = 3
	base := time.Date(2026, time.September, 10, 10, 0, 0, 0, time.UTC)
	wantIDs, batches := newOperationLogWriteFixture(t, base, model.OperationLog{
		Operator: operator, OperationType: operation, Target: target,
	}, total)

	const path = "/api/v1/admin/operation-logs"
	router := gin.New()
	(&OperationLogMgr{}).RegisterAdmin(router.Group(path))
	server, recorded := traceOperationLogReads(t, router)

	start, end := base.Add(-time.Hour).Format(time.RFC3339), base.Add(12*time.Hour).Format(time.RFC3339)
	home := t.TempDir()
	//nolint:gosec // NEW_CLI_BIN is a test binary explicitly provided by the operator.
	cmd := exec.CommandContext(t.Context(), bin, "admin", "operation-logs", "--page", "1", "--limit", "201",
		"--operator", operator, "--operation-type", operation, "--target", target,
		"--start-time", start, "--end-time", end, "--json", "--no-interactive")
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_CONFIG_HOME=" + home,
		"CRATER_LANG=en", "CRATER_TEST_SANDBOX=1", "CRATER_TEST_SANDBOX_HTTP=passthrough",
		"CRATER_TEST_SANDBOX_PLATFORM_URL=" + server.URL,
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	got := recorded()
	t.Logf("CLI exchanges = %+v; committed write bursts = %d", got, batches.Load())
	if err != nil || stderr.Len() != 0 {
		t.Fatalf("operation logs command: %v, stdout_bytes=%d, stderr=%s", err, len(stdout), stderr.String())
	}
	if len(got) != 1 || batches.Load() != 1 || got[0].rows != total || got[0].total != total {
		t.Fatalf("expected one complete snapshot while a write commits; got %+v", got)
	}
	wantQuery := url.Values{
		"page": {"1"}, "limit": {"201"}, "operator": {operator},
		"operation_type": {operation}, "target": {target}, "start_time": {start}, "end_time": {end},
	}
	if got[0].query != wantQuery.Encode() {
		t.Fatalf("unexpected query %q, want %q", got[0].query, wantQuery.Encode())
	}
	var cliResult struct {
		Data struct {
			Logs map[string]json.RawMessage `json:"operation_logs"`
		} `json:"data"`
	}
	if err := json.Unmarshal(stdout, &cliResult); err != nil {
		t.Fatal(err)
	}
	checkSnapshotOperationLogPage(t, cliResult.Data.Logs, total, wantIDs)

	// Exercise the historical route independently while a second write commits.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path+"?"+wantQuery.Encode(), http.NoBody))
	var next resputil.Response[map[string]json.RawMessage]
	if err := json.Unmarshal(rec.Body.Bytes(), &next); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("second legacy read failed: status=%d err=%v", rec.Code, err)
	}
	nextIDs := append([]uint{204, 203, 202}, wantIDs[:total-burst]...)
	checkSnapshotOperationLogPage(t, next.Data, total+burst, nextIDs)
	if batches.Load() != 2 {
		t.Fatalf("expected a write during each read, got %d batches", batches.Load())
	}
	t.Logf("second legacy request returned %d rows with total=%d; committed write bursts=%d", len(nextIDs), total+burst, batches.Load())
}

func newOperationLogWriteFixture(t *testing.T, base time.Time, filter model.OperationLog, total int) ([]uint, *atomic.Int32) {
	t.Helper()
	// WAL allows the writer to commit while the reader holds its snapshot.
	dsn := filepath.ToSlash(filepath.Join(t.TempDir(), "operations.db")) + "?_journal_mode=WAL&_busy_timeout=3000"
	open := func() *gorm.DB {
		t.Helper()
		db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
		if err != nil {
			t.Fatal(err)
		}
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pool.Close() })
		return db
	}
	reader, writer := open(), open()
	if err := reader.AutoMigrate(&model.OperationLog{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	query.SetDefault(reader)
	prior := service.OpLog
	service.OpLog = service.NewOperationLogService(reader)
	t.Cleanup(func() { service.OpLog = prior })

	logAt := func(id uint, stamp time.Time) model.OperationLog {
		return model.OperationLog{
			Model:    gorm.Model{ID: id, CreatedAt: stamp},
			Operator: filter.Operator, OperationType: filter.OperationType, Target: filter.Target,
		}
	}
	rows := make([]model.OperationLog, total)
	for i := range rows {
		rows[i] = logAt(uint(i+1), base)
	}
	// Two newer records share a timestamp and have IDs below the largest ID.
	rows[6].CreatedAt, rows[18].CreatedAt = base.Add(time.Minute), base.Add(time.Minute)
	if err := writer.CreateInBatches(rows, 100).Error; err != nil {
		t.Fatal(err)
	}
	outsideWindow := logAt(1000, base.Add(24*time.Hour))
	if err := writer.Create(&outsideWindow).Error; err != nil {
		t.Fatal(err)
	}
	wantIDs := []uint{19, 7}
	for id := uint(total); id > 0; id-- {
		if id != 19 && id != 7 {
			wantIDs = append(wantIDs, id)
		}
	}

	return wantIDs, insertLogsAfterCount(t, reader, writer, logAt, base, total)
}

func insertLogsAfterCount(
	t *testing.T, reader, writer *gorm.DB,
	logAt func(uint, time.Time) model.OperationLog, base time.Time, total int,
) *atomic.Int32 {
	t.Helper()
	// Every read that counts rows commits a new burst before fetching the page.
	const burst = 3
	var batches atomic.Int32
	if err := reader.Callback().Query().After("gorm:query").Register("test:insert_after_log_count", func(tx *gorm.DB) {
		if tx.Error != nil || tx.Statement.Table != "operation_logs" || !strings.Contains(strings.ToLower(tx.Statement.SQL.String()), "count(") {
			return
		}
		n := batches.Add(1)
		next := make([]model.OperationLog, burst)
		for i := range next {
			id := uint(total + (int(n)-1)*burst + i + 1)
			next[i] = logAt(id, base.Add(time.Duration(id)*time.Minute))
		}
		if err := writer.Create(&next).Error; err != nil {
			t.Errorf("commit concurrent fixture logs: %v", err)
			_ = tx.AddError(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	return &batches
}

type operationLogExchange struct {
	query string
	total int64
	rows  int
	first uint
	last  uint
}

func traceOperationLogReads(t *testing.T, router http.Handler) (*httptest.Server, func() []operationLogExchange) {
	t.Helper()
	var lock sync.Mutex
	var exchanges []operationLogExchange
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, r)
		var payload resputil.Response[resputil.List[OperationLogResp]]
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || rec.Code != http.StatusOK {
			t.Errorf("operation log fixture HTTP %d: %s (%v)", rec.Code, rec.Body, err)
		}
		result := operationLogExchange{query: r.URL.RawQuery, total: payload.Data.Total, rows: len(payload.Data.Items)}
		if result.rows > 0 {
			result.first = payload.Data.Items[0].ID
			result.last = payload.Data.Items[result.rows-1].ID
		}
		lock.Lock()
		exchanges = append(exchanges, result)
		lock.Unlock()
		for name, values := range rec.Header() {
			w.Header()[name] = values
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	}))
	t.Cleanup(server.Close)
	return server, func() []operationLogExchange {
		lock.Lock()
		defer lock.Unlock()
		return slices.Clone(exchanges)
	}
}

func checkSnapshotOperationLogPage(t *testing.T, fields map[string]json.RawMessage, wantTotal int, want []uint) {
	t.Helper()
	if len(fields) != 2 || string(fields["total"]) != fmt.Sprint(wantTotal) {
		t.Fatalf("unexpected historical response fields or total: fields=%d total=%s", len(fields), fields["total"])
	}
	var items []OperationLogResp
	if err := json.Unmarshal(fields["items"], &items); err != nil {
		t.Fatal(err)
	}
	var ids []uint
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	if !slices.Equal(ids, want) {
		t.Fatalf("unexpected snapshot IDs: got %d rows, first IDs %v; want %d rows, first IDs %v",
			len(ids), ids[:min(5, len(ids))], len(want), want[:min(5, len(want))])
	}
}
