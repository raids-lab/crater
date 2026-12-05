package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/storagequota"
)

func newTransferFixture(t *testing.T, db *gorm.DB, user, order uint, payload string) model.FileUploadSession {
	t.Helper()
	until := time.Now().Add(uploadQueueLease)
	s := model.FileUploadSession{UserID: user, OrderID: order, SizeBytes: int64(len(payload)), TargetPath: fmt.Sprintf("user/file-%d", order),
		Status: model.FileUploadSessionWaiting, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(payload))), StagingKey: rand.Text(), LeaseUntil: &until}
	checkUploadTest(t, db.Create(&s).Error)
	return s
}

func TestResumableQueueKeepsIndependentTransfersMoving(t *testing.T) {
	db := uploadTestDB(t)
	checkUploadTest(t, UpdateLargeFileUploadLimits(db, LargeFileUploadLimits{MaxPendingPerUser: 1, MaxActiveTotal: 2}))
	a := newTransferFixture(t, db, 1, 1, "first")
	b := newTransferFixture(t, db, 2, 2, "second")
	c := newTransferFixture(t, db, 3, 3, "third")
	_, err := changeResumableQueueEntry(db, a.ID, a.UserID, true)
	checkUploadTest(t, err)
	write := db.Begin()
	checkUploadTest(t, write.Error)
	t.Cleanup(func() { _ = write.Rollback().Error })
	var ownerPID int
	checkUploadTest(t, write.Raw("SELECT pg_backend_pid() FROM file_upload_sessions WHERE id = ? FOR UPDATE", a.ID).Scan(&ownerPID).Error)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	paused := make(chan error, 1)
	go func() { _, err := changeResumableQueueEntry(db.WithContext(ctx), a.ID, a.UserID, false); paused <- err }()
	// Wait for the pause request to reach the in-flight chunk before admitting B.
	for {
		var waiting bool
		checkUploadTest(t, db.WithContext(ctx).Raw("SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE ? = ANY(pg_blocking_pids(pid)))", ownerPID).Scan(&waiting).Error)
		if waiting {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	checkUploadTest(t, renewResumableUpload(db.WithContext(ctx), a.ID, a.UserID, time.Now()))
	got, err := changeResumableQueueEntry(db.WithContext(ctx), b.ID, b.UserID, true)
	checkUploadTest(t, err)
	if got.Status != model.FileUploadSessionUploading {
		t.Fatalf("free slot was not assigned to B: %s", got.Status)
	}
	got, err = changeResumableQueueEntry(db.WithContext(ctx), c.ID, c.UserID, true)
	checkUploadTest(t, err)
	if got.Status != model.FileUploadSessionQueued {
		t.Fatalf("global cap was exceeded: %s", got.Status)
	}
	checkUploadTest(t, write.Commit().Error)
	checkUploadTest(t, <-paused)
	checkUploadTest(t, renewResumableUpload(db, a.ID, a.UserID, time.Now()))
	assertUploadState(t, db, a.ID, model.FileUploadSessionWaiting)
	assertUploadState(t, db, c.ID, model.FileUploadSessionUploading)
}

func TestResumableReservationsAndRetention(t *testing.T) {
	db := uploadTestDB(t)
	orig := storageRootDir
	storageRootDir = t.TempDir()
	t.Cleanup(func() { storageRootDir = orig })
	a := newTransferFixture(t, db, 1, 1, "1234567")
	b := newTransferFixture(t, db, 1, 2, "1234567")
	other := newTransferFixture(t, db, 2, 3, "12345")
	type outcome struct {
		s   model.FileUploadSession
		err error
	}
	results := make(chan outcome, 2)
	for _, session := range []model.FileUploadSession{a, b} {
		go func(s model.FileUploadSession) {
			err := db.Transaction(func(tx *gorm.DB) error { return assignUploadReservation(tx, &s, 10, 11) })
			results <- outcome{s, err}
		}(session)
	}
	first, second := <-results, <-results
	if (first.err == nil) == (second.err == nil) {
		t.Fatalf("expected one personal reservation: %v / %v", first.err, second.err)
	}
	winner := first.s
	if first.err != nil {
		winner = second.s
	}
	if err := db.Transaction(func(tx *gorm.DB) error { return assignUploadReservation(tx, &other, 10, 11) }); err == nil {
		t.Fatal("shared staging cap was exceeded")
	}
	checkUploadTest(t, db.Transaction(func(tx *gorm.DB) error { return assignUploadReservation(tx, &winner, 10, 11) }))
	checkUploadTest(t, storeResumableChunk(t.Context(), strings.NewReader("1234567"), &winner, 0, 7))
	past := time.Now().Add(-25 * time.Hour)
	until := time.Now().Add(uploadQueueLease)
	checkUploadTest(t, db.Model(&winner).Updates(map[string]any{"confirmed_bytes": 7, "last_progress_at": past, "status": model.FileUploadSessionUploading, "lease_until": until}).Error)
	checkUploadTest(t, renewResumableUpload(db, winner.ID, winner.UserID, time.Now()))
	usage, err := storagequota.PersonalUsage(db, winner.UserID, 12)
	checkUploadTest(t, err)
	if usage != 19 {
		t.Fatalf("personal usage = %d; expected 12 published + 7 staged", usage)
	}
	stageDir := filepath.Join(storageRootDir, resumableStageDirectory, resumableStageName(&winner))
	checkUploadTest(t, os.Chtimes(stageDir, past, past))
	cutoff := time.Now().Add(-resumableUploadRetention)
	lock := db.Begin()
	checkUploadTest(t, lock.Exec("SELECT id FROM file_upload_sessions WHERE id = ? FOR UPDATE", winner.ID).Error)
	checkUploadTest(t, cleanupStaleResumableStages(db, cutoff))
	checkUploadTest(t, lock.Commit().Error)
	if _, err := os.Stat(stageDir); err != nil {
		t.Fatalf("active write lost staging: %v", err)
	}
	checkUploadTest(t, cleanupStaleResumableStages(db, cutoff))
	checkUploadTest(t, db.First(&winner, winner.ID).Error)
	if winner.StageReservedBytes != 0 || winner.ConfirmedBytes != 0 {
		t.Fatalf("expired reservation survived: %+v", winner)
	}
	if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
		t.Fatalf("expired stage remained: %v", err)
	}
	checkUploadTest(t, db.Transaction(func(tx *gorm.DB) error { return assignUploadReservation(tx, &other, 10, 11) }))
	checkUploadTest(t, db.Model(&other).UpdateColumn("stage_reserved_at", past).Error)
	checkUploadTest(t, cleanupStaleResumableStages(db, cutoff))
	checkUploadTest(t, db.First(&other, other.ID).Error)
	if other.StageReservedBytes != 0 {
		t.Fatal("reservation without a first chunk leaked")
	}
}

func TestResumableWorkerClaimRecoveryAndPublishRetry(t *testing.T) {
	db := uploadTestDB(t)
	orig := storageRootDir
	storageRootDir = t.TempDir()
	t.Cleanup(func() { storageRootDir = orig })
	parent := filepath.Join(storageRootDir, config.GetConfig().Storage.Prefix.User, "owner")
	checkUploadTest(t, os.MkdirAll(parent, 0750))
	const data = "normal upload"
	s := newTransferFixture(t, db, 1, 1, data)
	checkUploadTest(t, storeResumableChunk(t.Context(), strings.NewReader(data), &s, 0, s.SizeBytes))
	checkUploadTest(t, db.Model(&s).Updates(map[string]any{"status": model.FileUploadSessionVerifying, "confirmed_bytes": s.SizeBytes, "stage_reserved_bytes": s.SizeBytes}).Error)
	var old string
	processed, err := verifyNextUpload(db, func(_ *gorm.DB, _ uint, attempt string) error { old = attempt; return context.DeadlineExceeded })
	checkUploadTest(t, err)
	checkUploadTest(t, db.First(&s, s.ID).Error)
	if !processed || s.Status != model.FileUploadSessionWaiting || s.FailureReason != model.FileUploadVerificationTimedOut || s.ConfirmedBytes != s.SizeBytes {
		t.Fatalf("timed out job was not returned for retry: %+v", s)
	}
	checkUploadTest(t, db.Model(&s).Updates(map[string]any{"status": model.FileUploadSessionVerifying, "failure_reason": "", "verification_attempt": rand.Text(), "verify_until": time.Now().Add(-time.Minute)}).Error)
	checkUploadTest(t, VerifyUploadClaim(db, s.ID, old))
	target := filepath.Join(parent, filepath.Base(s.TargetPath))
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("retired attempt published a file: %v", err)
	}
	checkUploadTest(t, releaseVerificationClaims(db.Where("verify_until <= ?", time.Now()), model.FileUploadVerificationTimedOut))
	assertUploadState(t, db, s.ID, model.FileUploadSessionWaiting)
	checkUploadTest(t, db.Model(&s).Updates(map[string]any{"status": model.FileUploadSessionVerifying, "failure_reason": ""}).Error)
	rollback := errors.New("simulate transaction rollback after filesystem publication")
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := verifyAndPublishResumableUpload(t.Context(), tx, &s); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	processed, err = verifyNextUpload(db, VerifyUploadClaim)
	checkUploadTest(t, err)
	checkUploadTest(t, db.First(&s, s.ID).Error)
	if !processed || s.Status != model.FileUploadSessionCompleted || s.StageReservedBytes != 0 {
		t.Fatalf("retry failed: %+v", s)
	}
	contents, err := os.ReadFile(target)
	checkUploadTest(t, err)
	if string(contents) != data {
		t.Fatalf("published data: %q", contents)
	}
}

