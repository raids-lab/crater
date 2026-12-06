package kthena

import (
	"encoding/json"

	"github.com/raids-lab/crater/internal/serving"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/dao/model"
	engines "github.com/raids-lab/crater/internal/kthena/runtime"
)

func buildServingPod(
	req *serving.DeploymentSpec,
	role *serving.RoleSpec,
	token *Placement,
	labels map[string]string,
) (map[string]any, error) {
	profile := &role.Entry
	volume, mount, err := buildKthenaModelStorage(req)
	if err != nil {
		return nil, err
	}
	container, err := engines.VLLMContainer(role, kthenaConfiguredPort(req), ModelMountPath, req.ServedModel, mount)
	if err != nil {
		return nil, err
	}
	spec := map[string]any{
		"schedulerName":                SchedulerName,
		"containers":                   []any{container},
		"automountServiceAccountToken": false,
		"volumes": []any{volume, map[string]any{
			"name": "dshm", "emptyDir": map[string]any{"medium": "Memory", "sizeLimit": profile.Memory},
		}},
	}
	applyServingScheduling(spec, req, profile, token)
	runtimeConfig, _ := json.Marshal(map[string]any{
		"execution":        role.Execution,
		"tensorParallel":   role.TensorParallel,
		"pipelineParallel": role.PipelineParallel,
		"gpuModel":         profile.GPUModel,
	})
	return map[string]any{
		"metadata": map[string]any{
			"labels": map[string]any{
				PodDeploymentLabel: labels[PodDeploymentLabel],
				ManagedByLabel:     ManagedByValue,
				UserIDLabel:        labels[UserIDLabel],
				AccountIDLabel:     labels[AccountIDLabel],
			},
			"annotations": map[string]any{
				RoleConfigAnnotation:              string(runtimeConfig),
				scheduling.QueueNameAnnotationKey: token.Queue,
			},
		},
		"spec": spec,
	}, nil
}

func applyServingScheduling(
	spec map[string]any,
	req *serving.DeploymentSpec,
	profile *serving.PodProfile,
	token *Placement,
) {
	affinity := buildWorkerAffinity(profile.Selectors)
	if affinity != nil {
		spec["affinity"] = affinity
	}
	tolerations := append([]corev1.Toleration{}, profile.Tolerations...)
	if token.AccountID != model.DefaultAccountID && token.AccountName != "" {
		tolerations = append(
			tolerations,
			corev1.Toleration{
				Key:      "crater.raids.io/account",
				Operator: corev1.TolerationOpEqual,
				Value:    token.AccountName,
				Effect:   corev1.TaintEffectNoSchedule,
			},
		)
	}
	tmp, _ := runtime.DefaultUnstructuredConverter.ToUnstructured(&corev1.PodSpec{Tolerations: tolerations})
	if value, ok := tmp["tolerations"]; ok {
		spec["tolerations"] = value
	}
	if secret := token.PullSecret; secret != "" {
		spec["imagePullSecrets"] = []any{map[string]any{"name": secret}}
	}
	if req.BillingGate {
		spec["schedulingGates"] = []any{map[string]any{"name": BillingGate}}
	}
}
