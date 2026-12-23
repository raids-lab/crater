package vcjob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/datatypes"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/reclaim"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/crclient"
	"github.com/raids-lab/crater/pkg/utils"
	"github.com/raids-lab/crater/pkg/vcqueue"
)

type ForwardType uint

const (
	_ ForwardType = iota
	IngressType
	NodePortType
)

type Forward struct {
	Type ForwardType `json:"type"`
	Name string      `json:"name"`
	Port int32       `json:"port"`
}

const (
	annotationKeyTaskName     = "crater.raids.io/task-name"
	annotationKeyTaskTemplate = "crater.raids.io/task-template"
	annotationKeyAlertEnabled = "crater.raids.io/alert-enabled"
	AnnotationKeyUserID       = "crater.raids.io/user-id"
	annotationKeyForwards     = "crater.raids.io/forwards"
	// AnnotationKeyMountedDatasetIDs stores mounted dataset IDs as JSON array on job annotations.
	AnnotationKeyMountedDatasetIDs = "crater.raids.io/mounted-dataset-ids"
	// AnnotationKeyClientInfo stores display-only client metadata inferred from User-Agent.
	AnnotationKeyClientInfo        = "crater.raids.io/client-info"
	AnnotationKeyAgentJobCompleted = "crater.raids-lab.github.io/agent-job-completed"

	jobTypeJupyter            = "jupyter"
	jobTypeWebIDE             = "webide"
	jupyterPort               = 8888
	activationRollbackTimeout = 5 * time.Second
)

// MatchesUserQueue uses the same user annotation and queue assignment as job creation.
func MatchesUserQueue(job *batch.Job, userID, accountID uint) bool {
	token := util.JWTMessage{UserID: userID, AccountID: accountID, AccountName: vcqueue.PublicQueueName}
	return job.Annotations[AnnotationKeyUserID] == strconv.FormatUint(uint64(userID), 10) &&
		job.Spec.Queue == vcqueue.ResolveJobQueueName(token)
}

// ApplyClientInfoAnnotations records the UA-derived metadata on the Volcano Job.
func ApplyClientInfoAnnotations(annotations map[string]string, info util.ClientInfo) {
	if annotations == nil {
		return
	}
	data, err := json.Marshal(util.NormalizeClientInfo(info))
	if err != nil {
		return
	}
	annotations[AnnotationKeyClientInfo] = string(data)
}

// ResolveClientInfo reads and validates the client metadata annotation.
func ResolveClientInfo(annotations map[string]string) datatypes.JSON {
	raw := strings.TrimSpace(annotations[AnnotationKeyClientInfo])
	if raw == "" {
		return nil
	}
	var info util.ClientInfo
	if err := json.Unmarshal([]byte(raw), &info); err != nil {
		return nil
	}
	data, err := json.Marshal(util.NormalizeClientInfo(info))
	if err != nil {
		return nil
	}
	return data
}

// ApplyClientInfoToRecord copies the job's client metadata onto a database
// record. It is used by both the create and update reconciliation paths.
func ApplyClientInfoToRecord(record *model.Job, job *batch.Job) {
	if record == nil {
		return
	}
	if job == nil {
		record.ClientInfo = nil
		return
	}
	record.ClientInfo = ResolveClientInfo(job.Annotations)
}

func CalculateJobResources(job *batch.Job) v1.ResourceList {
	return utils.CalculateReplicatedResources(
		job.Spec.Tasks,
		func(task batch.TaskSpec) v1.ResourceList {
			return utils.CalculateRequsetsByContainers(task.Template.Spec.Containers)
		},
		func(task batch.TaskSpec) int32 {
			return task.Replicas
		},
	)
}

func CreateForwardIngresses(
	ctx context.Context,
	serviceManager crclient.ServiceManagerInterface,
	job *batch.Job,
	forwards []Forward,
	labels map[string]string,
	username string,
) error {
	for _, forward := range forwards {
		port := &v1.ServicePort{
			Name:       forward.Name,
			Port:       forward.Port,
			TargetPort: intstr.FromInt(int(forward.Port)),
			Protocol:   v1.ProtocolTCP,
		}

		_, err := serviceManager.CreateIngress(
			ctx,
			[]metav1.OwnerReference{
				*metav1.NewControllerRef(job, batch.SchemeGroupVersion.WithKind("Job")),
			},
			labels,
			port,
			config.GetConfig().Host,
			username,
		)
		if err != nil {
			return fmt.Errorf("failed to create ingress for %s: %w", forward.Name, err)
		}
	}
	return nil
}

