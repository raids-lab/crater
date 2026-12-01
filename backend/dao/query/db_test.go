// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package query

import (
	"context"
	"errors"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestTransactionCancellationWhileWaitingForConnection(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	pool.SetMaxOpenConns(1)
	held, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Close() })

	// Keep the only connection checked out until the canceled call has returned.
	previousWaits := pool.Stats().WaitCount
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	q := Use(db)
	go func() {
		done <- q.TransactionWithContext(ctx, func(*Query) error {
			return errors.New("transaction callback ran while the only connection was checked out")
		})
	}()
	const deadline = 5 * time.Second
	timer := time.NewTimer(deadline)
	defer timer.Stop()
	poll := time.NewTicker(time.Millisecond)
	defer poll.Stop()
	for pool.Stats().WaitCount == previousWaits {
		select {
		case <-poll.C:
		case err := <-done:
			t.Fatalf("transaction returned before checking out a connection: %v", err)
		case <-timer.C:
			t.Fatal("transaction never requested a connection")
		}
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want cancellation", err)
		}
	case <-timer.C:
		t.Fatal("transaction did not return when its request was canceled")
	}
}
