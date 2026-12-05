package kthena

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

const (
	UserIDLabel           = "crater.raids.io/user-id"
	AccountIDLabel        = "crater.raids.io/account-id"
	UsernameAnnotation    = "crater.raids.io/user"
	AccountAnnotation     = "crater.raids.io/account"
	SourceAnnotation      = "crater.raids.io/model-source"
	ModelIDAnnotation     = "crater.raids.io/platform-model-id"
	DisplayNameAnnotation = "crater.raids.io/display-name"
	SchedulerName         = "volcano"
	BillingGate           = "crater.raids.io/serving-meter"
)