// UncertainActivationError means Volcano might have accepted creation or rollback.
type UncertainActivationError struct{ cause error }

func (e *UncertainActivationError) Error() string { return e.cause.Error() }
func (e *UncertainActivationError) Unwrap() error { return e.cause }

func ActivateJob(
	ctx context.Context,
	cli client.Client,
	serviceManager crclient.ServiceManagerInterface,
	job *batch.Job,
) (err error) {
	use, err := reclaim.BeginVolcanoJob(ctx, job)
	if err != nil {
		return err
	}
	use.BindSubmission(job)
	err = cli.Create(ctx, job)
	use.CompleteSubmission(err)
	if err != nil {
		var status apierrors.APIStatus
		if errors.As(err, &status) && status.Status().Code >= 400 && status.Status().Code < 500 &&
			!apierrors.IsTimeout(err) && !apierrors.IsServerTimeout(err) {
			return err
		}
		return &UncertainActivationError{cause: err}
	}

	accessReady := false
	defer func() {
		if accessReady {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), activationRollbackTimeout)
		defer cancel()
		deleteErr := cli.Delete(cleanupCtx, job, client.Preconditions{UID: &job.UID})
		if deleteErr != nil && !apierrors.IsNotFound(deleteErr) {
			klog.Warningf("roll back job %q after failed activation: %v", job.Name, deleteErr)
			if err != nil {
				err = &UncertainActivationError{cause: err}
			}
		}
	}()

	if err := ensureJobAccessResources(ctx, serviceManager, job); err != nil {
		return err
	}
	accessReady = true
	if err := increaseDatasetMountCount(ctx, job); err != nil {
		klog.Warningf("failed to increase dataset mount count for job %s: %v", job.Name, err)
	}
	return nil
}

func ensureJobAccessResources(
	ctx context.Context,
	serviceManager crclient.ServiceManagerInterface,
	job *batch.Job,
) error {
	jobType := job.Labels[crclient.LabelKeyTaskType]
	username := job.Labels[crclient.LabelKeyTaskUser]
	baseURL := job.Labels[crclient.LabelKeyBaseURL]
	userID, err := strconv.ParseUint(job.Annotations[AnnotationKeyUserID], 10, 64)
	if err != nil {
		return fmt.Errorf("invalid user id annotation: %w", err)
	}

	switch jobType {
	case jobTypeJupyter:
		port := &v1.ServicePort{
			Name:       "notebook",
			Port:       jupyterPort,
			TargetPort: intstr.FromInt(jupyterPort),
			Protocol:   v1.ProtocolTCP,
		}
		if _, err = serviceManager.CreateIngressWithPrefix(
			ctx,
			[]metav1.OwnerReference{
				*metav1.NewControllerRef(job, batch.SchemeGroupVersion.WithKind("Job")),
			},
			job.Labels,
			port,
			config.GetConfig().Host,
			baseURL,
		); err != nil {
			return fmt.Errorf("failed to create jupyter ingress: %w", err)
		}
	case jobTypeWebIDE:
		port := &v1.ServicePort{
			Name:       "webide",
			Port:       jupyterPort,
			TargetPort: intstr.FromInt(jupyterPort),
			Protocol:   v1.ProtocolTCP,
		}
		randomSuffix := fmt.Sprintf("%s-%d", job.Name[len(job.Name)-5:], userID)
		if _, err = serviceManager.CreateNamedIngress(
			ctx,
			[]metav1.OwnerReference{
				*metav1.NewControllerRef(job, batch.SchemeGroupVersion.WithKind("Job")),
			},
			job.Labels,
			port,
			config.GetConfig().Host,
			username,
			randomSuffix,
		); err != nil {
			return fmt.Errorf("failed to create webide ingress: %w", err)
		}
	}

	forwards, err := parseForwards(job.Annotations[annotationKeyForwards])
	if err != nil {
		return err
	}
	if len(forwards) == 0 {
		return nil
	}

	return CreateForwardIngresses(ctx, serviceManager, job, forwards, job.Labels, username)
}

func parseForwards(raw string) ([]Forward, error) {
	if raw == "" {
		return nil, nil
	}

	var forwards []Forward
	if err := json.Unmarshal([]byte(raw), &forwards); err != nil {
		return nil, fmt.Errorf("failed to parse forwards: %w", err)
	}
	return forwards, nil
}
