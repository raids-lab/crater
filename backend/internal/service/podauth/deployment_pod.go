// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package podauth

import (
	"context"
	"errors"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
	vc "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/internal/util"
)

type DeploymentPodAction int

const (
	replicaSetKind = "ReplicaSet"
	deploymentKind = "Deployment"
)

const (
	DeploymentPodUserDescribe DeploymentPodAction = iota + 1
	DeploymentPodAdminDescribe
	DeploymentPodUserDelete
	DeploymentPodAdminDelete
)

type DeploymentPod struct {
	Pod        *v1.Pod
	ReplicaSet apps.ReplicaSet
	Deployment apps.Deployment
}

func APIError(err error) error {
	message := "Kubernetes API request failed"
	switch {
	case errors.Is(err, context.DeadlineExceeded), apierrors.IsTimeout(err):
		message = "Kubernetes API request timed out"
	case apierrors.IsServiceUnavailable(err):
		message = "Kubernetes API unavailable"
	}
	return bizerr.Internal.K8sServiceError.New(message)
}

func readParent(ctx context.Context, reader client.Reader, namespace string, owner *metav1.OwnerReference, parent client.Object) error {
	if owner == nil || owner.UID == "" || len(validation.IsDNS1123Subdomain(owner.Name)) != 0 {
		return denied()
	}
	err := reader.Get(ctx, client.ObjectKey{Namespace: namespace, Name: owner.Name}, parent)
	if err != nil && !apierrors.IsNotFound(err) {
		return APIError(err)
	}
	if err != nil || parent.GetUID() != owner.UID || parent.GetNamespace() != namespace || parent.GetName() != owner.Name {
		return denied()
	}
	return nil
}

func (action DeploymentPodAction) allowed(token util.JWTMessage) bool {
	if token.UserID == 0 || token.AccountID == 0 {
		return false
	}
	switch action {
	case DeploymentPodUserDescribe, DeploymentPodUserDelete:
		return true
	case DeploymentPodAdminDescribe, DeploymentPodAdminDelete:
		return token.RolePlatform == model.RoleAdmin
	}
	return false
}

func AuthorizeDeploymentPod(ctx context.Context, reader client.Reader, token util.JWTMessage,
	namespace, name string, action DeploymentPodAction) (*DeploymentPod, error) {
	if !action.allowed(token) {
		return nil, denied()
	}
	pod, err := resolve(ctx, reader, namespace, name, false)
	if err != nil {
		return nil, err
	}
	owner := metav1.GetControllerOf(pod)
	if pod.UID == "" || pod.Namespace != namespace || pod.Name != name || owner == nil {
		return nil, denied()
	}
	admin := action == DeploymentPodAdminDelete || action == DeploymentPodAdminDescribe
	if owner.Kind == jobKind && owner.APIVersion == vc.SchemeGroupVersion.String() &&
		(action == DeploymentPodUserDelete || action == DeploymentPodAdminDelete) {
		var job vc.Job
		if err := readParent(ctx, reader, namespace, owner, &job); err != nil {
			return nil, err
		}
		if err := checkJobOwner(ctx, token, &job, admin); err != nil {
			return nil, err
		}
		return nil, bizerr.Conflict.ResourceStatusError.New("Delete job pods by stopping or deleting the job")
	}
	ref := &DeploymentPod{Pod: pod}
	if err := ref.authorizeParents(ctx, reader, token, admin); err != nil {
		return nil, err
	}
	return ref, nil
}

func (ref *DeploymentPod) authorizeParents(ctx context.Context, reader client.Reader, token util.JWTMessage, admin bool) error {
	owner := metav1.GetControllerOf(ref.Pod)
	if owner == nil || owner.Kind != replicaSetKind || owner.APIVersion != apps.SchemeGroupVersion.String() {
		return denied()
	}
	if err := readParent(ctx, reader, ref.Pod.Namespace, owner, &ref.ReplicaSet); err != nil {
		return err
	}
	parent := metav1.GetControllerOf(&ref.ReplicaSet)
	if parent == nil || parent.Kind != deploymentKind || parent.APIVersion != apps.SchemeGroupVersion.String() {
		return denied()
	}
	if err := readParent(ctx, reader, ref.Pod.Namespace, parent, &ref.Deployment); err != nil {
		return err
	}
	return ref.checkOwner(token, admin)
}

func (ref *DeploymentPod) checkOwner(token util.JWTMessage, admin bool) error {
	labels := ref.Deployment.Labels
	uid, aid := workload.ID(labels[workload.User]), workload.ID(labels[workload.Account])
	if labels[workload.ManagedBy] != workload.Managed || labels[workload.Instance] == "" || uid == 0 || aid == 0 {
		return denied()
	}
	if !admin && (uid != token.UserID || aid != token.AccountID) {
		return denied()
	}
	return nil
}
