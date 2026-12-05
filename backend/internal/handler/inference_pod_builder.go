package handler

import (
	"encoding/json"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/vcqueue"
)

const (
	servingProbePeriod     int64 = 10
	servingProbeTimeout    int64 = 5
	servingStartupFailures int64 = 180
)

func buildServingPod(req *CreateKthenaReq, token util.JWTMessage, labels map[string]string) (map[string]any, error) {
	role := &req.Roles[0]
	profile := &role.Entry
	volume, mount, err := buildKthenaModelStorage(req)
	if err != nil {
		return nil, err
	}
	resources := map[string]any{}
	for k, v := range profile.Requests() {
		resources[string(k)] = v.String()
	}
	port := kthenaConfiguredPort(req)
	health := map[string]any{"path": "/health", "port": port}
	container := map[string]any{
		"name":  kthena.EngineContainer,
		"image": profile.Image,
		"command": []any{
			"python3", "-m", "vllm.entrypoints.openai.api_server",
			"--model", servingModelMountPath, "--host", "0.0.0.0", "--port", strconv.FormatInt(port, 10),
			"--served-model-name", req.ServedModel, "--tensor-parallel-size", strconv.FormatInt(role.TensorParallel, 10),
		},
		"resources":      map[string]any{"requests": resources, "limits": resources},
		"volumeMounts":   []any{mount, map[string]any{"name": "dshm", "mountPath": "/dev/shm"}},
		"ports":          []any{map[string]any{"name": "http", "containerPort": port}},
		"readinessProbe": map[string]any{"httpGet": health, "periodSeconds": servingProbePeriod, "timeoutSeconds": servingProbeTimeout},
		"startupProbe": map[string]any{
			"httpGet": health, "periodSeconds": servingProbePeriod, "timeoutSeconds": servingProbeTimeout,
			"failureThreshold": servingStartupFailures,
		},
	}
	spec := map[string]any{
		"schedulerName":                kthenaSchedulerName,
		"containers":                   []any{container},
		"automountServiceAccountToken": false,
		"volumes": []any{volume, map[string]any{
			"name": "dshm", "emptyDir": map[string]any{"medium": "Memory", "sizeLimit": profile.Memory},
		}},
	}
	applyServingScheduling(spec, req, profile, token)
	runtimeConfig, _ := json.Marshal(map[string]any{
		"execution":        kthena.ExecutionSingle,
		"tensorParallel":   role.TensorParallel,
		"pipelineParallel": int64(1),
		"gpuModel":         profile.GPUModel,
	})
	return map[string]any{
		"metadata": map[string]any{
			"labels": map[string]any{
				kthena.PodDeploymentLabel:      labels[kthena.PodDeploymentLabel],
				kthena.ManagedByLabel:          kthena.ManagedByValue,
				inferenceServiceLabelUserID:    labels[inferenceServiceLabelUserID],
				inferenceServiceLabelAccountID: labels[inferenceServiceLabelAccountID],
			},
			"annotations": map[string]any{
				kthena.RoleConfigAnnotation:       string(runtimeConfig),
				scheduling.QueueNameAnnotationKey: vcqueue.ResolveJobQueueName(token),
			},
		},
		"spec": spec,
	}, nil
}

func applyServingScheduling(
	spec map[string]any,
	req *CreateKthenaReq,
	profile *kthena.PodProfile,
	token util.JWTMessage,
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
	if secret := config.GetConfig().Secrets.ImagePullSecretName; secret != "" {
		spec["imagePullSecrets"] = []any{map[string]any{"name": secret}}
	}
	if req.BillingGate {
		spec["schedulingGates"] = []any{map[string]any{"name": servingBillingGate}}
	}
}
