package storage

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"github.com/raids-lab/crater/dao/model"
)

func TestResumableUploadRecoversConfirmedOffset(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "file"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })

	if err := writeResumableChunk(t.Context(), file, strings.NewReader("first"), 0, 5, rate.Inf); err != nil {
		t.Fatalf("write first chunk: %v", err)
	}
	for _, tc := range []struct{ name, data string }{
		{name: "short body", data: "se"},
		{name: "oversized body", data: "second!"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := writeResumableChunk(t.Context(), file, strings.NewReader(tc.data), 5, 6, rate.Inf); err == nil {
				t.Fatal("malformed chunk was accepted")
			}
			current, err := os.ReadFile(file.Name())
			if err != nil || string(current) != "first" {
				t.Fatalf("staged bytes = %q, error = %v, want only the confirmed chunk", current, err)
			}
		})
	}

	// This tail represents a disk write whose transaction did not commit.
	if _, err := file.WriteAt([]byte("unconfirmed"), 5); err != nil {
		t.Fatal(err)
	}
	if err := writeResumableChunk(t.Context(), file, strings.NewReader("second"), 5, 6, rate.Inf); err != nil {
		t.Fatalf("resume at confirmed offset: %v", err)
	}
	if got, err := os.ReadFile(file.Name()); err != nil || string(got) != "firstsecond" {
		t.Fatalf("staged bytes = %q, error = %v, want both confirmed chunks", got, err)
	}
}

func TestResumableUploadVerifiesActualSizeAndDigest(t *testing.T) {
	approved := "original bytes"
	sum := sha256.Sum256([]byte(approved))
	session := model.FileUploadSession{SizeBytes: int64(len(approved)), SHA256: hex.EncodeToString(sum[:])}
	for _, tc := range []struct {
		name, contents string
		wantMismatch   bool
	}{
		{name: "approved contents", contents: approved},
		{name: "same size different digest", contents: "Original bytes", wantMismatch: true},
		{name: "shorter file", contents: "short", wantMismatch: true},
		{name: "larger file", contents: approved + "+", wantMismatch: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := filepath.Join(t.TempDir(), "staged")
			if err := os.WriteFile(name, []byte(tc.contents), 0o600); err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = file.Close() })
			_, err = verifyResumableFile(t.Context(), file, &session)
			if tc.wantMismatch && !errors.Is(err, errResumableIntegrity) {
				t.Fatalf("verification error = %v, want an integrity failure", err)
			}
			if !tc.wantMismatch && err != nil {
				t.Fatalf("verification error = %v, want success", err)
			}
		})
	}
}

func TestResumableCrossFilesystemPublishRetry(t *testing.T) {
	const data = "approved bytes"
	stage, parent := crossFilesystemUploadRoots(t, data)
	file, err := stage.Open(uploadStagePayload)
	checkUploadTest(t, err)
	defer file.Close()
	digest := sha256.Sum256([]byte(data))
	session := &model.FileUploadSession{ID: 1, StagingKey: rand.Text(), SizeBytes: int64(len(data)), SHA256: hex.EncodeToString(digest[:])}
	info, err := verifyResumableFile(t.Context(), file, session)
	checkUploadTest(t, err)
	var quotaErr error
	publish := func(name string) error {
		return publishResumableFile(t.Context(), stage, parent, file, info, name, session, func() (int64, error) { return -1, quotaErr })
	}
	checkUploadTest(t, publish("published"))
	first, err := parent.Stat("published")
	checkUploadTest(t, err)
	// A child can die after linking the target and before removing its staged link.
	stale := resumablePublishStageName(session)
	checkUploadTest(t, parent.Mkdir(stale, uploadStageDirMode))
	checkUploadTest(t, parent.Link("published", filepath.Join(stale, uploadStagePayload)))
	quotaErr = syscall.EDQUOT
	checkUploadTest(t, publish("published"))
	assertNoUploadStage(t, parent, stale)
	again, err := parent.Stat("published")
	checkUploadTest(t, err)
	contents, err := parent.ReadFile("published")
	checkUploadTest(t, err)
	if !os.SameFile(first, again) || string(contents) != data {
		t.Fatal("retry replaced or changed the already-published file")
	}

	const other = "different data"
	checkUploadTest(t, parent.WriteFile("existing", []byte(other), 0600))
	if err := publish("existing"); !errors.Is(err, errUploadTargetExists) {
		t.Fatalf("conflicting target returned %v", err)
	}
	contents, err = parent.ReadFile("existing")
	checkUploadTest(t, err)
	if string(contents) != other {
		t.Fatal("publish changed the existing destination")
	}
}

func crossFilesystemUploadRoots(t *testing.T, data string) (source, destination *os.Root) {
	t.Helper()
	secondFS := os.Getenv("CRATER_TEST_SECOND_FS")
	if secondFS == "" {
		t.Skip("set CRATER_TEST_SECOND_FS to a scratch directory on another filesystem")
	}
	targetDir, err := os.MkdirTemp(secondFS, "crater-publish-")
	checkUploadTest(t, err)
	t.Cleanup(func() { checkUploadTest(t, os.RemoveAll(targetDir)) })
	destination, err = os.OpenRoot(targetDir)
	checkUploadTest(t, err)
	t.Cleanup(func() { _ = destination.Close() })
	source, err = os.OpenRoot(t.TempDir())
	checkUploadTest(t, err)
	t.Cleanup(func() { _ = source.Close() })
	checkUploadTest(t, source.WriteFile(uploadStagePayload, []byte(data), uploadStageFileMode))
	if err := publishUploadNoClobber(source, destination, "probe"); !errors.Is(err, syscall.EXDEV) {
		t.Fatalf("fixture must span filesystems: link returned %v", err)
	}
	return source, destination
}

