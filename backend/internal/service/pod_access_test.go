// Copyright 2026 The Crater Project Team, RAIDS-Lab

package service

import (
	"errors"
	"path/filepath"
	"testing"

	"gorm.io/datatypes"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	batchv1 "k8s.io/api/batch/v1"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	volcano "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/util"
	aijob "github.com/raids-lab/crater/pkg/apis/aijob/v1alpha1"
	"github.com/raids-lab/crater/pkg/config"
)

func TestAuthorizePodReadRespectsWorkloadOwnership(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "pod-access.db")), &gorm.Config{IgnoreRelationshipsWhenMigrating: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Job{}, &model.Kaniko{}, &model.AITask{}); err != nil {
		t.Fatal(err)
	}
	job := &volcano.Job{ObjectMeta: metav1.ObjectMeta{Name: "uid-job", UID: "job-uid", Namespace: "workloads"}}
	if err := db.Create(&model.Job{
		Name: "display-job", JobName: job.Name, UserID: 1, AccountID: 4,
		JobType: model.JobTypeCustom, Attributes: datatypes.NewJSONType(job),
	}).Error; err != nil {
		t.Fatal(err)
	}
	build := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: "image-build", Namespace: "other-namespace", UID: "build-uid"}}
	if err := db.Create(&model.Kaniko{UserID: 1, ImagePackName: build.Name, NameSpace: build.Namespace}).Error; err != nil {
		t.Fatal(err)
	}
	legacyBuild := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: "old-build", UID: "old-build-uid"}}
	if err := db.Create(&model.Kaniko{UserID: 1, ImagePackName: legacyBuild.Name}).Error; err != nil {
		t.Fatal(err)
	}
	running := &v1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name: "running-pod", Namespace: job.Namespace,
		OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(job, volcano.SchemeGroupVersion.WithKind("Job"))},
	}}
	builder := &v1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name: "build-pod", Namespace: build.Namespace,
		OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(build, batchv1.SchemeGroupVersion.WithKind("Job"))},
	}}
	stale := running.DeepCopy()
	stale.OwnerReferences[0].UID = "different-job"
	otherNamespace := builder.DeepCopy()
	otherNamespace.Namespace = "workloads"
	legacyPod := builder.DeepCopy()
	legacyPod.Namespace = config.GetConfig().Namespaces.Job
	legacyPod.OwnerReferences[0] = *metav1.NewControllerRef(legacyBuild, batchv1.SchemeGroupVersion.WithKind(jobControllerKind))
	aiJob := &aijob.AIJob{ObjectMeta: metav1.ObjectMeta{Name: "ai-job", Namespace: "workloads"}}
	if err := db.Create(&model.AITask{JobName: aiJob.Name, Namespace: aiJob.Namespace, UserName: "ai-account"}).Error; err != nil {
		t.Fatal(err)
	}
	aiPod := &v1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name: "ai-pod", Namespace: aiJob.Namespace,
		OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(aiJob, aijob.GroupVersion.WithKind(aijob.AIJobKind))},
	}}
	for _, tc := range []struct {
		name        string
		pod         *v1.Pod
		user        uint
		account     uint
		accountName string
		admin       bool
		allow       bool
	}{
		{name: "owner logs", pod: running, user: 1, account: 4, allow: true},
		{name: "other account", pod: running, user: 1, account: 5},
		{name: "account colleague", pod: running, user: 2, account: 4},
		{name: "same workload name with stale UID", pod: stale, user: 1, account: 4},
		{name: "builder logs", pod: builder, user: 1, allow: true},
		{name: "another user's build", pod: builder, user: 2},
		{name: "wrong build namespace", pod: otherNamespace, user: 1},
		{name: "legacy image build in the configured namespace", pod: legacyPod, user: 1, allow: true},
		{name: "AI job logs in the current account", pod: aiPod, accountName: "ai-account", allow: true},
		{name: "AI job logs in another account", pod: aiPod, accountName: "other-account"},
		{name: "admin node inspection", pod: &v1.Pod{}, admin: true, allow: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token := util.JWTMessage{UserID: tc.user, AccountID: tc.account, AccountName: tc.accountName, RolePlatform: model.RoleUser}
			if tc.admin {
				token.RolePlatform = model.RoleAdmin
			}
			err := AuthorizePodRead(t.Context(), query.Use(db), nil, tc.pod, token)
			var biz *bizerr.BizError
			if tc.allow && err != nil || !tc.allow && (!errors.As(err, &biz) || biz.Code != bizerr.Forbidden.PermissionDenied) {
				t.Fatalf("access error = %v, allow = %v", err, tc.allow)
			}
		})
	}
}

func TestPodReadErrorConvertsDownstreamStatus(t *testing.T) {
	for _, tc := range []struct {
		in   error
		code bizerr.BizCode
	}{
		{apierrors.NewGone("removed"), bizerr.NotFound.K8sResourceNotFound},
		{apierrors.NewServiceUnavailable("retry"), bizerr.ServiceError.ServiceUnavailable},
		{apierrors.NewTooManyRequests("retry", 1), bizerr.RateLimit.TooManyRequests},
		{apierrors.NewTimeoutError("slow", 1), bizerr.GatewayTimeout.GatewayTimeout},
		{apierrors.NewUnauthorized("Kubernetes client credentials"), bizerr.Internal.K8sServiceError},
	} {
		got := PodReadError(tc.in)
		var biz *bizerr.BizError
		if !errors.As(got, &biz) || biz.Code != tc.code || !errors.Is(biz.Cause(), tc.in) {
			t.Errorf("PodReadError(%v) = %v, want code %v and original cause", tc.in, got, tc.code)
		}
	}
}
