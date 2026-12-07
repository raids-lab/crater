package inference

import (
	"context"
	"strconv"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/utils"
	"github.com/raids-lab/crater/pkg/vcqueue"
)

func (s *Service) prepareSubmission(ctx context.Context, token util.JWTMessage) error {
	if err := service.CheckWorkloadSubmission(ctx, s.db, s.admissionBans, s.billing, s.quota, token.UserID, token.AccountID); err != nil {
		return err
	}
	return s.prepareKthenaScheduling(ctx, token, false)
}

func (s *Service) validateServingQuota(ctx context.Context, obj *unstructured.Unstructured, token util.JWTMessage) error {
	if s.quota == nil {
		return nil
	}
	deployment, err := kthena.ReadDeployment(obj)
	if err != nil {
		return err
	}
	request, err := s.quota.CheckRequestedResourceLimit(ctx, token.UserID, token.AccountID,
		vcqueue.ResolveJobQueueName(token), utils.ToStringMap(deployment.TotalResources()))
	if err == nil && request.Exceeded {
		return bizerr.BadRequest.ParameterError.New("deployment total resources exceed the user queue quota")
	}
	return err
}

func queuedServingReplicaCount(serving *unstructured.Unstructured) int64 {
	count, _ := strconv.ParseInt(serving.GetAnnotations()[kthena.QueuedReplicasAnnotation], 10, 64)
	return count
}
