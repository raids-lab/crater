package cleaner

import (
	"context"

	"k8s.io/klog/v2"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/pkg/alert"
)

// CleanupIssue describes a skipped or failed action.
type CleanupIssue struct {
	Job    string `json:"job,omitempty"`
	Stage  string `json:"stage"`
	Reason string `json:"reason"`
}

// CleanupResult contains confirmed effects, including those completed before a cancellation.
type CleanupResult struct {
	Deleted  []string       `json:"deleted"`
	Reminded []string       `json:"reminded"`
	Skipped  []CleanupIssue `json:"skipped,omitempty"`
	Failed   []CleanupIssue `json:"failed,omitempty"`
}

func (r *CleanupResult) skip(name, stage, reason string) {
	r.Skipped = append(r.Skipped, CleanupIssue{Job: name, Stage: stage, Reason: reason})
}

func (r *CleanupResult) fail(name, stage, reason string, err error) {
	klog.ErrorS(err, "Cleanup action failed", "job", name, "stage", stage, "reason", reason)
	r.Failed = append(r.Failed, CleanupIssue{Job: name, Stage: stage, Reason: reason})
}

func (r *CleanupResult) deletion(ctx context.Context, name string, deleted bool, skipped string, err error) {
	if deleted {
		r.Deleted = append(r.Deleted, name)
	}
	if skipped != "" {
		r.skip(name, "delete", skipped)
	}
	if err != nil {
		reason := "delete_failed"
		if ctx.Err() != nil {
			reason = "canceled_during_action"
		}
		r.fail(name, "delete", reason, err)
	}
}

func (r *CleanupResult) deleteRunningJob(
	ctx context.Context, clients *Clients, job *model.Job, check jobDeleteCheck,
	notify func(alert.AlertInterface, context.Context, string) (alert.DeliveryStatus, error),
) {
	deleted, skipped, err := deleteCurrentJob(ctx, clients, job, batch.Running, check)
	r.deletion(ctx, job.JobName, deleted, skipped, err)
	if deleted && job.AlertEnabled && ctx.Err() == nil {
		status, err := notify(clients.notifications(), ctx, job.JobName)
		r.notification(job.JobName, "deletion_notice", status, err)
	}
}

func (r *CleanupResult) notification(name, stage string, status alert.DeliveryStatus, err error) {
	switch status {
	case alert.DeliverySent:
		if stage == "remind" {
			r.Reminded = append(r.Reminded, name)
		}
	case alert.DeliveryDeduplicated, alert.DeliveryNoEmail:
		r.skip(name, stage, string(status))
	}
	if err != nil {
		reason := "notification_failed"
		if status == alert.DeliverySent {
			reason = "notification_record_failed"
		}
		r.fail(name, stage, reason, err)
	}
}
