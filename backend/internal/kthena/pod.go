package kthena

import (
	"encoding/json"
	"path"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
)

const ModelMountPath = "/model-cache"

func buildServingPod(req *CreateSpec, owner *Placement, labels map[string]string) (map[string]any, error) {
	requests, parallel, err := req.requests()
	if err != nil {
		return nil, bizerr.BadRequest.ParameterError.Wrap(err, "unsupported inference profile")
	}
	if req.ModelPVC == "" || path.Clean(req.ModelSubPath) != req.ModelSubPath ||
		path.IsAbs(req.ModelSubPath) || strings.HasPrefix(req.ModelSubPath, "..") || req.ModelSubPath == "." {
		return nil, bizerr.BadRequest.ParameterError.New("authorized model storage is required")
	}
	health := &corev1.HTTPGetAction{Path: "/health", Port: intstr.FromInt32(EnginePort)}
	probe := corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: health}, PeriodSeconds: 10, TimeoutSeconds: 5}
	startup := probe
	startup.FailureThreshold = 180
	memory := requests[corev1.ResourceMemory]
	engine := corev1.Container{
		Name: EngineContainer, Image: req.Image,
		Command: []string{"python3", "-m", "vllm.entrypoints.openai.api_server",
			"--model", ModelMountPath, "--host", "0.0.0.0", "--port", strconv.FormatInt(EnginePort, 10),
			"--served-model-name", req.ServedModel, "--tensor-parallel-size", strconv.FormatInt(parallel, 10)},
		Ports:          []corev1.ContainerPort{{Name: "http", ContainerPort: EnginePort}},
		Resources:      corev1.ResourceRequirements{Requests: requests, Limits: requests},
		ReadinessProbe: &probe, StartupProbe: &startup,
		VolumeMounts: []corev1.VolumeMount{
			{Name: "model-cache", MountPath: ModelMountPath, SubPath: req.ModelSubPath, ReadOnly: true},
			{Name: "dshm", MountPath: "/dev/shm"},
		},
	}
	spec := corev1.PodSpec{
		SchedulerName: SchedulerName, AutomountServiceAccountToken: ptr.To(false),
		Containers: []corev1.Container{engine}, Tolerations: append([]corev1.Toleration(nil), req.Tolerations...),
		Volumes: []corev1.Volume{
			{Name: "model-cache", VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: req.ModelPVC, ReadOnly: true},
			}},
			{Name: "dshm", VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{Medium: corev1.StorageMediumMemory, SizeLimit: &memory},
			}},
		},
	}
	if len(req.Selectors) > 0 {
		spec.Affinity = &corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{
			RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
				NodeSelectorTerms: []corev1.NodeSelectorTerm{{MatchExpressions: req.Selectors}},
			},
		}}
	}
	if owner.AccountID != model.DefaultAccountID && owner.AccountName != "" {
		spec.Tolerations = append(spec.Tolerations, corev1.Toleration{
			Key: "crater.raids.io/account", Operator: corev1.TolerationOpEqual,
			Value: owner.AccountName, Effect: corev1.TaintEffectNoSchedule,
		})
	}
	if owner.PullSecret != "" {
		spec.ImagePullSecrets = []corev1.LocalObjectReference{{Name: owner.PullSecret}}
	}
	if req.BillingGate {
		spec.SchedulingGates = []corev1.PodSchedulingGate{{Name: BillingGate}}
	}
	runtimeConfig, err := json.Marshal(map[string]any{"tensorParallel": parallel, "gpuModel": req.GPUModel})
	if err != nil {
		return nil, err
	}
	template, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{
			Labels: map[string]string{
				PodDeploymentLabel: labels[PodDeploymentLabel], ManagedByLabel: ManagedByValue,
				UserIDLabel: labels[UserIDLabel], AccountIDLabel: labels[AccountIDLabel],
			},
			Annotations: map[string]string{
				RoleConfigAnnotation: string(runtimeConfig), scheduling.QueueNameAnnotationKey: owner.Queue,
			},
		},
		Spec: spec,
	})
	if err != nil {
		return nil, err
	}
	// Kthena narrows template metadata to labels and annotations.
	unstructured.RemoveNestedField(template, "metadata", "creationTimestamp")
	return template, nil
}
