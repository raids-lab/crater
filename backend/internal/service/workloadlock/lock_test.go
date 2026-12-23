package workloadlock

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestDeletionLockOrder(t *testing.T) {
	for _, scope := range [][2]uint{{4, 0}, {0, 7}, {4, 7}} {
		err := With(t.Context(), scope[0], scope[1], func() error {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
			defer cancel()
			if err := With(ctx, 4, 7, func() error { return nil }); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("admission overlapped deletion %v", scope)
			}
			return With(t.Context(), 7, 4, func() error { return nil })
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(accountLocks.entries)+len(userLocks.entries)+len(userAccountLocks.entries) != 0 {
		t.Fatal("leaked lock")
	}
}
