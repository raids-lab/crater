package handler

import (
	"context"
	"errors"
	"strconv"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/service"
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/internal/util"
)

// Create the workload first so networking owner references contain its actual
// UID. On failure, delete only this new workload; never adopt/overwrite a
// conflicting resource.
func (mgr *KthenaMgr) createNativeKthenaService(
	ctx context.Context, req *CreateKthenaReq, token util.JWTMessage,
) (*unstructured.Unstructured, error) {
	var result *unstructured.Unstructured
	err := service.WithWorkloadAdmission(ctx, token.UserID, token.AccountID, func() error {
		var err error
		result, err = mgr.createNativeKthenaServiceLocked(ctx, req, token)
		return err
	})
	return result, err
}

func (mgr *KthenaMgr) createNativeKthenaServiceLocked(
	ctx context.Context,
	req *CreateKthenaReq,
	token util.JWTMessage,
) (*unstructured.Unstructured, error) {
	hash, err := kthenaRequestHash(req)
	if err != nil {
		return nil, err
	}
	key := client.ObjectKey{Namespace: mgr.namespace, Name: req.Name}
	if existing, err := kthena.GetDeployment(ctx, mgr.client, key); err == nil {
		return mgr.existingServingSubmission(ctx, existing, hash, token)
	} else if !apierrors.IsNotFound(err) {
		return nil, err
	}
	if mgr.configService != nil {
		if err := service.CheckWorkloadSubmission(ctx, mgr.admissionBans, mgr.billing, mgr.quota, token.UserID, token.AccountID); err != nil {
			return nil, err
		}
		if err := mgr.prepareKthenaScheduling(ctx, token); err != nil {
			return nil, err
		}
	}

	req.BillingGate = mgr.billing != nil && mgr.billing.IsFeatureEnabled(ctx)
	serving, err := buildModelServing(req, token, mgr.namespace)
	if err != nil {
		return nil, err
	}
	if mgr.configService != nil {
		cfg, err := mgr.configService.GetSchedulerExtenderConfig(ctx)
		if err != nil {
			return nil, err
		}
		annotations := serving.GetAnnotations()
		annotations[vcjobservice.AnnotationKeyWaitingToleranceSeconds] = strconv.FormatInt(cfg.JobWaitingToleranceSeconds, 10)
		serving.SetAnnotations(annotations)
	}
	annotations := serving.GetAnnotations()
	annotations[kthenaRequestHashAnnotation] = hash
	if err := mgr.validateServingQuota(ctx, serving, token); err != nil {
		return nil, err
	}
	serving.SetAnnotations(annotations)
	if err := mgr.client.Create(ctx, serving); err != nil {
		return nil, err
	}
	for _, obj := range buildKthenaNetworking(serving, req) {
		if err := mgr.client.Create(ctx, obj); err != nil {
			return nil, mgr.rollbackKthenaCreation(ctx, serving, err)
		}
	}

	return serving, nil
}

func (mgr *KthenaMgr) rollbackKthenaCreation(ctx context.Context, serving *unstructured.Unstructured, cause error) error {
	const cleanupTimeout = 10 * time.Second
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	uid := serving.GetUID()
	cleanupErr := mgr.client.Delete(cleanupCtx, serving,
		client.Preconditions{UID: &uid}, client.PropagationPolicy(metav1.DeletePropagationBackground))
	if cleanupErr != nil && !apierrors.IsNotFound(cleanupErr) {
		return errors.Join(cause, bizerr.Internal.K8sServiceError.Wrap(cleanupErr, "failed to roll back inference ModelServing"))
	}
	return cause
}

func (mgr *KthenaMgr) existingServingSubmission(
	ctx context.Context, existing *unstructured.Unstructured, hash string, token util.JWTMessage,
) (*unstructured.Unstructured, error) {
	labels := existing.GetLabels()
	if existing.GetAnnotations()[kthenaRequestHashAnnotation] != hash ||
		labels[inferenceServiceLabelUserID] != strconv.FormatUint(uint64(token.UserID), 10) ||
		labels[inferenceServiceLabelAccountID] != strconv.FormatUint(uint64(token.AccountID), 10) {
		return nil, apierrors.NewAlreadyExists(kthena.ServingGVK.GroupVersion().WithResource("modelservings").GroupResource(), existing.GetName())
	}
	if err := mgr.reconcileKthenaNetworking(ctx, existing); err != nil {
		return nil, err
	}
	return existing, nil
}