func TestResumableWorkerRetriesUnavailableDestination(t *testing.T) {
	db := uploadTestDB(t)
	orig := storageRootDir
	storageRootDir = t.TempDir()
	t.Cleanup(func() { storageRootDir = orig })

	const data = "retained staged bytes"
	s := newTransferFixture(t, db, 1, 1, data)
	checkUploadTest(t, storeResumableChunk(t.Context(), strings.NewReader(data), &s, 0, s.SizeBytes))
	checkUploadTest(t, db.Model(&s).Updates(map[string]any{
		"status": model.FileUploadSessionVerifying, "confirmed_bytes": s.SizeBytes, "stage_reserved_bytes": s.SizeBytes,
	}).Error)

	_, err := verifyNextUpload(db, VerifyUploadClaim)
	checkUploadTest(t, err)
	checkUploadTest(t, db.First(&s, s.ID).Error)
	if s.Status != model.FileUploadSessionWaiting || s.FailureReason != model.FileUploadPublishFailed ||
		s.ConfirmedBytes != s.SizeBytes || s.StageReservedBytes != s.SizeBytes {
		t.Fatalf("unavailable destination lost the retry state: %+v", s)
	}

	parent := filepath.Join(storageRootDir, config.GetConfig().Storage.Prefix.User, "owner")
	checkUploadTest(t, os.MkdirAll(parent, 0750))
	_, err = changeResumableQueueEntry(db, s.ID, s.UserID, true)
	checkUploadTest(t, err)
	_, err = requestUploadVerification(db, s.ID, s.UserID)
	checkUploadTest(t, err)
	_, err = verifyNextUpload(db, VerifyUploadClaim)
	checkUploadTest(t, err)
	assertUploadState(t, db, s.ID, model.FileUploadSessionCompleted)
	contents, err := os.ReadFile(filepath.Join(parent, filepath.Base(s.TargetPath)))
	checkUploadTest(t, err)
	if string(contents) != data {
		t.Fatalf("retry published %q", contents)
	}
}

