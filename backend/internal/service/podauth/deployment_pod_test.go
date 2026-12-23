// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package podauth

import (
	"context"
	"strings"
	"testing"

	apps "k8s.io/api/apps/v1"
	batch "k8s.io/api/batch/v1"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	vc "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/crclient"
)

const (
	deniedCode   bizerr.BizCode = 40301
	privateError                = "CANARY_READ_ERROR"
)

type failedRead struct {
	client.Reader
	name string
}

func (reader failedRead) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if key.Name == reader.name {
		return apierrors.NewServiceUnavailable(privateError)
	}
	return reader.Reader.Get(ctx, key, obj, opts...)
}

func checkPodCode(t *testing.T, reader client.Reader, token util.JWTMessage, namespace, name string, action DeploymentPodAction, want bizerr.BizCode) {
	t.Helper()
	ref, err := AuthorizeDeploymentPod(t.Context(), reader, token, namespace, name, action)
	if err == nil {
		if ref == nil || want != 0 {
			t.Errorf("%s action %d: expected %d", name, action, want)
		}
		return
	}
	if be, ok := bizerr.FromError(err); !ok || be.Code != want || strings.Contains(err.Error(), privateError) {
		t.Errorf("%s action %d: want %d, got %v", name, action, want, err)
	}
}

func TestDeploymentPodActions(t *testing.T) {
	dep := &apps.Deployment{ObjectMeta: object("service-owner")}
	dep.Labels = map[string]string{workload.ManagedBy: workload.Managed, workload.Instance: "instance", workload.Account: "4", workload.User: "7"}
	rs := &apps.ReplicaSet{ObjectMeta: object("old-set", *metav1.NewControllerRef(dep, apps.SchemeGroupVersion.WithKind(deploymentKind)))}
	pod := &v1.Pod{ObjectMeta: object("old-pod", *metav1.NewControllerRef(rs, apps.SchemeGroupVersion.WithKind(replicaSetKind)))}
	pod.Labels = map[string]string{"job-name": "alias"}
	job := &vc.Job{ObjectMeta: object("training-job")}
	job.Labels = map[string]string{crclient.LalbeKeyTaskAccount: "team"}
	job.Annotations = map[string]string{workload.User: "7"}
	training := &v1.Pod{ObjectMeta: object("training-pod", *metav1.NewControllerRef(job, vc.SchemeGroupVersion.WithKind(jobKind)))}
	build := &batch.Job{ObjectMeta: object("image-job")}
	build.Labels = map[string]string{"app": "image-create"}
	image := &v1.Pod{ObjectMeta: object("image-pod", *metav1.NewControllerRef(build, batch.SchemeGroupVersion.WithKind(jobKind)))}
	orphan := &v1.Pod{ObjectMeta: object("orphan")}
	reader := podClient(t, dep, rs, pod, job, training, build, image, orphan)
	owner := util.JWTMessage{UserID: 7, AccountID: 4, AccountName: "team"}
	foreign := util.JWTMessage{UserID: 7, AccountID: 5, AccountName: "elsewhere"}
	admin := util.JWTMessage{UserID: 9, AccountID: 4, RolePlatform: model.RoleAdmin}
	namespace := dep.Namespace
	for _, entry := range []struct {
		action                           DeploymentPodAction
		owner, admin, jobOwner, jobAdmin bizerr.BizCode
	}{
		{DeploymentPodUserDescribe, 0, deniedCode, deniedCode, deniedCode},
		{DeploymentPodAdminDescribe, deniedCode, 0, deniedCode, deniedCode},
		{DeploymentPodUserDelete, 0, deniedCode, 40902, deniedCode},
		{DeploymentPodAdminDelete, deniedCode, 0, deniedCode, 40902},
		{DeploymentPodAction(99), deniedCode, deniedCode, deniedCode, deniedCode},
	} {
		action := entry.action
		checkPodCode(t, reader, owner, namespace, pod.Name, action, entry.owner)
		checkPodCode(t, reader, admin, namespace, pod.Name, action, entry.admin)
		checkPodCode(t, reader, owner, namespace, training.Name, action, entry.jobOwner)
		checkPodCode(t, reader, admin, namespace, training.Name, action, entry.jobAdmin)
		for _, token := range []util.JWTMessage{foreign, owner, admin} {
			checkPodCode(t, reader, token, namespace, orphan.Name, action, deniedCode)
			checkPodCode(t, reader, token, namespace, image.Name, action, deniedCode)
			checkPodCode(t, reader, token, "other", pod.Name, action, deniedCode)
			checkPodCode(t, reader, token, "", pod.Name, action, deniedCode)
		}
		checkPodCode(t, reader, foreign, namespace, pod.Name, action, deniedCode)
		checkPodCode(t, reader, foreign, namespace, training.Name, action, deniedCode)
	}
	for _, name := range []string{pod.Name, rs.Name, dep.Name} {
		checkPodCode(t, failedRead{reader, name}, owner, namespace, pod.Name, DeploymentPodUserDescribe, 50006)
	}
	checkPodCode(t, reader, owner, namespace, "alias", DeploymentPodUserDescribe, 40403)
	checkPodCode(t, reader, owner, namespace, "bad name", DeploymentPodUserDescribe, deniedCode)
	for _, token := range []util.JWTMessage{{UserID: 7}, {AccountID: 4}} {
		checkPodCode(t, reader, token, namespace, pod.Name, DeploymentPodUserDelete, deniedCode)
	}
	for _, key := range []string{workload.Instance, workload.ManagedBy, workload.User, workload.Account} {
		copyDep := dep.DeepCopy()
		delete(copyDep.Labels, key)
		checkPodCode(t, podClient(t, copyDep, rs, pod), admin, namespace, pod.Name, DeploymentPodAdminDelete, deniedCode)
	}
	for _, parent := range []client.Object{pod, rs} {
		ref := parent.GetOwnerReferences()[0]
		for _, uid := range []types.UID{"", "stale"} {
			changed := ref
			changed.UID = uid
			parent.SetOwnerReferences([]metav1.OwnerReference{changed})
			checkPodCode(t, podClient(t, dep, rs, pod), owner, namespace, pod.Name, DeploymentPodUserDescribe, deniedCode)
		}
		parent.SetOwnerReferences([]metav1.OwnerReference{ref})
	}
	checkPodCode(t, podClient(t, pod), owner, namespace, pod.Name, DeploymentPodUserDescribe, deniedCode)
}
