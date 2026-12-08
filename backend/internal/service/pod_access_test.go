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
	"github.com/raids-lab/crater/pkg/config"
)

func TestAuthorizePodRespectsWorkloadAndOperation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "pod-access.db")), &gorm.Config{IgnoreRelationshipsWhenMigrating: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Job{}, &model.Kaniko{}); err != nil {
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
	for _, tc := range []struct {
		name     string
		pod      *v1.Pod
		user     uint
		account  uint
		admin    bool
		terminal bool
		allow    bool
	}{
		{"owner logs", running, 1, 4, false, false, true},
		{"owner terminal", running, 1, 4, false, true, true},
		{"other account", running, 1, 5, false, false, false},
		{"account colleague", running, 2, 4, false, false, false},
		{"admin terminal", running, 2, 5, true, true, true},
		{"same workload name with stale UID", stale, 1, 4, false, false, false},
		{"builder logs", builder, 1, 5, false, false, true},
		{"builder terminal", builder, 1, 5, false, true, false},
		{"admin cannot use Terminal on a build", builder, 2, 5, true, true, false},
		{"another user's build", builder, 2, 4, false, false, false},
		{"wrong build namespace", otherNamespace, 1, 4, false, false, false},
		{"legacy image build in the configured namespace", legacyPod, 1, 4, false, false, true},
		{"admin node inspection", &v1.Pod{}, 2, 5, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token := util.JWTMessage{UserID: tc.user, AccountID: tc.account, RolePlatform: model.RoleUser}
			if tc.admin {
				token.RolePlatform = model.RoleAdmin
			}
			err := AuthorizePod(t.Context(), query.Use(db), nil, tc.pod, token, tc.terminal)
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
