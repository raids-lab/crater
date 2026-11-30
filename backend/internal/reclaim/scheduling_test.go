package reclaim

import (
	"context"
	"testing"
	"time"
)

func TestIdleWorkerWaitsForNotification(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wake := make(chan struct{}, 1)
	result := make(chan bool, 1)
	go func() { result <- waitForReclaim(ctx, wake, nil) }()
	select {
	case <-result:
		t.Fatal("an empty queue woke up without a notification")
	case <-time.After(30 * time.Millisecond):
	}
	wake <- struct{}{}
	select {
	case proceed := <-result:
		if !proceed {
			t.Fatal("notification did not wake the worker")
		}
	case <-time.After(time.Second):
		t.Fatal("notification was lost")
	}
}

func TestRetryWaitEndsAtDeadlineOrEarlierNotification(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	due := time.Now().Add(-time.Second)
	if !waitForReclaim(ctx, nil, &due) {
		t.Fatal("a persisted overdue task should resume immediately")
	}

	wake := make(chan struct{}, 1)
	wake <- struct{}{}
	later := time.Now().Add(time.Hour)
	if !waitForReclaim(ctx, wake, &later) {
		t.Fatal("a new batch should interrupt the scheduled retry wait")
	}

	cancel()
	if waitForReclaim(ctx, nil, nil) {
		t.Fatal("stopping the backend should stop an idle worker")
	}
}

func TestNextMidnightUsesBeijingTime(t *testing.T) {
	cases := []struct {
		now  string
		want string
	}{
		{"2026-11-25T15:59:59Z", "2026-11-25T16:00:00Z"},
		{"2026-11-25T16:00:00Z", "2026-11-26T16:00:00Z"},
		{"2026-12-31T23:00:00Z", "2027-01-01T16:00:00Z"},
	}
	for _, test := range cases {
		now, err := time.Parse(time.RFC3339, test.now)
		if err != nil {
			t.Fatal(err)
		}
		if got := nextMidnight(now).UTC().Format(time.RFC3339); got != test.want {
			t.Fatalf("next midnight for %s = %s, want %s", test.now, got, test.want)
		}
	}
}