func assertNoUploadStage(t *testing.T, parent *os.Root, stage string) {
	t.Helper()
	if _, err := parent.Lstat(stage); !os.IsNotExist(err) {
		t.Fatalf("stage %s should be absent after cleanup: %v", stage, err)
	}
}

const (
	interruptedCopyBytes     = 128 << 10
	interruptedCopyTargetEnv = "CRATER_TEST_INTERRUPTED_COPY_TARGET"
	interruptedCopyKeyEnv    = "CRATER_TEST_INTERRUPTED_COPY_KEY"
)

func TestResumableInterruptedPublishRecoversStage(t *testing.T) {
	if target := os.Getenv(interruptedCopyTargetEnv); target != "" {
		parent, err := os.OpenRoot(target)
		checkUploadTest(t, err)
		defer parent.Close()
		session := &model.FileUploadSession{ID: 1, StagingKey: os.Getenv(interruptedCopyKeyEnv)}
		source := io.MultiReader(strings.NewReader(strings.Repeat("v", interruptedCopyBytes)), os.Stdin)
		checkUploadTest(t, copyAndPublishResumableFile(source, parent, "published", session))
		return
	}

	const fileBytes = 700 << 10
	data := strings.Repeat("v", fileBytes)
	source, parent := crossFilesystemUploadRoots(t, data)
	checkQuota := os.Getenv("CRATER_TEST_SECOND_FS") == os.Getenv("CRATER_TEST_CEPHFS_DIR")
	if checkQuota {
		setCephUploadTestQuota(t, parent.Name(), fileBytes)
	}
	digest := sha256.Sum256([]byte(data))
	session := &model.FileUploadSession{ID: 1, StagingKey: rand.Text(), SizeBytes: fileBytes, SHA256: hex.EncodeToString(digest[:])}
	other := resumablePublishStageName(&model.FileUploadSession{ID: 2, StagingKey: rand.Text()})
	checkUploadTest(t, parent.Mkdir(other, uploadStageDirMode))
	stopInterruptedUploadCopy(t, parent, session)
	if checkQuota {
		assertCephDirectoryBytes(t, parent.Name(), interruptedCopyBytes)
	}

	file, err := source.Open(uploadStagePayload)
	checkUploadTest(t, err)
	defer file.Close()
	info, err := verifyResumableFile(t.Context(), file, session)
	checkUploadTest(t, err)
	checkUploadTest(t, publishResumableFile(t.Context(), source, parent, file, info, "published", session, func() (int64, error) { return -1, nil }))
	assertNoUploadStage(t, parent, resumablePublishStageName(session))
	_, err = parent.Stat(other)
	checkUploadTest(t, err)
	published, err := parent.Open("published")
	checkUploadTest(t, err)
	defer published.Close()
	_, err = verifyResumableFile(t.Context(), published, session)
	checkUploadTest(t, err)
	if checkQuota {
		assertCephDirectoryBytes(t, parent.Name(), fileBytes)
		t.Log("The killed worker left 128 KiB staged. Retry published exactly 700 KiB under a 700 KiB CephFS quota.")
	}
}

func stopInterruptedUploadCopy(t *testing.T, parent *os.Root, session *model.FileUploadSession) {
	t.Helper()
	executable, err := os.Executable()
	checkUploadTest(t, err)
	cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestResumableInterruptedPublishRecoversStage$")
	cmd.Env = append(os.Environ(), interruptedCopyTargetEnv+"="+parent.Name(), interruptedCopyKeyEnv+"="+session.StagingKey)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	stdin, err := cmd.StdinPipe()
	checkUploadTest(t, err)
	checkUploadTest(t, cmd.Start())
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		_ = stdin.Close()
	})

	payload := filepath.Join(resumablePublishStageName(session), uploadStagePayload)
	deadline := time.Now().Add(10 * time.Second)
	for {
		if info, err := parent.Stat(payload); err == nil && info.Size() == interruptedCopyBytes {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker did not reach the middle of the copy")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := removeResumablePublishStage(parent, session); !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Fatalf("reclaim while the worker still holds the stage lock: %v", err)
	}
	partial, err := parent.Open(payload)
	checkUploadTest(t, err)
	checkUploadTest(t, partial.Sync())
	checkUploadTest(t, partial.Close())
	checkUploadTest(t, cmd.Process.Kill())
	if err := cmd.Wait(); err == nil {
		t.Fatal("the worker completed before it could be killed")
	}
	info, err := parent.Stat(payload)
	checkUploadTest(t, err)
	if info.Size() != interruptedCopyBytes {
		t.Fatalf("interrupted destination has %d bytes, want %d", info.Size(), interruptedCopyBytes)
	}
}
