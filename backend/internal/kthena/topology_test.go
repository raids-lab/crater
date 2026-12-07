package kthena_test

import (
	"testing"

	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/kthena/kthenatest"
)

func TestServingProfileRejections(t *testing.T) {
	for name, change := range map[string]func(*kthena.CreateSpec){
		"fractional GPU":    func(s *kthena.CreateSpec) { s.GPU = "1500m" },
		"missing GPU":       func(s *kthena.CreateSpec) { s.GPU = "0" },
		"Pascal":            func(s *kthena.CreateSpec) { s.GPUModel = "nvidia.com/p100" },
		"unversioned image": func(s *kthena.CreateSpec) { s.Image = "vllm:latest" },
		"invalid quantity":  func(s *kthena.CreateSpec) { s.Memory = "whole-node" },
	} {
		t.Run(name, func(t *testing.T) {
			spec := kthenatest.Request(t)
			change(spec)
			if obj, err := kthena.BuildModelServing(spec, &kthena.Placement{}, "jobs"); err == nil || obj != nil {
				t.Fatal("unsupported deployment accepted")
			}
		})
	}
}
