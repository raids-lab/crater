package inference

import (
	"time"

	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/service"

	corev1 "k8s.io/api/core/v1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/pkg/podinfo"
)

const (
	RouterService     = "kthena-router"
	RouterNamespace   = "kthena-system"
	kthenaProxyPrefix = "openai"

	kthenaPhasePending           = "Pending"
	kthenaPhaseReady             = "Ready"
	kthenaPhaseActive            = "Active"
	kthenaPhaseDegraded          = "Degraded"
	kthenaPhaseProgressing       = "Progressing"
	kthenaPhaseStopping          = "Stopping"
	kthenaPhaseSuspended         = "Suspended"
	kthenaDiagnosticLevelWarning = "warning"
)

type KthenaServiceResp struct {
	MaxRuntimeMinutes int64          `json:"maxRuntimeMinutes"`
	RuntimeStartedAt  string         `json:"runtimeStartedAt,omitempty"`
	RuntimeDeadline   string         `json:"runtimeDeadline,omitempty"`
	StopRequestedAt   string         `json:"stopRequestedAt,omitempty"`
	StopActor         string         `json:"stopActor,omitempty"`
	StopReason        StopReason     `json:"stopReason,omitempty"`
	Shareable         bool           `json:"shareable"`
	Shared            bool           `json:"shared"`
	ID                string         `json:"id"`
	PlatformModelID   uint           `json:"platformModelId"`
	Name              string         `json:"name"`
	Namespace         string         `json:"namespace"`
	Owner             string         `json:"owner"`
	UserInfo          model.UserInfo `json:"userInfo"`
	ServedModel       string         `json:"servedModel"`
	Queue             string         `json:"queue"`
	Phase             string         `json:"phase"`
	UserID            uint           `json:"-"`
	AccountID         uint           `json:"-"`
	Account           string         `json:"account,omitempty"`
	Nodes             []string       `json:"-"`

	DesiredReplicas    int64                          `json:"desiredReplicas"`
	ReadyReplicas      *int64                         `json:"readyReplicas,omitempty"`
	QuotaResources     corev1.ResourceList            `json:"quotaResources"`
	AllocatedResources corev1.ResourceList            `json:"allocatedResources"`
	Admitted           bool                           `json:"admitted"`
	TotalResources     corev1.ResourceList            `json:"totalResources"`
	InstanceResources  corev1.ResourceList            `json:"instanceResources,omitempty"`
	Configuration      *KthenaConfiguration           `json:"configuration,omitempty"`
	BilledPoints       *float64                       `json:"billedPoints,omitempty"`
	History            *service.ServingBillingSummary `json:"history,omitempty"`
	HistoryUnavailable bool                           `json:"historyUnavailable,omitempty"`
	Pods               []KthenaPod                    `json:"pods,omitempty"`
	RuntimeGroups      []KthenaRuntimeGroup           `json:"runtimeGroups,omitempty"`
	Diagnostics        []KthenaDiagnostic             `json:"diagnostics,omitempty"`
	Access             KthenaAccess                   `json:"access"`
	CreationTimestamp  time.Time                      `json:"createdAt"`

	Replicas    int64              `json:"-"`
	Engine      string             `json:"-"`
	Roles       []kthena.Role      `json:"-"`
	RuntimePods []KthenaRuntimePod `json:"-"`
}

type KthenaRuntimePod struct {
	Group    string `json:"group"`
	Role     string `json:"role"`
	Instance string `json:"instance"`
	Name     string `json:"name"`
	Entry    bool   `json:"entry"`
	Ready    bool   `json:"ready"`
	Stage    string `json:"stage"`
	Reason   string `json:"reason,omitempty"`
	Message  string `json:"message,omitempty"`
}

// KthenaPod is the read-only Pod projection exposed by deployment details.
type KthenaPod struct {
	KthenaRuntimePod
	UID        string              `json:"uid"`
	Namespace  string              `json:"namespace"`
	NodeName   string              `json:"nodeName,omitempty"`
	IP         string              `json:"ip,omitempty"`
	Phase      corev1.PodPhase     `json:"phase"`
	Resources  corev1.ResourceList `json:"resources"`
	Containers []podinfo.Container `json:"containers"`
	CreatedAt  time.Time           `json:"createdAt"`
	PodReady   bool                `json:"podReady"`
}

// KthenaConfiguration describes the supported settings stored on the deployment.
type KthenaConfiguration struct {
	Engine string        `json:"engine"`
	Roles  []kthena.Role `json:"roles"`
}

// KthenaRuntimeGroup reports whether every configured role can serve.
type KthenaRuntimeGroup struct {
	Name  string              `json:"name"`
	Ready bool                `json:"ready"`
	Roles []KthenaRuntimeRole `json:"roles"`
}

// KthenaRuntimeRole compares the current instances to the role specification.
type KthenaRuntimeRole struct {
	Name             string `json:"name"`
	DesiredInstances int64  `json:"desiredInstances"`
	ReadyInstances   int64  `json:"readyInstances"`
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
