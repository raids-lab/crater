package kthena

import (
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

// CreateSpec contains only inputs to the single-node vLLM manifest.
type CreateSpec struct {
	Name, Image, ServedModel   string
	PlatformModelID            uint
	ModelSubPath, ModelPVC     string
	CPU, Memory, GPU, GPUModel string
	MaxRuntimeMinutes          int64
	BillingGate                bool
	Selectors                  []corev1.NodeSelectorRequirement
	Tolerations                []corev1.Toleration
}

func (s *CreateSpec) requests() (corev1.ResourceList, int64, error) {
	if !SupportedGPU(s.GPUModel) || !PinnedImage(s.Image) {
		return nil, 0, fmt.Errorf("unsupported vLLM hardware or image")
	}
	gpuName := corev1.ResourceName(s.GPUModel)
	requests := make(corev1.ResourceList, 3)
	for k, raw := range map[corev1.ResourceName]string{
		corev1.ResourceCPU: s.CPU, corev1.ResourceMemory: s.Memory, gpuName: s.GPU,
	} {
		quantity, err := resource.ParseQuantity(raw)
		if err != nil || quantity.Sign() <= 0 {
			return nil, 0, fmt.Errorf("invalid %s request %q", k, raw)
		}
		requests[k] = quantity
	}
	gpu := requests[gpuName]
	count, exact := gpu.AsInt64()
	if !exact {
		return nil, 0, fmt.Errorf("GPU request must be a whole number")
	}
	return requests, count, nil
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
