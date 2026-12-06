package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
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

func TestResumableCapacityRejectionAdmitsNextTransfer(t *testing.T) {
	db := uploadTestDB(t)
	original := storageRootDir
	storageRootDir = t.TempDir()
	t.Cleanup(func() { storageRootDir = original })
	userDir := filepath.Join(storageRootDir, config.GetConfig().Storage.Prefix.User, "owner")
	checkUploadTest(t, os.MkdirAll(userDir, 0750))

	a := newTransferFixture(t, db, 1, 1, "first")
	b := newTransferFixture(t, db, 2, 2, "second")
	staging := config.GetConfig().Storage.LargeFileUpload
	tooLarge := stagingByteLimit(staging.MaxStagingGiBTotal, defaultTotalStagingGiB) + 1
	checkUploadTest(t, db.Model(&a).UpdateColumn("size_bytes", tooLarge).Error)
	_, err := changeResumableQueueEntry(db, a.ID, a.UserID, true)
	checkUploadTest(t, err)
	_, err = changeResumableQueueEntry(db, b.ID, b.UserID, true)
	checkUploadTest(t, err)
	assertUploadState(t, db, b.ID, model.FileUploadSessionQueued)

	err = reserveUploadCapacity(db, a.ID, a.UserID, 1)
	if !errors.Is(err, &bizerr.BizError{Code: bizerr.Conflict.ResourceStatusError}) {
		t.Fatalf("outdated offset returned %v", err)
	}
	assertUploadState(t, db, a.ID, model.FileUploadSessionUploading)
	assertUploadState(t, db, b.ID, model.FileUploadSessionQueued)

	assertUploadStagingFull(t, reserveUploadCapacity(db, a.ID, a.UserID, 0))
	assertWaitingUploadProgress(t, db, a.ID, 0, 0)
	assertUploadState(t, db, b.ID, model.FileUploadSessionUploading)
}

func assertUploadStagingFull(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, &bizerr.BizError{Code: bizerr.Conflict.UploadStagingFull}) {
		t.Fatalf("expected UploadStagingFull, got %v", err)
	}
}

