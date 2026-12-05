package cleaner

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/pkg/alert"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/utils"
)

type CleanLowGPUUsageRequest struct {
	TimeRange int `json:"timeRange" form:"timeRange" binding:"required"`
	WaitTime  int `json:"waitTime" form:"waitTime"`
	Util      int `json:"util" form:"util"`
}

func (req *CleanLowGPUUsageRequest) validate() error {
	if req == nil {
		return errors.New("invalid request")
	}
	if req.TimeRange <= 0 || req.WaitTime <= 0 {
		return errors.New("timeRange and waitTime must be greater than 0")
	}
	if int64(req.TimeRange) > math.MaxInt64/int64(time.Minute)-int64(req.WaitTime) {
		return errors.New("timeRange and waitTime are too large")
	}
	if req.Util < 0 || req.Util > 100 {
		return errors.New("util must be between 0 and 100")
	}
	return nil
}

func CleanLowGPUUsageJobs(c context.Context, clients *Clients, req *CleanLowGPUUsageRequest) (map[string][]string, error) {
	if err := req.validate(); err != nil {
		return nil, err
	}
	deletionJobs, remindJobs, normalJobs, err := classifyLowGPUUsageJobs(c, clients, req)
	if err != nil {
		return nil, err
	}

	deleted, reminded := []string{}, []string{}
	for _, job := range deletionJobs {
		if err := freeLowGPUUsageVCjob(c, clients, job); err != nil {
			klog.Errorf("Failed to delete job %s: %v", job.JobName, err)
			continue
		}
		deleted = append(deleted, job.JobName)
	}

	deleteTime := utils.GetLocalTime().Add(time.Duration(req.WaitTime) * time.Minute)
	for _, job := range remindJobs {
		if !job.AlertEnabled {
			continue
		}
		if err := remindLowGPUUsageVCjob(c, job, deleteTime); err != nil {
			klog.Errorf("Failed to remind job %s: %v", job.JobName, err)
			continue
		}
		reminded = append(reminded, job.JobName)
	}

	if len(normalJobs) > 0 {
		alertDB := query.Alert
		if _, err := alertDB.WithContext(c).Where(
			alertDB.JobName.In(normalJobs...),
			alertDB.AlertType.Eq(model.LowGPUJobRemindedAlert.String()),
			alertDB.AllowRepeat.Is(false),
		).Update(alertDB.AllowRepeat, true); err != nil {
			klog.Errorf("Failed to allow repeat low GPU alerts: %v", err)
		}
	}

	if err := c.Err(); err != nil {
		return nil, err
	}
	return map[string][]string{"reminded": reminded, cleanupDeletedKey: deleted}, nil
}

func freeLowGPUUsageVCjob(c context.Context, clients *Clients, job *model.Job) error {
	err := deleteVCjobInCluster(c, clients, job)
	if err != nil {
		return err
	}

	if !job.AlertEnabled {
		// 不需要发送邮件
		return nil
	}

	// 发送邮件
	alertMgr := alert.GetAlertMgr()
	if err := alertMgr.DeleteJob(c, job.JobName, nil); err != nil {
		klog.Errorf("Send Alarm Email failed for job %s", job.JobName)
	}

	return nil
}

func remindLowGPUUsageVCjob(c context.Context, job *model.Job, deleteTime time.Time) error {
	// 发送邮件
	alertMgr := alert.GetAlertMgr()
	if err := alertMgr.RemindLowUsageJob(c, job.JobName, deleteTime, nil); err != nil {
		klog.Errorf("Send Alarm Email failed for job %s", job.JobName)
		return err
	}

	return nil
}

func deleteVCjobInCluster(c context.Context, clients *Clients, job *model.Job) error {
	vcjob := &batch.Job{}
	namespace := config.GetConfig().Namespaces.Job
	if err := clients.Client.Get(c, client.ObjectKey{Name: job.JobName, Namespace: namespace}, vcjob); err != nil {
		return err
	}

	if err := clients.Client.Delete(c, vcjob); err != nil {
		return err
	}
	return nil
}

func classifyLowGPUUsageJobs(
	c context.Context, clients *Clients, req *CleanLowGPUUsageRequest,
) (deletionJobs, remindJobs []*model.Job, normalJobs []string, err error) {
	namespace := config.GetConfig().Namespaces.Job
	at := time.Now()
	deletePods, err := clients.PromClient.QueryLowGPUUsagePods(c, namespace, req.TimeRange+req.WaitTime, req.Util, at)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("query GPU utilization for cleanup: %w", err)
	}
	remindPods, err := clients.PromClient.QueryLowGPUUsagePods(c, namespace, req.TimeRange, req.Util, at)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("query GPU utilization for reminders: %w", err)
	}

	deleteNames, remindNames, err := lowGPUUsageJobNames(c, clients, namespace, deletePods, remindPods)
	if err != nil {
		return nil, nil, nil, err
	}

	jobDB := query.Job
	runningJobs, err := jobDB.WithContext(c).Where(jobDB.Status.Eq(string(batch.Running))).Find()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("list running jobs: %w", err)
	}

	now := utils.GetLocalTime()
	for _, job := range runningJobs {
		_, shouldDelete := deleteNames[job.JobName]
		_, shouldRemind := remindNames[job.JobName]
		switch {
		case job.LockedTimestamp.After(now):
			normalJobs = append(normalJobs, job.JobName)
		case shouldDelete:
			deletionJobs = append(deletionJobs, job)
		case shouldRemind:
			remindJobs = append(remindJobs, job)
		default:
			normalJobs = append(normalJobs, job.JobName)
		}
	}
	return deletionJobs, remindJobs, normalJobs, nil
}

func lowGPUUsageJobNames(
	ctx context.Context, clients *Clients, namespace string, deletePods, remindPods map[string]struct{},
) (deletionJobs, reminderJobs map[string]struct{}, err error) {
	if len(deletePods)+len(remindPods) == 0 {
		return nil, nil, nil
	}
	pods, err := clients.KubeClient.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("list GPU job pods: %w", err)
	}
	deletionJobs, reminderJobs = make(map[string]struct{}), make(map[string]struct{})
	for i := range pods.Items {
		pod := &pods.Items[i]
		owner := metav1.GetControllerOfNoCopy(pod)
		if owner == nil || owner.Kind != VCJOBKIND || owner.APIVersion != VCJOBAPIVERSION {
			continue
		}
		if _, match := deletePods[pod.Name]; match {
			deletionJobs[owner.Name] = struct{}{}
		}
		if _, match := remindPods[pod.Name]; match {
			reminderJobs[owner.Name] = struct{}{}
		}
	}
	return deletionJobs, reminderJobs, nil
}

func getJobWhiteList(c context.Context) ([]string, error) {
	var cleanList []string
	jobDB := query.Job
	curTime := utils.GetLocalTime()

	data, err := jobDB.WithContext(c).Where(jobDB.LockedTimestamp.Gt(curTime)).Find()

	if err != nil {
		return nil, err
	}
	for _, item := range data {
		cleanList = append(cleanList, item.JobName)
	}
	return cleanList, nil
}
