package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReclaimTargetStaysWithinRepository(t *testing.T) {
	const root = "incoming/Models"
	for _, target := range []string{root, root + "/Qwen", root + "/Qwen/model/weights", root + "-copy/Qwen/model"} {
		if safeReclaimTarget(target, root) {
			t.Fatalf("accepted path outside the expected repository depth: %q", target)
		}
	}
	if !safeReclaimTarget(root+"/Qwen/model", root) {
		t.Fatal("expected a repository below the collection root to be accepted")
	}
}

func TestReclaimParentCannotTraverseSymlink(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "incoming", "Models"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(base, "incoming", "Models", "linked")); err != nil {
		t.Skipf("could not create symlink on this platform: %v", err)
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if parent, err := openStorageRootNoSymlinks(root, "incoming/Models/linked"); err == nil {
		parent.Close()
		t.Fatal("reclaim must refuse a symlinked parent directory")
	}
}