func assertWaitingUploadProgress(t *testing.T, db *gorm.DB, id uint, confirmed, reserved int64) {
	t.Helper()
	var session model.FileUploadSession
	checkUploadTest(t, db.First(&session, id).Error)
	if session.Status != model.FileUploadSessionWaiting || session.LeaseUntil != nil || session.QueuedAt != nil ||
		session.ConfirmedBytes != confirmed || session.StageReservedBytes != reserved {
		t.Fatalf("waiting upload has unexpected progress or lease: %+v", session)
	}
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
	setCephUploadTestQuota(t, userDir, 1<<20)
	contents := strings.Repeat("v", 700<<10)
	a, b := newTransferFixture(t, db, 1, 1, contents), newTransferFixture(t, db, 1, 2, contents)
	_, err = changeResumableQueueEntry(db, a.ID, a.UserID, true)
	checkUploadTest(t, err)
	checkUploadTest(t, reserveUploadCapacity(db, a.ID, a.UserID, 0))
	checkUploadTest(t, storeResumableChunk(t.Context(), strings.NewReader(contents), &a, 0, a.SizeBytes))
	checkUploadTest(t, db.Model(&a).Update("confirmed_bytes", a.SizeBytes).Error)
	_, err = changeResumableQueueEntry(db, a.ID, a.UserID, false)
	checkUploadTest(t, err)
	assertWaitingUploadProgress(t, db, a.ID, a.SizeBytes, a.SizeBytes)
	assertCephDirectoryBytes(t, userDir, 0)
	usage, err := storagequota.PersonalUsage(db, a.UserID, 0)
	checkUploadTest(t, err)
	if usage != a.SizeBytes {
		t.Fatalf("paused upload usage = %d, want %d", usage, a.SizeBytes)
	}

	next := newTransferFixture(t, db, 2, 3, "independent transfer")
	_, err = changeResumableQueueEntry(db, b.ID, b.UserID, true)
	checkUploadTest(t, err)
	_, err = changeResumableQueueEntry(db, next.ID, next.UserID, true)
	checkUploadTest(t, err)
	assertUploadState(t, db, next.ID, model.FileUploadSessionQueued)
	assertUploadStagingFull(t, reserveUploadCapacity(db, b.ID, b.UserID, 0))
	assertWaitingUploadProgress(t, db, b.ID, 0, 0)
	assertUploadState(t, db, next.ID, model.FileUploadSessionUploading)
	_, err = changeResumableQueueEntry(db, next.ID, next.UserID, false)
	checkUploadTest(t, err)
	t.Log("The 1 MiB quota charged a paused 700 KiB reservation, rejected the second, and admitted the queued transfer.")

	parent, err := os.OpenRoot(userDir)
	checkUploadTest(t, err)
	defer parent.Close()
	// Fill enough space after the reservation to leave less than the approved size available.
	const fillerBytes = 400 << 10
	writeCephUploadFixture(t, parent, "filler", strings.Repeat("0", fillerBytes))
	assertCephDirectoryBytes(t, userDir, fillerBytes)
	verifyCephQuotaUpload(t, db, a.ID, a.UserID)
	assertWaitingUploadProgress(t, db, a.ID, a.SizeBytes, a.SizeBytes)
	checkUploadTest(t, db.First(&a, a.ID).Error)
	if a.FailureReason != model.FileUploadPublishFailed {
		t.Fatalf("expected publish failure while the destination is full, got %s", a.FailureReason)
	}
	assertNoUploadStage(t, parent, filepath.Base(a.TargetPath))
	assertNoUploadStage(t, parent, resumablePublishStageName(&a))

	checkUploadTest(t, parent.Remove("filler"))
	assertCephDirectoryBytes(t, userDir, 0)
	stagedFile := filepath.Join(root, resumableStageDirectory, resumableStageName(&a), uploadStagePayload)
	stagedInfo, err := os.Stat(stagedFile)
	checkUploadTest(t, err)
	verifyCephQuotaUpload(t, db, a.ID, a.UserID)
	var completed model.FileUploadSession
	checkUploadTest(t, db.First(&completed, a.ID).Error)
	if completed.Status != model.FileUploadSessionCompleted || completed.StageReservedBytes != 0 || completed.StageReservedAt != nil {
		t.Fatalf("publish retry did not release its reservation: %+v", completed)
	}
	file, err := parent.Open(filepath.Base(a.TargetPath))
	checkUploadTest(t, err)
	publishedInfo, err := verifyResumableFile(t.Context(), file, &a)
	_ = file.Close()
	checkUploadTest(t, err)
	if os.SameFile(stagedInfo, publishedInfo) {
		t.Fatal("published file shares its staging inode outside the personal quota domain")
	}
	assertCephDirectoryBytes(t, userDir, a.SizeBytes)
	usage, err = storagequota.PersonalUsage(db, a.UserID, a.SizeBytes)
	checkUploadTest(t, err)
	if usage != a.SizeBytes {
		t.Fatalf("published upload counted twice: usage = %d, want %d", usage, a.SizeBytes)
	}
	t.Log("Publication stopped when the destination quota filled, then retried across quota domains with the approved SHA-256 and no duplicate usage.")
	checkResumableCephExpiry(t, db, parent, a.SizeBytes)
}

func verifyCephQuotaUpload(t *testing.T, db *gorm.DB, id, userID uint) {
	t.Helper()
	_, err := changeResumableQueueEntry(db, id, userID, true)
	checkUploadTest(t, err)
	_, err = requestUploadVerification(db, id, userID)
	checkUploadTest(t, err)
	processed, err := verifyNextUpload(db, VerifyUploadClaim)
	checkUploadTest(t, err)
	if !processed {
		t.Fatal("verification worker did not claim the upload")
	}
}

