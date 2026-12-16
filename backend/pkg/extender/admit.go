package extender

import (
	"context"
	"errors"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/internal/service/workloadlock"
	"github.com/raids-lab/crater/pkg/crclient"
	"github.com/raids-lab/crater/pkg/utils"
)

func (s *Server) admit(ctx context.Context, view *jobView) error {
	var account model.Account
	db := query.Q.DB()
	if db == nil {
		return errors.New("account lookup unavailable")
	}
	if err := db.WithContext(ctx).Where("name = ?", view.account).First(&account).Error; err != nil {
		return err
	}
	return workloadlock.With(ctx, account.ID, view.userID, func() error {
		if err := workloadlock.Member(ctx, account.ID, view.userID); err != nil {
			return err
		}
		store := s.store
		store.Namespace = view.namespace
		var job batch.Job
		if err := store.Reader.Get(ctx, client.ObjectKey{Namespace: view.namespace, Name: view.name}, &job); err != nil {
			return err
		}
		fresh := newJobView(&job, nil)
		if fresh.uid != view.uid || fresh.queue != view.queue || fresh.userID != view.userID ||
			job.Labels[crclient.LalbeKeyTaskAccount] != account.Name || utils.IsJobPhaseTerminal(fresh.jobPhase) ||
			job.DeletionTimestamp != nil {
			return errors.New("candidate identity or state changed")
		}
		limit, err := s.quotaService.ResolveQueueQuota(ctx, view.userID, account.ID, view.queue)
		if err != nil {
			return err
		}
		usage, err := store.Authoritative(ctx)
		if err != nil {
			return err
		}
		key := workload.JobKey(view.namespace, view.name, view.uid)
		used := usage.Total(view.userID, view.queue, key)
		demand := workload.Max(usage[key].Resources, fresh.resources)
		if service.EvaluateQueueQuota(limit, used, demand).Exceeded {
			return errors.New("joint resource quota exceeded")
		}
		return store.Put(ctx, &workload.Reservation{Key: key, AccountID: account.ID, UserID: view.userID, Queue: view.queue,
			Op: "enqueue", Generation: job.Generation, State: workload.Pending, LeaseUntil: time.Now().Add(workload.Lease),
			Resources: demand})
	})
}
