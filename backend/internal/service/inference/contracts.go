package inference

import (
	"time"

	"github.com/raids-lab/crater/internal/serving"

	corev1 "k8s.io/api/core/v1"

	"github.com/raids-lab/crater/dao/model"
)

const (
	RouterService     = "kthena-router"
	RouterNamespace   = "kthena-system"
	kthenaProxyPrefix = "openai"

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

type KthenaServiceResp struct {
	ID                string              `json:"id"`
	PlatformModelID   uint                `json:"platformModelId"`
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
	Roles       []serving.RoleSpec `json:"-"`
	RuntimePods []KthenaRuntimePod `json:"-"`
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
	RouteID      string `json:"routeId"`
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
