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
	"github.com/raids-lab/crater/internal/util"
	aijob "github.com/raids-lab/crater/pkg/apis/aijob/v1alpha1"
	sparse "github.com/raids-lab/crater/pkg/apis/recommenddljob/v1"
	"github.com/raids-lab/crater/pkg/config"
)

const jobControllerKind = "Job"

// AuthorizePodRead checks whether the caller can read container status and logs.
// Platform admins can also inspect Pods from the node detail page.
func AuthorizePodRead(ctx context.Context, q *query.Query, reader client.Reader, pod *v1.Pod, token util.JWTMessage) error {
	if token.RolePlatform == model.RoleAdmin {
		return nil
	}
	owner := metav1.GetControllerOfNoCopy(pod)
	if owner == nil {
		return podAccessDenied()
	}

	switch {
	case owner.Kind == jobControllerKind && owner.APIVersion == volcano.SchemeGroupVersion.String():
		return authorizeVolcanoPod(ctx, q, pod.Namespace, owner, token)
	case owner.Kind == jobControllerKind && owner.APIVersion == batchv1.SchemeGroupVersion.String():
		return authorizeImageBuildPodRead(ctx, q, pod.Namespace, owner.Name, token.UserID)
	case owner.Kind == aijob.AIJobKind && owner.APIVersion == aijob.GroupVersion.String():
		return authorizeAIPodRead(ctx, q, pod.Namespace, owner.Name, token.AccountName)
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
	job, err := jobs.WithContext(ctx).Select(jobs.Attributes).
		Where(jobs.JobName.Eq(owner.Name), jobs.UserID.Eq(token.UserID), jobs.AccountID.Eq(token.AccountID)).First()
	if err != nil {
		return podOwnerLookupError(err)
	}
	stored := job.Attributes.Data()
	if stored == nil || stored.Namespace != namespace || (stored.UID != "" && stored.UID != owner.UID) {
		return podAccessDenied()
	}
	return nil
}

func authorizeAIPodRead(ctx context.Context, q *query.Query, namespace, name, account string) error {
	tasks := q.AITask
	_, err := tasks.WithContext(ctx).Select(tasks.ID).
		Where(tasks.JobName.Eq(name), tasks.Namespace.Eq(namespace), tasks.UserName.Eq(account)).First()
	if err != nil {
		return podOwnerLookupError(err)
	}
	return nil
}

func authorizeImageBuildPodRead(ctx context.Context, q *query.Query, namespace, name string, userID uint) error {
	builds := q.Kaniko
	build, err := builds.WithContext(ctx).Select(builds.NameSpace).
		Where(builds.ImagePackName.Eq(name), builds.UserID.Eq(userID)).First()
	if err != nil {
		return podOwnerLookupError(err)
	}
	buildNamespace := build.NameSpace
	if buildNamespace == "" {
		buildNamespace = config.GetConfig().Namespaces.Job
	}
	if buildNamespace != namespace {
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
	if job.UID != owner.UID || job.Spec.Username != token.Username {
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
