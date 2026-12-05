package handler

type SingleNodeServingRequest struct {
	Name            string `json:"name"            binding:"required"`
	PlatformModelID uint   `json:"platformModelId" binding:"required"`
	CPU             int64  `json:"cpu"             binding:"min=1"`
	MemoryGiB       int64  `json:"memoryGiB"       binding:"min=1"`
	GPUCount        int64  `json:"gpuCount"        binding:"min=1"`
	GPUModel        string `json:"gpuModel"        binding:"required"`
}