// Set CRATER_TEST_CEPHFS_DIR to a disposable directory on a quota-capable CephFS mount.
func TestResumableCephFSQuota(t *testing.T) {
	mount := os.Getenv("CRATER_TEST_CEPHFS_DIR")
	if mount == "" {
		t.Skip("requires a CephFS test mount")
	}
	db := uploadTestDB(t)
	root, err := os.MkdirTemp(mount, "crater-upload-quota-")
	checkUploadTest(t, err)
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	original := storageRootDir
	storageRootDir = root
	t.Cleanup(func() { storageRootDir = original })
	userDir := filepath.Join(root, config.GetConfig().Storage.Prefix.User, "owner")
	checkUploadTest(t, os.MkdirAll(userDir, 0750))
	checkUploadTest(t, writeXattr(userDir, cephQuotaMaxBytesXattr, []byte("1048576")))
	contents := strings.Repeat("v", 700<<10)
	a, b := newTransferFixture(t, db, 1, 1, contents), newTransferFixture(t, db, 1, 2, contents)
	_, err = changeResumableQueueEntry(db, a.ID, a.UserID, true)
	checkUploadTest(t, err)
	checkUploadTest(t, reserveUploadCapacity(db, a.ID, a.UserID, 0))
	checkUploadTest(t, storeResumableChunk(t.Context(), strings.NewReader(contents), &a, 0, a.SizeBytes))
	checkUploadTest(t, db.Model(&a).Update("confirmed_bytes", a.SizeBytes).Error)
	_, err = changeResumableQueueEntry(db, a.ID, a.UserID, false)
	checkUploadTest(t, err)
	_, err = changeResumableQueueEntry(db, b.ID, b.UserID, true)
	checkUploadTest(t, err)
	if err := reserveUploadCapacity(db, b.ID, b.UserID, 0); err == nil {
		t.Fatal("paused upload was not charged against the real directory quota")
	}
	actual, err := readXattrInt64(userDir, cephDirectoryBytesXattr)
	checkUploadTest(t, err)
	usage, err := storagequota.PersonalUsage(db, 1, actual)
	checkUploadTest(t, err)
	if usage != actual+a.SizeBytes {
		t.Fatalf("combined CephFS usage = %d", usage)
	}
}
