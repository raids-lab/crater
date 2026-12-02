package storage

import (
	"os"
	"testing"
)

func TestReclaimOnlyOneExecutorOwnsStorage(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	unlock, err := lockReclaimStorage(root)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := lockReclaimStorage(root); err == nil {
		second()
		unlock()
		t.Fatal("two executors obtained the same cleanup lock")
	}
	unlock()
	retry, err := lockReclaimStorage(root)
	if err != nil {
		t.Fatalf("cleanup retry could not take the released lock: %v", err)
	}
	retry()
}
