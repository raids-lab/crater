package inference

import (
	"context"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/vcqueue"
)

// Kthena submits to the same Volcano queues as training jobs. Inspect existing
// queues from the API reader and only call the shared provisioner for missing queues.
func (mgr *Service) prepareKthenaScheduling(ctx context.Context, token util.JWTMessage, preview bool) error {
	queueName := strings.TrimSpace(vcqueue.ResolveJobQueueName(token))
	if token.UserID == 0 || token.AccountID == 0 || queueName == "" {
		return bizerr.BadRequest.ParameterError.New("current user and account queue are required")
	}
	if err := mgr.client.List(ctx, &scheduling.PodGroupList{}, client.InNamespace(mgr.namespace), client.Limit(1)); err != nil {
		return err
	}
	if token.AccountID == model.DefaultAccountID {
		_, err := mgr.checkServingQueue(ctx, queueName, "", false)
		return err
	}
	parent := vcqueue.GetAccountLogicQueueName(token.AccountID)
	queues := []struct {
		name, parent string
		provision    func() error
	}{
		{parent, "", func() error { return vcqueue.EnsureAccountQueueExists(ctx, mgr.client, token, token.AccountID) }},
		{queueName, parent, func() error {
			return vcqueue.EnsureUserQueueExists(ctx, mgr.client, token, token.AccountID, token.UserID)
		}},
	}
	var missing []int
	for i, queue := range queues {
		exists, err := mgr.checkServingQueue(ctx, queue.name, queue.parent, true)
		if err != nil {
			return err
		}
		if !exists && !preview {
			missing = append(missing, i)
		}
	}
	for _, i := range missing {
		queue := queues[i]
		if err := queue.provision(); err != nil {
			return bizerr.Internal.K8sServiceError.Wrap(err, "ensure inference Volcano queue failed")
		}
		if _, err := mgr.checkServingQueue(ctx, queue.name, queue.parent, false); err != nil {
			return err
		}
	}
	return nil
}

func (mgr *Service) checkServingQueue(ctx context.Context, name, parent string, allowMissing bool) (bool, error) {
	queue, err := vcqueue.GetQueue(ctx, mgr.reader(), name)
	if apierrors.IsNotFound(err) && allowMissing {
		return false, nil
	}
	if err != nil {
		return false, bizerr.Internal.K8sServiceError.Wrap(err, "inference Volcano queue is unavailable")
	}
	if strings.EqualFold(string(queue.Status.State), "Closed") || strings.EqualFold(string(queue.Status.State), "Closing") {
		return false, bizerr.Conflict.ResourceStatusError.New("inference Volcano queue is closed")
	}
	if parent != "" && queue.Spec.Parent != parent {
		return false, bizerr.Conflict.ResourceStatusError.New("inference user queue does not belong to the current account")
	}
	return true, nil
}
