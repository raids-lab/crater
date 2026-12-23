//go:build agent

package storage

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/raids-lab/crater/pkg/storagequota"
)

//nolint:gocyclo // Exercises pagination, filesystem containment, and HTTP authentication end to end.
func TestAgentMetadataRoutesBoundAndScopeFilesystemReads(t *testing.T) {
	previous := storageRootDir
	storageRootDir = t.TempDir()
	t.Cleanup(func() { storageRootDir = previous })
	for _, dir := range []string{"users/alice", "users/bob"} {
		if err := os.MkdirAll(filepath.Join(storageRootDir, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"alice/train.py", "alice/train.json", "alice/.env", "bob/secret.txt"} {
		if err := os.WriteFile(filepath.Join(storageRootDir, "users", name), []byte("private content"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("../bob", filepath.Join(storageRootDir, "users", "alice", "link")); err != nil {
		t.Fatal(err)
	}

	const signingSecret = "storage-metadata-test"
	t.Setenv(storagequota.InternalTokenEnv, storagequota.DeriveInternalToken(signingSecret))
	router := gin.New()
	registerFileMetadataRoutes(router)
	httpServer := httptest.NewServer(router)
	t.Cleanup(httpServer.Close)
	client := storagequota.NewClient(httpServer.URL, signingSecret)
	ctx := t.Context()
	first, err := client.ListFileMetadata(ctx, "users/alice", ".", "train", 0, 1)
	if err != nil || len(first.Items) != 1 || first.NextCursor == nil {
		t.Fatalf("page=%+v err=%v", first, err)
	}
	next, err := client.ListFileMetadata(ctx, "users/alice", ".", "train", *first.NextCursor, 1)
	if err != nil || len(next.Items) != 1 || next.Items[0].Name == first.Items[0].Name {
		t.Fatalf("next=%+v err=%v", next, err)
	}
	item, err := client.GetFileMetadata(ctx, "users/alice", "train.py")
	if err != nil || item.Name != "train.py" || item.Type != agentMetadataFileType || item.SizeBytes != 15 {
		t.Fatalf("item=%+v err=%v", item, err)
	}
	for _, name := range []string{".env", "link/secret.txt"} {
		if _, err := client.GetFileMetadata(ctx, "users/alice", name); !storagequota.FileMetadataNotFound(err) {
			t.Fatalf("unexpected metadata result for %s: %v", name, err)
		}
	}
	if _, err := client.GetFileMetadata(ctx, "users/alice", "../bob/secret.txt"); err == nil {
		t.Fatal("traversal unexpectedly succeeded")
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := client.ListFileMetadata(ctx, "users/alice", ".", "", 0, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/internal/storage/file-list?root=users/alice&limit=1", http.NoBody)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated metadata status %d", w.Code)
	}
}