func checkResumableCephExpiry(t *testing.T, db *gorm.DB, parent *os.Root, publishedBytes int64) {
	t.Helper()
	const partial = 64 << 10
	data := strings.Repeat("x", 2*partial)
	session := newTransferFixture(t, db, 1, 4, data)
	_, err := changeResumableQueueEntry(db, session.ID, session.UserID, true)
	checkUploadTest(t, err)
	checkUploadTest(t, reserveUploadCapacity(db, session.ID, session.UserID, 0))
	checkUploadTest(t, storeResumableChunk(t.Context(), strings.NewReader(data[:partial]), &session, 0, partial))
	checkUploadTest(t, db.Model(&session).UpdateColumn("confirmed_bytes", partial).Error)
	setCephUploadTestQuota(t, parent.Name(), 768<<10)
	assertUploadStagingFull(t, reserveUploadCapacity(db, session.ID, session.UserID, partial))
	assertWaitingUploadProgress(t, db, session.ID, partial, session.SizeBytes)

	setCephUploadTestQuota(t, parent.Name(), 1<<20)
	_, err = changeResumableQueueEntry(db, session.ID, session.UserID, true)
	checkUploadTest(t, err)
	checkUploadTest(t, reserveUploadCapacity(db, session.ID, session.UserID, partial))
	checkUploadTest(t, storeResumableChunk(t.Context(), strings.NewReader(data[partial:]), &session, partial, partial))
	past := time.Now().Add(-25 * time.Hour)
	checkUploadTest(t, db.Model(&session).Updates(map[string]any{"confirmed_bytes": session.SizeBytes, "last_progress_at": past}).Error)
	_, err = changeResumableQueueEntry(db, session.ID, session.UserID, false)
	checkUploadTest(t, err)

	stageDir := filepath.Join(storageRootDir, resumableStageDirectory, resumableStageName(&session))
	checkUploadTest(t, os.Chtimes(stageDir, past, past))
	destinationStage := resumablePublishStageName(&session)
	checkUploadTest(t, parent.Mkdir(destinationStage, uploadStageDirMode))
	writeCephUploadFixture(t, parent, filepath.Join(destinationStage, uploadStagePayload), data[:partial])
	assertCephDirectoryBytes(t, parent.Name(), publishedBytes+partial)
	checkUploadTest(t, cleanupStaleResumableStages(db, time.Now().Add(-resumableUploadRetention)))
	if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
		t.Fatalf("expired source stage remained: %v", err)
	}
	assertNoUploadStage(t, parent, destinationStage)
	assertWaitingUploadProgress(t, db, session.ID, 0, 0)
	assertCephDirectoryBytes(t, parent.Name(), publishedBytes)
	t.Log("Quota reduction preserved the confirmed bytes and reservation. Expiry removed both stages and released the reservation.")
}

func writeCephUploadFixture(t *testing.T, parent *os.Root, name, data string) {
	t.Helper()
	file, err := parent.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, uploadStageFileMode)
	checkUploadTest(t, err)
	_, err = writeUploadStage(strings.NewReader(data), file, uploadStageFileMode)
	checkUploadTest(t, err)
}

// CRATER_TEST_CEPHFS_SET_QUOTA can point to a test executable that accepts an
// absolute scratch directory and size in bytes when the test mount can only read quotas.
func setCephUploadTestQuota(t *testing.T, path string, bytes int64) {
	t.Helper()
	value := strconv.FormatInt(bytes, 10)
	if command := os.Getenv("CRATER_TEST_CEPHFS_SET_QUOTA"); command != "" {
		output, err := exec.CommandContext(t.Context(), command, path, value).CombinedOutput()
		if err != nil {
			t.Fatalf("set CephFS quota in fixture: %v: %s", err, output)
		}
	} else {
		checkUploadTest(t, writeXattr(path, cephQuotaMaxBytesXattr, []byte(value)))
	}
	got, err := readXattrInt64(path, cephQuotaMaxBytesXattr)
	checkUploadTest(t, err)
	if got != bytes {
		t.Fatalf("CephFS quota = %d, want %d", got, bytes)
	}
}

func assertCephDirectoryBytes(t *testing.T, path string, want int64) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		got, err := readXattrInt64(path, cephDirectoryBytesXattr)
		checkUploadTest(t, err)
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("CephFS recursive directory usage = %d, want %d", got, want)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
