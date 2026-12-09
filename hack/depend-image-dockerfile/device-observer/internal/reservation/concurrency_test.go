package reservation

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"
)

type batchGate struct {
	entered chan struct{}
	release chan struct{}
}

func (g batchGate) Request(ctx context.Context, method, path, contentType string, body, out any) error {
	if method != http.MethodPost {
		return fmt.Errorf("unexpected method")
	}
	g.entered <- struct{}{}
	select {
	case <-g.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestBatchLaunchesAllCreatesBeforeWaitingForAny(t *testing.T) {
	cfg, in := fixture()
	gate := batchGate{make(chan struct{}, 8), make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- createBatch(ctx, gate, cfg, in.Node, []string{gpuResource, gpuResource, gpuResource, gpuResource, gpuResource, gpuResource, gpuResource, gpuResource}, nil)
	}()
	for i := 0; i < 8; i++ {
		select {
		case <-gate.entered:
		case <-ctx.Done():
			t.Fatal("creations were serialized behind a pending Pod")
		}
	}
	close(gate.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
