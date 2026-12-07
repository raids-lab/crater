package vcjob

import (
	"fmt"

	"github.com/gin-gonic/gin"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
	bus "volcano.sh/apis/pkg/apis/bus/v1alpha1"

	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/utils"
	"github.com/raids-lab/crater/pkg/vcqueue"
)

// //nolint:gocyclo // Job assembly coordinates validation, queues, and task generation in one request flow.
// CreatePytorchJob godoc
//
// @Summary Create a PyTorch job
// @Description SYS_ADMIN is disabled by default. sysAdminEnabled requires current administrator authorization.
// @Tags VolcanoJob
// @Accept json
// @Produce json
// @Security Bearer
// @Param job body CreateTensorflowReq true "Job creation request"
// @Success 200 {object} resputil.Response[any] "Success"
// @Failure 400 {object} resputil.Response[any] "Invalid request"
// @Failure 403 {object} resputil.Response[any] "SYS_ADMIN is not authorized"
// @Failure 500 {object} resputil.Response[any] "Service error"
// @Router /v1/vcjobs/pytorch [post]
func (mgr *VolcanojobMgr) CreatePytorchJob(c *gin.Context) {
	token := util.GetToken(c)

	var req CreateTensorflowReq
	if err := bindJobSubmission(c, &req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	if err := util.CheckStorageQuota(token.Username, req.VolumeMounts, mgr.kubeClient, mgr.config); err != nil {
		resputil.HandleError(c, err)
		return
	}

	if !mgr.preCheckCreateJob(c, token, false) {
		return
	}
	waitingToleranceSeconds, err := mgr.resolveWaitingTolerance(c)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.ServiceError)
		return
	}

	jobResources := utils.CalculateReplicatedResources(
		req.Tasks,
		func(task TaskReq) v1.ResourceList {
			return task.Resource
		},
		func(task TaskReq) int32 {
			return task.Replicas
		},
	)

	if err := vcqueue.EnsureAccountQueueExists(c, mgr.client, token, token.AccountID); err != nil {
		resputil.Error(c, fmt.Sprintf("failed to ensure account queue exists: %v", err), resputil.NotSpecified)
		return
	}
	if err := vcqueue.EnsureUserQueueExists(c, mgr.client, token, token.AccountID, token.UserID); err != nil {
		resputil.Error(c, fmt.Sprintf("failed to ensure user queue exists: %v", err), resputil.NotSpecified)
		return
	}

	// 如果希望接受邮件，则需要确保邮箱已验证
	if !config.GetConfig().UserFieldEnabled("email") {
		req.AlertEnabled = false
	}
	if req.AlertEnabled && !utils.CheckUserEmail(c, token.UserID) {
		resputil.Error(c, "Email not verified", resputil.UserEmailNotVerified)
		return
	}

	// Generate job name with type prefix (RFC 1035 compliant)
	jobName, err := jobSubmissionName(c, token, "pyt")
	if err != nil {
		handleJobSubmissionError(c, err)
		return
	}
	// baseURL for ingress paths (without type prefix)
	baseURL := jobName[4:] // Remove "pyt-" prefix

	// 1. Volume Mounts
	volumes, volumeMounts, err := GenerateVolumeMounts(c, req.VolumeMounts, token)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	// 2. Node Affinity and Tolerations
	baseAffinity := GenerateNodeAffinity(req.Selectors, jobResources)
	baseTolerations := util.AccountTolerations(token)
	envs := GenerateEnvs(c, token, jobName, req.Envs)

	// 3. Labels and Annotations
	labels, jobAnnotations, podAnnotations := getLabelAndAnnotations(
		CraterJobTypePytorch,
		token,
		baseURL,
		&req.CreateJobCommon,
		waitingToleranceSeconds,
		c.Request.UserAgent(),
	)

	// 4. Create the task spec
	tasks := make([]batch.TaskSpec, len(req.Tasks))
	minAvailable := int32(0)
	for i := range req.Tasks {
		task := &req.Tasks[i]

		// 4.1. Generate architecture-specific affinity for this task
		taskAffinity := GenerateArchitectureNodeAffinity(task.Image, baseAffinity)

		// 4.2. Generate ports
		ports := make([]v1.ContainerPort, len(task.Ports))
		for j, port := range task.Ports {
			ports[j] = v1.ContainerPort{
				ContainerPort: port.Port,
				Name:          port.Name,
				Protocol:      v1.ProtocolTCP,
			}
		}

		// 4.3. Generate pod spec
		podSpec := generatePodSpecForParallelJob(
			task,
			taskAffinity,
			baseTolerations,
			volumes,
			volumeMounts,
			envs,
			ports,
			req.CpuPinningEnabled,
		)

		// 4.4. Create task spec
		taskSpec := batch.TaskSpec{
			Name:     task.Name,
			Replicas: task.Replicas,
			Template: v1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels:      labels,
					Annotations: podAnnotations,
				},
				Spec: podSpec,
			},
		}

		switch task.Name {
		case "master":
			taskSpec.Policies = []batch.LifecyclePolicy{
				{
					Action: bus.CompleteJobAction,
					Event:  bus.TaskCompletedEvent,
				},
				{
					Action: bus.TerminateJobAction,
					Event:  bus.PodFailedEvent,
				},
			}
		case "worker":
			taskSpec.Template.Spec.RestartPolicy = v1.RestartPolicyOnFailure
		}

		minAvailable += task.Replicas
		tasks[i] = taskSpec
	}

	queueName := vcqueue.ResolveJobQueueName(token)
	// 5. Create volcano job
	job := batch.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:        jobName,
			Namespace:   config.GetConfig().Namespaces.Job,
			Labels:      labels,
			Annotations: jobAnnotations,
		},
		Spec: batch.JobSpec{
			TTLSecondsAfterFinished: ptr.To(utils.SevenDaySeconds),
			MinAvailable:            minAvailable,
			SchedulerName:           VolcanoSchedulerName,
			Plugins: map[string][]string{
				"pytorch": {"--master=master", "--worker=worker", "--port=23456"},
			},
			Policies: []batch.LifecyclePolicy{
				{
					Action: bus.RestartJobAction,
					Event:  bus.PodEvictedEvent,
				},
			},
			Queue: queueName,
			Tasks: tasks,
		},
	}

	if err = mgr.submitJob(c, token, &job, req.SysAdminEnabled); err != nil {
		handleJobSubmissionError(c, err)
		return
	}

	resputil.Success(c, job)
}
