package kthena

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

const (
	EngineVLLM           = "vLLM"
	LayoutCombined       = "combined"
	LayoutPD             = "disaggregated"
	ExecutionSingle      = "single"
	EntryValue           = "true"
	EngineAnnotation     = "crater.raids.io/engine"
	LayoutAnnotation     = "crater.raids.io/layout"
	ModelAnnotation      = "crater.raids.io/served-model"
	RoleConfigAnnotation = "crater.raids.io/role-config"
	EntryLabel           = "modelserving.volcano.sh/entry"
	RoleLabel            = "modelserving.volcano.sh/role"
	GroupLabel           = "modelserving.volcano.sh/group-name"
	VLLMImage            = "ghcr.io/volcano-sh/vllm-openai:v0.10.0-cu128-nixl-v0.4.1-lmcache-0.3.2"
)

// RoleSpec describes one independently replicated stage. Entry counts as a node.
// Pod profiles contain only fields Crater owns; callers cannot inject PodSpecs.
type RoleSpec struct {
	Name             string            `json:"name"`
	Instances        int64             `json:"instances"`
	Execution        string            `json:"execution"`
	NodesPerInstance int64             `json:"nodesPerInstance"`
	Entry            PodProfile        `json:"entry"`
	Worker           *PodProfile       `json:"worker,omitempty"`
	TensorParallel   int64             `json:"tensorParallel"`
	PipelineParallel int64             `json:"pipelineParallel"`
	EngineOptions    map[string]string `json:"engineOptions"`
}

type SecretKeyRef struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}

type PodProfile struct {
	SecretEnv         map[string]SecretKeyRef          `json:"secretEnv,omitempty"`
	Image             string                           `json:"image"`
	CPU               string                           `json:"cpu"`
	Memory            string                           `json:"memory"`
	GPU               string                           `json:"gpu"`
	GPUModel          string                           `json:"gpuModel"`
	ExtendedResources map[string]string                `json:"extendedResources,omitempty"`
	Env               map[string]string                `json:"env,omitempty"`
	ImageArchs        []string                         `json:"imageArchs,omitempty"`
	Selectors         []corev1.NodeSelectorRequirement `json:"selectors,omitempty"`
	Tolerations       []corev1.Toleration              `json:"tolerations,omitempty"`
}

func (p *PodProfile) Requests() corev1.ResourceList {
	r := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(p.CPU), corev1.ResourceMemory: resource.MustParse(p.Memory)}
	if p.GPU != "" && p.GPU != "0" {
		r[corev1.ResourceName(p.GPUModel)] = resource.MustParse(p.GPU)
	}
	for k, v := range p.ExtendedResources {
		r[corev1.ResourceName(k)] = resource.MustParse(v)
	}
	return r
}
