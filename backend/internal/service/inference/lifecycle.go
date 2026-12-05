package inference

import (
	"context"
	"errors"
	"strconv"
	"time"

	klabels "k8s.io/apimachinery/pkg/labels"

	"github.com/raids-lab/crater/internal/reclaim"
	domain "github.com/raids-lab/crater/internal/serving"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/vcqueue"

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
func (mgr *Service) createNativeKthenaService(
	ctx context.Context, req *domain.DeploymentSpec, token util.JWTMessage,
) (*unstructured.Unstructured, error) {
	var result *unstructured.Unstructured
	err := mgr.withAdmission(ctx, token.UserID, token.AccountID, func() error {
		var err error
		result, err = mgr.createNativeKthenaServiceLocked(ctx, req, token)
		return err
	})
	return result, err
}

func (mgr *Service) createNativeKthenaServiceLocked(
	ctx context.Context,
	req *domain.DeploymentSpec,
	token util.JWTMessage,
) (*unstructured.Unstructured, error) {
	hash, err := kthenaRequestHash(req)
	if err != nil {
		return nil, err
	}
	existing, err := mgr.findSubmission(ctx, req.Name, token)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return mgr.existingServingSubmission(ctx, existing, hash, token)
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
	serving, err := kthena.BuildModelServing(req, placement(token), mgr.namespace)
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
	if err := mgr.submitWithStorage(ctx, serving, req); err != nil {
		return nil, err
	}
	for _, obj := range kthena.BuildNetworking(serving, req) {
		if err := mgr.client.Create(ctx, obj); err != nil {
			return nil, mgr.rollbackKthenaCreation(ctx, serving, err)
		}
	}

	return serving, nil
}

func (mgr *Service) rollbackKthenaCreation(ctx context.Context, serving *unstructured.Unstructured, cause error) error {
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

func (mgr *Service) existingServingSubmission(
	ctx context.Context, existing *unstructured.Unstructured, hash string, token util.JWTMessage,
) (*unstructured.Unstructured, error) {
	labels := existing.GetLabels()
	if existing.GetAnnotations()[kthenaRequestHashAnnotation] != hash ||
		labels[kthena.UserIDLabel] != strconv.FormatUint(uint64(token.UserID), 10) ||
		labels[kthena.AccountIDLabel] != strconv.FormatUint(uint64(token.AccountID), 10) {
		return nil, apierrors.NewAlreadyExists(
			kthena.ServingGVK.GroupVersion().WithResource("modelservings").GroupResource(),
			existing.GetName(),
		)
	}
	if err := mgr.reconcileKthenaNetworking(ctx, existing); err != nil {
		return nil, err
	}
	return existing, nil
}

func (mgr *Service) Stop(ctx context.Context, serving *unstructured.Unstructured) error {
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

func placement(token util.JWTMessage) *kthena.Placement {
	return &kthena.Placement{
		UserID:      token.UserID,
		AccountID:   token.AccountID,
		Username:    token.Username,
		AccountName: token.AccountName,
		Queue:       vcqueue.ResolveJobQueueName(token),
		PullSecret:  config.GetConfig().Secrets.ImagePullSecretName,
	}
}

func (mgr *Service) findSubmission(ctx context.Context, name string, token util.JWTMessage) (*unstructured.Unstructured, error) {
	reader := mgr.apiReader
	if reader == nil {
		reader = mgr.client
	}
	key := client.ObjectKey{Namespace: mgr.namespace, Name: kthena.NativeName(name, token.UserID, token.AccountID)}
	if existing, err := kthena.GetDeployment(ctx, reader, key); err == nil {
		return existing, nil
	} else if !apierrors.IsNotFound(err) {
		return nil, err
	}
	// A root created with the original API still reserves its owner's display name.
	legacy, legacyErr := kthena.GetDeployment(ctx, reader, client.ObjectKey{Namespace: mgr.namespace, Name: name})
	if legacyErr == nil && legacy.GetAnnotations()[kthena.DisplayNameAnnotation] == "" &&
		klabels.Set(servingOwnerLabels(token)).AsSelector().Matches(klabels.Set(legacy.GetLabels())) {
		return nil, apierrors.NewAlreadyExists(kthena.ServingGVK.GroupVersion().WithResource("modelservings").GroupResource(), name)
	}
	if legacyErr != nil && !apierrors.IsNotFound(legacyErr) {
		return nil, legacyErr
	}
	return nil, nil
}

// Register the actual final mount before submitting the root to Kubernetes.
func (mgr *Service) submitWithStorage(ctx context.Context, serving *unstructured.Unstructured, req *domain.DeploymentSpec) error {
	reservation, err := reclaim.BeginModelServing(ctx, serving, req.ModelPVC, req.ModelSubPath)
	if err != nil {
		return err
	}
	reservation.BindSubmission(serving)
	err = mgr.client.Create(ctx, serving)
	reservation.CompleteSubmission(err)
	return err
}
