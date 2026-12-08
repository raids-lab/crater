// Copyright 2026 The Crater Project Team, RAIDS-Lab

package service

import (
	"context"
	"errors"
	"net"

	"gorm.io/gorm"
	batchv1 "k8s.io/api/batch/v1"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	volcano "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/internal/util"
	aijob "github.com/raids-lab/crater/pkg/apis/aijob/v1alpha1"
	sparse "github.com/raids-lab/crater/pkg/apis/recommenddljob/v1"
)

const jobControllerKind = "Job"

// AuthorizePod checks the controller that owns the resolved Pod before allowing
// inspection or Terminal access. Admin inspection also serves the cluster node view.
func AuthorizePod(ctx context.Context, q *query.Query, reader client.Reader, pod *v1.Pod, token util.JWTMessage, terminal bool) error {
	admin := token.RolePlatform == model.RoleAdmin
	if admin && !terminal {
		return nil
	}
	owner := metav1.GetControllerOfNoCopy(pod)
	if owner == nil {
		return podAccessDenied()
	}

	switch {
	case owner.Kind == jobControllerKind && owner.APIVersion == volcano.SchemeGroupVersion.String():
		return authorizeVolcanoPod(ctx, q, pod.Namespace, owner, token)
	case owner.Kind == jobControllerKind && owner.APIVersion == batchv1.SchemeGroupVersion.String() && !terminal:
		return NewImageBuildDetailService(q).AuthorizeLogs(ctx, owner.Name, pod.Namespace, token.UserID)
	case owner.Kind == "AIJob" && owner.APIVersion == aijob.GroupVersion.String():
		return authorizeAIPod(ctx, q, pod.Namespace, owner.Name, token, terminal)
	case owner.Kind == "RecommendDLJob" && owner.APIVersion == sparse.GroupVersion.String():
		return authorizeRecommendPod(ctx, reader, pod.Namespace, owner, token)
	default:
		return podAccessDenied()
	}
}

func authorizeVolcanoPod(
	ctx context.Context, q *query.Query, namespace string, owner *metav1.OwnerReference, token util.JWTMessage,
) error {
	jobs := q.Job
	job, err := jobs.WithContext(ctx).Select(jobs.UserID, jobs.AccountID, jobs.Attributes).Where(jobs.JobName.Eq(owner.Name)).First()
	if err != nil {
		return podOwnerLookupError(err)
	}
	stored := job.Attributes.Data()
	if stored == nil || stored.Namespace != namespace || (stored.UID != "" && stored.UID != owner.UID) {
		return podAccessDenied()
	}
	policy := vcjobservice.ExecSession
	if token.RolePlatform == model.RoleAdmin {
		policy = vcjobservice.AdminExecSession
	}
	return vcjobservice.CheckSessionAccess(job, token.UserID, token.AccountID, token.RolePlatform, policy)
}

func authorizeAIPod(ctx context.Context, q *query.Query, namespace, name string, token util.JWTMessage, terminal bool) error {
	tasks := q.AITask
	task, err := tasks.WithContext(ctx).Select(tasks.UserName, tasks.Owner).
		Where(tasks.JobName.Eq(name), tasks.Namespace.Eq(namespace)).First()
	if err != nil {
		return podOwnerLookupError(err)
	}
	if token.RolePlatform != model.RoleAdmin && (task.UserName != token.AccountName || (terminal && task.Owner != token.Username)) {
		return podAccessDenied()
	}
	return nil
}

func authorizeRecommendPod(
	ctx context.Context, reader client.Reader, namespace string, owner *metav1.OwnerReference, token util.JWTMessage,
) error {
	var job sparse.RecommendDLJob
	if err := reader.Get(ctx, client.ObjectKey{Namespace: namespace, Name: owner.Name}, &job); err != nil {
		return PodReadError(err)
	}
	if job.UID != owner.UID || (token.RolePlatform != model.RoleAdmin && job.Spec.Username != token.Username) {
		return podAccessDenied()
	}
	return nil
}

func podAccessDenied() error {
	return bizerr.Forbidden.PermissionDenied.New("You do not have access to this Pod")
}

func podOwnerLookupError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return bizerr.Forbidden.PermissionDenied.Wrap(err, "You do not have access to this Pod")
	}
	return bizerr.Internal.DatabaseError.Wrap(err, "Unable to look up the Pod workload")
}

// PodReadError maps errors from the platform's Kubernetes client. An API server
// authorization error belongs to the dependency, since Crater already authorized the user.
func PodReadError(err error) error {
	var netErr net.Error
	switch {
	case apierrors.IsNotFound(err), apierrors.IsGone(err):
		return bizerr.NotFound.K8sResourceNotFound.Wrap(err, "The Pod or its logs are no longer available")
	case apierrors.IsTooManyRequests(err):
		return bizerr.RateLimit.TooManyRequests.Wrap(err, "Kubernetes is rate limiting requests. Retry later")
	case apierrors.IsTimeout(err), apierrors.IsServerTimeout(err), errors.Is(err, context.DeadlineExceeded),
		errors.As(err, &netErr) && netErr.Timeout():
		return bizerr.GatewayTimeout.GatewayTimeout.Wrap(err, "Kubernetes did not respond in time. Retry later")
	case apierrors.IsServiceUnavailable(err):
		return bizerr.ServiceError.ServiceUnavailable.Wrap(err, "Kubernetes is temporarily unavailable. Retry later")
	default:
		return bizerr.Internal.K8sServiceError.Wrap(err, "Unable to read from Kubernetes. Retry or contact an administrator")
	}
}
