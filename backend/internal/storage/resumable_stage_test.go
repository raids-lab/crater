package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
