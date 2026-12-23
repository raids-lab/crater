package helper

import (
	"testing"

	"github.com/raids-lab/crater/pkg/config"
)

func TestManagerLeaderElection(t *testing.T) {
	cfg := &config.Config{EnableLeaderElection: true}
	ms := NewManagerSetup(nil, cfg)
	opts := ms.managerOptions()
	if !opts.LeaderElection {
		t.Fatal("expected leader election when background workers are enabled")
	}
	cfg.DisableBackgroundWorkers = true
	if ms.managerOptions().LeaderElection {
		t.Fatal("API-only mode must not elect a leader")
	}
}
