package kthena_test

import (
	"testing"

	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/kthena/kthenatest"
	"github.com/raids-lab/crater/internal/serving"
)

func TestServingTopologyRejections(t *testing.T) {
	for name, change := range map[string]func(*serving.DeploymentSpec){
		"replicas":          func(s *serving.DeploymentSpec) { s.Topology.Replicas = 2 },
		"missing role":      func(s *serving.DeploymentSpec) { s.Topology.Roles = nil },
		"worker":            func(s *serving.DeploymentSpec) { s.Topology.Roles[0].NodesPerInstance = 2 },
		"multiple roles":    func(s *serving.DeploymentSpec) { s.Topology.Roles = append(s.Topology.Roles, s.Topology.Roles[0]) },
		"gpu count":         func(s *serving.DeploymentSpec) { s.Topology.Roles[0].Entry.GPU = "2" },
		"Pascal":            func(s *serving.DeploymentSpec) { s.Topology.Roles[0].Entry.GPUModel = "nvidia.com/p100" },
		"other runtime":     func(s *serving.DeploymentSpec) { s.BackendType = "SGLang" },
		"unversioned image": func(s *serving.DeploymentSpec) { s.Topology.Roles[0].Entry.Image = "vllm:latest" },
		"invalid quantity":  func(s *serving.DeploymentSpec) { s.Topology.Roles[0].Entry.Memory = "whole-node" },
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
