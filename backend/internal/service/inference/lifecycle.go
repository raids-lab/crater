package inference

import (
	"context"
	"errors"
	"strconv"
	"time"

	klabels "k8s.io/apimachinery/pkg/labels"

	"github.com/raids-lab/crater/internal/reclaim"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/vcqueue"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/internal/util"
)

// Create the workload first so networking owner references contain its actual
// UID. On failure, delete only this new workload; never adopt/overwrite a
// conflicting resource.
func (mgr *Service) createNativeKthenaService(
	ctx context.Context, req *kthena.CreateSpec, token util.JWTMessage,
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
	req *kthena.CreateSpec,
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
		if err := mgr.prepareSubmission(ctx, token); err != nil {
			return nil, err
		}
	}

	req.BillingGate = mgr.billing != nil
	serving, err := kthena.BuildModelServing(req, placement(token), mgr.namespace)
	if err != nil {
		return nil, err
	}
	annotations := serving.GetAnnotations()
	if mgr.configService != nil {
		cfg, err := mgr.configService.GetSchedulerExtenderConfig(ctx)
		if err != nil {
			return nil, err
		}
		annotations[vcjobservice.AnnotationKeyWaitingToleranceSeconds] = strconv.FormatInt(cfg.JobWaitingToleranceSeconds, 10)
	}
	annotations[kthenaRequestHashAnnotation] = hash
	if err := mgr.validateServingQuota(ctx, serving, token); err != nil {
		return nil, err
	}
	serving.SetAnnotations(annotations)
	if err := mgr.submitWithStorage(ctx, serving, req); err != nil {
		return nil, err
	}
	children := kthena.BuildNetworking(serving, kthena.EngineVLLM, req.ServedModel, kthena.EnginePort)
	if err := mgr.ensureKthenaNetworking(ctx, serving, children); err != nil {
		return nil, mgr.rollbackKthenaCreation(ctx, serving, err)
	}

	return serving, nil
}

func (mgr *Service) rollbackKthenaCreation(ctx context.Context, serving *unstructured.Unstructured, cause error) error {
	const cleanupTimeout = 10 * time.Second
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	if cleanupErr := mgr.Delete(cleanupCtx, serving); cleanupErr != nil {
		return errors.Join(cause, bizerr.Internal.K8sServiceError.Wrap(cleanupErr, "failed to roll back inference ModelServing"))
	}
	return cause
}

func (mgr *Service) existingServingSubmission(
	ctx context.Context, existing *unstructured.Unstructured, hash string, token util.JWTMessage,
) (*unstructured.Unstructured, error) {
	// A stopped deployment retains its name and history, but cannot satisfy a new create request.
	annotations := existing.GetAnnotations()
	if annotations[kthena.PausedReplicasAnnotation] != "" || annotations[kthenaRequestHashAnnotation] != hash ||
		!klabels.Set(servingOwnerLabels(token)).AsSelector().Matches(klabels.Set(existing.GetLabels())) {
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

type StopReason string

const (
	StopByOwner StopReason = "owner"
	StopByAdmin StopReason = "administrator"
	StopExpired StopReason = "runtime_limit"
)

// Stop changes the desired replica count and records the first stop request.
func (mgr *Service) Stop(ctx context.Context, serving *unstructured.Unstructured, actor string, reason StopReason) error {
	requestedAt := time.Now().UTC().Format(time.RFC3339Nano)
	return mgr.updateDeployment(ctx, serving, func(current *unstructured.Unstructured) (bool, error) {
		annotations := current.GetAnnotations()
		if annotations[kthena.PausedReplicasAnnotation] != "" {
			return false, nil
		}
		desired := desiredServingReplicas(current)
		if desired <= 0 {
			return false, bizerr.Conflict.ResourceStatusError.New("deployment has no active or queued instances")
		}
		// Clear legacy admission intent in the same update to prevent a queued deployment restarting.
		delete(annotations, kthena.QueuedReplicasAnnotation)
		annotations[kthena.PausedReplicasAnnotation] = strconv.FormatInt(desired, 10)
		annotations[kthena.StopActorAnnotation] = actor
		annotations[kthena.StopReasonAnnotation] = string(reason)
		annotations[kthena.StoppedAtAnnotation] = requestedAt
		current.SetAnnotations(annotations)
		return true, unstructured.SetNestedField(current.Object, int64(0), "spec", "replicas")
	})
}

func (mgr *Service) updateDeployment(
	ctx context.Context, serving *unstructured.Unstructured, change func(*unstructured.Unstructured) (bool, error),
) error {
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		current, err := kthena.GetDeployment(ctx, mgr.reader(), client.ObjectKeyFromObject(serving))
		if err != nil {
			return err
		}
		if current.GetUID() != serving.GetUID() {
			return bizerr.NotFound.K8sResourceNotFound.New("deployment has been replaced")
		}
		if !current.GetDeletionTimestamp().IsZero() {
			return bizerr.Conflict.ResourceStatusError.New("deployment is being deleted")
		}
		changed, err := change(current)
		if err != nil || !changed {
			return err
		}
		return mgr.client.Update(ctx, current)
	})
	if err == nil {
		return nil
	}
	if _, ok := bizerr.FromError(err); ok {
		return err
	}
	switch {
	case apierrors.IsConflict(err):
		return bizerr.Conflict.ResourceStatusError.Wrap(err, "deployment changed concurrently")
	case apierrors.IsNotFound(err):
		return bizerr.NotFound.K8sResourceNotFound.Wrap(err, "inference service not found")
	default:
		return bizerr.Internal.K8sServiceError.Wrap(err, "update inference service failed")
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
	reader := mgr.reader()
	key := client.ObjectKey{Namespace: mgr.namespace, Name: kthena.NativeName(name, token.UserID, token.AccountID)}
	if existing, err := kthena.GetDeployment(ctx, reader, key); err == nil {
		return existing, nil
	} else if !apierrors.IsNotFound(err) {
		return nil, err
	}
	// The original API used the display name as the object name and only accepted DNS labels.
	if len(validation.IsDNS1123Label(name)) != 0 {
		return nil, nil
	}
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
func (mgr *Service) submitWithStorage(ctx context.Context, serving *unstructured.Unstructured, req *kthena.CreateSpec) error {
	reservation, err := reclaim.BeginModelServing(ctx, serving, req.ModelPVC, req.ModelSubPath)
	if err != nil {
		return err
	}
	reservation.BindSubmission(serving)
	err = mgr.client.Create(ctx, serving)
	reservation.CompleteSubmission(err)
	return err
}
