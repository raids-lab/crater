package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/pkg/config"
)

func uploadTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("CRATER_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set CRATER_TEST_POSTGRES_DSN to exercise concurrent upload verification")
	}
	schema := fmt.Sprintf("upload_test_%d", time.Now().UnixNano())
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err != nil {
			t.Fatal("invalid PostgreSQL test URL")
		}
		params := u.Query()
		params.Set("search_path", schema)
		u.RawQuery = params.Encode()
		dsn = u.String()
	} else {
		dsn += " search_path=" + schema
	}
	db, err := gorm.Open(postgres.Open(dsn))
	checkUploadTest(t, err)
	conn, err := db.DB()
	checkUploadTest(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	checkUploadTest(t, db.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() {
		if err := db.Exec("DROP SCHEMA " + schema + " CASCADE").Error; err != nil {
			t.Error(err)
		}
	})
	var current string
	checkUploadTest(t, db.Raw("SELECT current_schema()").Scan(&current).Error)
	if current != schema {
		t.Fatalf("expected isolated schema %s, got %s", schema, current)
	}

	checkUploadTest(t, db.AutoMigrate(&model.FileUploadSession{}, &model.FileUploadEvent{}, &model.SystemConfig{}))
	checkUploadTest(t, db.Exec("CREATE TABLE users (id bigint PRIMARY KEY, space text, deleted_at timestamptz)").Error)
	checkUploadTest(t, db.Exec("INSERT INTO users (id, space) VALUES (1, 'owner')").Error)
	checkUploadTest(t, UpdateLargeFileUploadLimits(db, LargeFileUploadLimits{MaxPendingPerUser: 1, MaxActiveTotal: 1}))
	return db
}

func checkUploadTest(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestResumableVerificationAndLeaseRecovery(t *testing.T) {
	db := uploadTestDB(t)
	originalRoot := storageRootDir
	storageRootDir = t.TempDir()
	t.Cleanup(func() { storageRootDir = originalRoot })
	dir := filepath.Join(storageRootDir, config.GetConfig().Storage.Prefix.User, "owner")
	checkUploadTest(t, os.MkdirAll(dir, 0o750))
	data := "approved file contents"
	future := time.Now().Add(time.Minute)
	s := model.FileUploadSession{OrderID: 1, UserID: 1, TargetPath: "user/data.zip", StagingKey: rand.Text(),
		SizeBytes: int64(len(data)), ConfirmedBytes: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(data))),
		Status: model.FileUploadSessionUploading, LeaseUntil: &future}
	checkUploadTest(t, db.Create(&s).Error)
	checkUploadTest(t, storeResumableChunk(t.Context(), strings.NewReader(data), &s, 0, s.SizeBytes))
	request, cancel := context.WithCancel(t.Context())
	ack, err := requestUploadVerification(db.WithContext(request), s.ID, s.UserID)
	cancel()
	checkUploadTest(t, err)
	if ack.Status != model.FileUploadSessionVerifying {
		t.Fatalf("verification request returned %s", ack.Status)
	}

	queued := model.FileUploadSession{UserID: 2, OrderID: 2, Status: model.FileUploadSessionQueued, LeaseUntil: &future}
	checkUploadTest(t, db.Create(&queued).Error)
	checkUploadTest(t, WakeResumableUploadQueue(db))
	assertUploadState(t, db, queued.ID, model.FileUploadSessionQueued)
	// The browser can retry while a worker owns the row without waiting for a file-sized hash.
	checkUploadTest(t, db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT id FROM file_upload_sessions WHERE id = ? FOR UPDATE", s.ID).Error; err != nil {
			return err
		}
		ctx, done := context.WithTimeout(t.Context(), time.Second)
		defer done()
		_, err := requestUploadVerification(db.WithContext(ctx), s.ID, s.UserID)
		return err
	}))
	processed, err := verifyNextUpload(db, VerifyUploadClaim)
	checkUploadTest(t, err)
	if !processed {
		t.Fatal("worker missed a committed verification after the browser disconnected")
	}
	got, err := os.ReadFile(filepath.Join(dir, "data.zip"))
	checkUploadTest(t, err)
	if string(got) != data {
		t.Fatalf("published contents = %q", got)
	}
	_, err = requestUploadVerification(db, s.ID, s.UserID)
	checkUploadTest(t, err)
	assertUploadState(t, db, s.ID, model.FileUploadSessionCompleted)
	assertUploadState(t, db, queued.ID, model.FileUploadSessionUploading)
	assertUploadEvents(t, db, s.OrderID, model.FileUploadVerifying, model.FileUploadTransferComplete)

	checkUploadTest(t, db.Model(&queued).Update("lease_until", time.Now().Add(-time.Second)).Error)
	checkUploadTest(t, WakeResumableUploadQueue(db))
	assertUploadState(t, db, queued.ID, model.FileUploadSessionWaiting)
	assertUploadEvents(t, db, queued.OrderID, model.FileUploadTransferStarted, model.FileUploadSlotExpired)
}

func assertUploadState(t *testing.T, db *gorm.DB, id uint, want model.FileUploadSessionStatus) {
	t.Helper()
	var s model.FileUploadSession
	checkUploadTest(t, db.First(&s, id).Error)
	if s.Status != want {
		t.Fatalf("session %d state = %s, want %s", id, s.Status, want)
	}
}

func assertUploadEvents(t *testing.T, db *gorm.DB, order uint, want ...model.FileUploadEventKind) {
	t.Helper()
	var events []model.FileUploadEventKind
	checkUploadTest(t, db.Model(&model.FileUploadEvent{}).Where("order_id = ?", order).Order("id").Pluck("kind", &events).Error)
	if !slices.Equal(events, want) {
		t.Fatalf("order %d events = %v, want %v", order, events, want)
	}
}

func TestWorkerRejectsUnapprovedFileContents(t *testing.T) {
	db := uploadTestDB(t)
	originalRoot := storageRootDir
	storageRootDir = t.TempDir()
	t.Cleanup(func() { storageRootDir = originalRoot })
	good, wrong := "source", "edited"
	until := time.Now().Add(time.Minute)
	s := model.FileUploadSession{OrderID: 1, UserID: 1, TargetPath: "user/data.zip", StagingKey: rand.Text(),
		SizeBytes: int64(len(good)), ConfirmedBytes: int64(len(wrong)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(good))),
		Status: model.FileUploadSessionUploading, LeaseUntil: &until}
	checkUploadTest(t, db.Create(&s).Error)
	checkUploadTest(t, storeResumableChunk(t.Context(), strings.NewReader(wrong), &s, 0, s.SizeBytes))
	_, err := requestUploadVerification(db, s.ID, s.UserID)
	checkUploadTest(t, err)
	processed, err := verifyNextUpload(db, VerifyUploadClaim)
	checkUploadTest(t, err)
	checkUploadTest(t, db.First(&s, s.ID).Error)
	if !processed || s.ConfirmedBytes != 0 || s.Status != model.FileUploadSessionWaiting {
		t.Fatalf("invalid payload left in session: %+v", s)
	}
	assertUploadEvents(t, db, s.OrderID, model.FileUploadVerifying, model.FileUploadIntegrityFailed)
}
