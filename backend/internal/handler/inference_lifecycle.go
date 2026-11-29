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

func (mgr *KthenaMgr) stopNativeKthenaService(ctx context.Context, serving *unstructured.Unstructured) error {
	if !serving.GetDeletionTimestamp().IsZero() {
		return bizerr.Conflict.ResourceStatusError.New("deployment is being deleted")
	}
	annotations := serving.GetAnnotations()
	if annotations[kthena.PausedReplicasAnnotation] != "" {
		return nil
	}
	desired := desiredServingReplicas(serving)
	if desired <= 0 {
		return bizerr.Conflict.ResourceStatusError.New("deployment has no active or queued instances")
	}
	base := serving.DeepCopy()
	if annotations == nil {
		annotations = make(map[string]string)
	}
	// Clear admission intent and scale down in one update so an older admission cannot restore the deployment.
	delete(annotations, kthena.QueuedReplicasAnnotation)
	annotations[kthena.PausedReplicasAnnotation] = strconv.FormatInt(desired, 10)
	serving.SetAnnotations(annotations)
	if err := unstructured.SetNestedField(serving.Object, int64(0), "spec", "replicas"); err != nil {
		return bizerr.Internal.K8sServiceError.Wrap(err, "update deployment replicas failed")
	}
	err := mgr.client.Patch(ctx, serving, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{}))
	switch {
	case err == nil:
		return nil
	case apierrors.IsConflict(err):
		return bizerr.Conflict.ResourceStatusError.Wrap(err, "deployment changed, refresh and try stopping it again")
	case apierrors.IsNotFound(err):
		return bizerr.NotFound.K8sResourceNotFound.Wrap(err, "inference service not found")
	default:
		return bizerr.Internal.K8sServiceError.Wrap(err, "stop inference service failed")
	}
}
