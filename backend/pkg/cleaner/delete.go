package cleaner

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/utils"
)

const (
	skipJobLocked  = "job_locked"
	skipJobChanged = "job_changed"
)

type jobDeleteCheck func(context.Context, *batch.Job) (string, error)

// deleteCurrentJob serializes the last eligibility check and Kubernetes delete with job locking.
// The caller can require additional evidence tied to the current Volcano Job UID.
func deleteCurrentJob(
	ctx context.Context, clients *Clients, candidate *model.Job, phase batch.JobPhase, check jobDeleteCheck,
) (deleted bool, skipped string, err error) {
	err = query.Q.TransactionWithContext(ctx, func(tx *query.Query) error {
		var operationErr error
		skipped, operationErr = checkJobLockAndPhase(ctx, tx, candidate, phase)
		if operationErr != nil || skipped != "" {
			return operationErr
		}
		deleted, skipped, operationErr = deleteVolcanoJob(ctx, clients, candidate.JobName, phase, check)
		return operationErr
	})
	return deleted, skipped, err
}

func checkJobLockAndPhase(
	ctx context.Context, tx *query.Query, candidate *model.Job, phase batch.JobPhase,
) (string, error) {
	jobs := tx.Job
	current, err := jobs.WithContext(ctx).Select(jobs.Status, jobs.LockedTimestamp).
		Where(jobs.ID.Eq(candidate.ID), jobs.JobName.Eq(candidate.JobName)).
		Clauses(clause.Locking{Strength: "UPDATE"}).Take()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return skipJobChanged, nil
	}
	if err != nil {
		return "", fmt.Errorf("read latest job state: %w", err)
	}
	if current.LockedTimestamp.After(utils.GetLocalTime()) {
		return skipJobLocked, nil
	}
	if current.Status != phase {
		return skipJobChanged, nil
	}
	return "", nil
}

func deleteVolcanoJob(
	ctx context.Context, clients *Clients, name string, phase batch.JobPhase, check jobDeleteCheck,
) (deleted bool, skipped string, err error) {
	job := &batch.Job{}
	key := client.ObjectKey{Name: name, Namespace: config.GetConfig().Namespaces.Job}
	if err := clients.Client.Get(ctx, key, job); err != nil {
		if apierrors.IsNotFound(err) {
			return false, skipJobChanged, nil
		}
		return false, "", fmt.Errorf("read Volcano Job: %w", err)
	}
	if job.UID == "" || job.ResourceVersion == "" || !job.DeletionTimestamp.IsZero() || job.Status.State.Phase != phase {
		return false, skipJobChanged, nil
	}
	if check != nil {
		if reason, err := check(ctx, job); err != nil || reason != "" {
			return false, reason, err
		}
	}
	// UID protects a replacement of the same name. ResourceVersion also protects a state change after Get.
	if err := clients.Client.Delete(ctx, job, client.Preconditions{UID: &job.UID, ResourceVersion: &job.ResourceVersion}); err != nil {
		if apierrors.IsNotFound(err) || apierrors.IsConflict(err) {
			return false, skipJobChanged, nil
		}
		return false, "", fmt.Errorf("delete Volcano Job: %w", err)
	}
	return true, "", nil
}
