package handler

import (
	"time"

	"github.com/raids-lab/crater/internal/kthena"

	corev1 "k8s.io/api/core/v1"

	"github.com/raids-lab/crater/dao/model"
)

const (
	kthenaChatCompletionsPath      = "v1/chat/completions"
	inferenceServiceLabelManagedBy = "crater.raids.io/managed-by"
	inferenceServiceLabelUserID    = "crater.raids.io/user-id"
	inferenceServiceLabelAccountID = "crater.raids.io/account-id"
	inferenceServiceManagedByValue = "inference-service"

	inferenceServiceAnnotationUsername = "crater.raids.io/user"
	inferenceServiceAnnotationAccount  = "crater.raids.io/account"
	inferenceServiceAnnotationSource   = "crater.raids.io/model-source"
	inferenceServiceAnnotationModelID  = "crater.raids.io/platform-model-id"

	kthenaRouterService = "kthena-router"
	kthenaNamespace     = "kthena-system"
	kthenaProxyPrefix   = "openai"
	kthenaSchedulerName = "volcano"

	kthenaKindModelRoute = "ModelRoute"

	kthenaKindModelServer = "ModelServer"

	kthenaPhasePending           = "Pending"
	kthenaPhaseReady             = "Ready"
	kthenaPhaseActive            = "Active"
	kthenaPhaseDegraded          = "Degraded"
	kthenaPhaseProgressing       = "Progressing"
	kthenaPhaseStopping          = "Stopping"
	kthenaPhaseSuspended         = "Suspended"
	kthenaDiagnosticLevelWarning = "warning"

	inferenceModelSourcePlatform = "platform"
)

type CreateKthenaReq struct {
	Name            string            `json:"name"            binding:"required"`
	ModelSource     string            `json:"modelSource"`
	PlatformModelID uint              `json:"platformModelId"`
	ModelURI        string            `json:"modelURI"`
	ServedModel     string            `json:"servedModel"`
	BackendType     string            `json:"backendType"`
	CacheURI        string            `json:"cacheURI"`
	Replicas        int64             `json:"replicas"`
	Layout          string            `json:"layout"`
	Port            int64             `json:"port"`
	Roles           []kthena.RoleSpec `json:"roles"           binding:"required"`
	ModelSubPath    string            `json:"-"`
	ModelPVC        string            `json:"-"`
	BillingGate     bool              `json:"-"`
}

type KthenaServiceResp struct {
	Name              string              `json:"name"`
	Namespace         string              `json:"namespace"`
	Owner             string              `json:"owner"`
	UserInfo          model.UserInfo      `json:"userInfo"`
	ServedModel       string              `json:"servedModel"`
	Queue             string              `json:"queue"`
	Phase             string              `json:"phase"`
	DesiredReplicas   int64               `json:"desiredReplicas"`
	ReadyReplicas     *int64              `json:"readyReplicas,omitempty"`
	TotalResources    corev1.ResourceList `json:"totalResources"`
	Diagnostics       []KthenaDiagnostic  `json:"diagnostics,omitempty"`
	Access            KthenaAccess        `json:"access"`
	CreationTimestamp time.Time           `json:"createdAt"`

	Replicas    int64              `json:"-"`
	Roles       []kthena.RoleSpec  `json:"-"`
	RuntimePods []KthenaRuntimePod `json:"-"`
}

type KthenaResource struct {
	Kind string
	Name string
}

type KthenaRuntimePod struct {
	Group    string
	Role     string
	Instance string
	Name     string
	Entry    bool
	Ready    bool
	Stage    string
	Reason   string
	Message  string
}

// KthenaRuntimeGroup reports whether every configured role can serve.
type KthenaRuntimeGroup struct {
	Name  string              `json:"name"`
	Ready bool                `json:"ready"`
	Roles []KthenaRuntimeRole `json:"roles"`
}

// KthenaRuntimeRole compares the current instances to the role specification.
type KthenaRuntimeRole struct {
	Name             string                  `json:"name"`
	DesiredInstances int64                   `json:"desiredInstances"`
	ReadyInstances   int64                   `json:"readyInstances"`
	Instances        []KthenaRuntimeInstance `json:"instances"`
}

// KthenaRuntimeInstance points to the entry and worker Pods that form an instance.
type KthenaRuntimeInstance struct {
	Name     string   `json:"name"`
	Ready    bool     `json:"ready"`
	PodNames []string `json:"podNames"`
}

type KthenaAccess struct {
	ModelName    string `json:"modelName"`
	ProxyBaseURL string `json:"proxyBaseURL"`
	RouteName    string `json:"routeName,omitempty"`
	ServerName   string `json:"serverName,omitempty"`
}

type KthenaDiagnostic struct {
	Level   string `json:"level"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}
