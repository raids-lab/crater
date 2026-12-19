package kthena

const (
	EngineVLLM           = "vLLM"
	LayoutCombined       = "combined"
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
	UserIDLabel               = "crater.raids.io/user-id"
	AccountIDLabel            = "crater.raids.io/account-id"
	UsernameAnnotation        = "crater.raids.io/user"
	AccountAnnotation         = "crater.raids.io/account"
	SourceAnnotation          = "crater.raids.io/model-source"
	ModelIDAnnotation         = "crater.raids.io/platform-model-id"
	DisplayNameAnnotation     = "crater.raids.io/display-name"
	SharedCallValue           = "true"
	SharedCallLabel           = "crater.raids.io/public-account-call"
	MaxRuntimeAnnotation      = "crater.raids.io/max-runtime-minutes"
	RuntimeStartedAnnotation  = "crater.raids.io/runtime-started-at"
	RuntimeDeadlineAnnotation = "crater.raids.io/runtime-deadline"
	StopActorAnnotation       = "crater.raids.io/stop-actor"
	StopReasonAnnotation      = "crater.raids.io/stop-reason"
	StoppedAtAnnotation       = "crater.raids.io/stop-requested-at"
	SchedulerName             = "volcano"
	BillingGate               = "crater.raids.io/serving-meter"
)
