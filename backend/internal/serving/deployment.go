// Package serving holds the approved deployment specification shared by Crater and its native builder.
package serving

import (
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

const EngineVLLM = "vLLM"
const Combined = "combined"
const Single = "single"

type DeploymentSpec struct {
	Name                                         string
	PlatformModelID                              uint
	ModelSource, ModelURI, CacheURI, ServedModel string
	ModelSubPath, ModelPVC                       string
	BackendType, Layout                          string
	Port                                         int64
	BillingGate                                  bool
	Topology                                     ServingTopology
}

type ServingTopology struct {
	Replicas int64
	Roles    []RoleSpec
}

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

func (p *PodProfile) Requests() (corev1.ResourceList, error) {
	requests := corev1.ResourceList{}
	values := map[corev1.ResourceName]string{
		corev1.ResourceCPU: p.CPU, corev1.ResourceMemory: p.Memory, corev1.ResourceName(p.GPUModel): p.GPU,
	}
	for k, v := range values {
		q, err := resource.ParseQuantity(v)
		if err != nil || q.Sign() <= 0 {
			return nil, fmt.Errorf("invalid %s request %q", k, v)
		}
		requests[k] = q
	}
	return requests, nil
}

// Validate the only available topology before generating native objects. The CUDA image uses NVIDIA device-plugin resources.
func (s *DeploymentSpec) Validate() error {
	if s.BackendType != EngineVLLM || s.Layout != Combined || s.Topology.Replicas != 1 || len(s.Topology.Roles) != 1 {
		return fmt.Errorf("only a single combined vLLM replica is supported")
	}
	return validateSingleNodeRole(&s.Topology.Roles[0])
}
func validateSingleNodeRole(r *RoleSpec) error {
	if r.Name != "server" || r.Execution != Single || r.Instances != 1 || r.NodesPerInstance != 1 || r.Worker != nil ||
		r.PipelineParallel != 1 || r.TensorParallel <= 0 {
		return fmt.Errorf("unsupported single-node vLLM role")
	}
	if !supportedProfile(r) {
		return fmt.Errorf("unsupported vLLM hardware, image or engine options")
	}
	resources, err := r.Entry.Requests()
	if err != nil {
		return err
	}
	gpu := resources[corev1.ResourceName(r.Entry.GPUModel)]
	if n, exact := gpu.AsInt64(); !exact || n != r.TensorParallel {
		return fmt.Errorf("GPU count must match tensor parallel size")
	}
	return nil
}

var supportedGPUs = []string{
	"nvidia.com/gpu", "nvidia.com/a10", "nvidia.com/a30", "nvidia.com/a40", "nvidia.com/a100",
	"nvidia.com/a800", "nvidia.com/h100", "nvidia.com/h200", "nvidia.com/h800", "nvidia.com/l4",
	"nvidia.com/l40", "nvidia.com/l40s", "nvidia.com/t4", "nvidia.com/v100", "nvidia.com/v100-32gb",
	"nvidia.com/2080ti", "nvidia.com/rtx6000", "nvidia.com/b200",
}

// SupportedGPU limits the runtime to supported NVIDIA accelerator resources registered in the platform inventory.
func SupportedGPU(name string) bool {
	return slices.Contains(supportedGPUs, name)
}

func SupportedGPUModels() []string {
	return slices.Clone(supportedGPUs)
}
func PinnedImage(image string) bool {
	if strings.TrimSpace(image) != image || strings.ContainsAny(image, " \t\n") {
		return false
	}
	if _, digest, ok := strings.Cut(image, "@sha256:"); ok {
		const sha256HexLength = 64
		if strings.HasPrefix(image, "@") || len(digest) != sha256HexLength {
			return false
		}
		for _, c := range digest {
			if !strings.ContainsRune("0123456789abcdef", c) {
				return false
			}
		}
		return true
	}
	leaf := image[strings.LastIndex(image, "/")+1:]
	_, tag, ok := strings.Cut(leaf, ":")
	return ok && len(leaf) > len(tag)+1 && tag != "" && tag != "latest"
}

func supportedProfile(r *RoleSpec) bool {
	return SupportedGPU(r.Entry.GPUModel) && PinnedImage(r.Entry.Image) &&
		len(r.EngineOptions)+len(r.Entry.ExtendedResources)+len(r.Entry.Env)+len(r.Entry.SecretEnv) == 0
}
