package cleaner

import (
	"context"
	"encoding/json"
	"fmt"

	"gorm.io/datatypes"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/pkg/alert"
	"github.com/raids-lab/crater/pkg/monitor"
)

const (
	VCJOBAPIVERSION = "batch.volcano.sh/v1alpha1"
	VCJOBKIND       = "Job"
	AIJOBAPIVERSION = "aisystem.github.com/v1alpha1"
	AIJOBKIND       = "AIJob"
)

const (
	CLEAN_LONG_TIME_RUNNING_JOB = "clean-long-time-job"
	CLEAN_LOW_GPU_USAGE_JOB     = "clean-low-gpu-util-job"
	CLEAN_WAITING_JUPYTER_JOB   = "clean-waiting-jupyter"
	CLEAN_WAITING_CUSTOM_JOB    = "clean-waiting-custom"
)

// Clients 包含清理任务所需的所有客户端
type Clients struct {
	Client     client.Client
	KubeClient kubernetes.Interface
	PromClient monitor.PrometheusInterface
	Alerts     alert.AlertInterface
}

func (c *Clients) notifications() alert.AlertInterface {
	if c.Alerts != nil {
		return c.Alerts
	}
	return alert.GetAlertMgr()
}

// CleanupFunc runs a validated cleanup policy.
type CleanupFunc func(context.Context) (CleanupResult, error)

// GetCleanerFunc decodes the effective configuration for this run.
func GetCleanerFunc(jobName string, clients *Clients, jobConfig datatypes.JSON, paused bool) (CleanupFunc, error) {
	switch jobName {
	case CLEAN_LONG_TIME_RUNNING_JOB:
		var req CleanLongTimeRunningJobsRequest
		if err := json.Unmarshal(jobConfig, &req); err != nil {
			return nil, err
		}
		if _, _, err := req.timeouts(); err != nil {
			return nil, err
		}
		return func(ctx context.Context) (CleanupResult, error) {
			return CleanLongTimeRunningJobs(ctx, clients, req, paused)
		}, nil

	case CLEAN_LOW_GPU_USAGE_JOB:
		req := &CleanLowGPUUsageRequest{}
		if err := json.Unmarshal(jobConfig, req); err != nil {
			return nil, err
		}
		if err := req.validate(); err != nil {
			return nil, err
		}
		return func(ctx context.Context) (CleanupResult, error) {
			return CleanLowGPUUsageJobs(ctx, clients, req, paused)
		}, nil

	case CLEAN_WAITING_JUPYTER_JOB, CLEAN_WAITING_CUSTOM_JOB:
		jobType := model.JobTypeJupyter
		if jobName == CLEAN_WAITING_CUSTOM_JOB {
			jobType = model.JobTypeCustom
		}
		var req CancelWaitingJobsRequest
		if err := json.Unmarshal(jobConfig, &req); err != nil {
			return nil, err
		}
		if err := req.validate(jobType); err != nil {
			return nil, err
		}
		return func(ctx context.Context) (CleanupResult, error) {
			return CleanWaitingJobs(ctx, clients, req, jobType)
		}, nil
	default:
		return nil, fmt.Errorf("unsupported cleaner job name: %s", jobName)
	}
}
