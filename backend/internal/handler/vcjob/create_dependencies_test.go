// Copyright 2026 The Crater Project Team, RAIDS-Lab
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package vcjob

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/bytedance/mockey"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/aitaskctl"
	"github.com/raids-lab/crater/pkg/crclient"
	"github.com/raids-lab/crater/pkg/imageregistry"
	"github.com/raids-lab/crater/pkg/vcqueue"
)

func newJobCreateDependencies(t *testing.T, scenario string) (*gorm.DB, model.User, client.Client) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.AgentConversation{}, &model.AgentMessage{}, &model.AgentRun{}, &model.User{}, &model.SystemConfig{}); err != nil {
		t.Fatal(err)
	}
	user := model.User{Name: "clone-user", Space: "clone-user", Role: model.RoleUser, Status: model.StatusActive}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	q := query.Use(db)
	oldUser := query.User
	query.User = &q.User
	t.Cleanup(func() { query.User = oldUser })
	t.Cleanup(mockey.UnPatchAll)
	mockey.Mock(query.GetDB).Return(db).Build()
	mockey.Mock(getJob).To(func(_ context.Context, name string, token *util.JWTMessage) (*model.Job, error) {
		if scenario == "source inaccessible" {
			return nil, gorm.ErrRecordNotFound
		}
		if name != "sg-source" || token.UserID != user.ID || token.AccountID != 7 {
			t.Errorf("incorrect source lookup: %q", name)
		}
		return &model.Job{JobName: name}, nil
	}).Build()
	mockey.Mock((*VolcanojobMgr).resolveWaitingTolerance).Return(nil, nil).Build()
	if scenario == "quota rejected" {
		mockey.Mock(aitaskctl.CheckResourcesBeforeCreateJob).Return([]corev1.ResourceName{corev1.ResourceCPU}, nil).Build()
	} else {
		mockey.Mock(aitaskctl.CheckResourcesBeforeCreateJob).Return(nil, nil).Build()
	}
	mockey.Mock(aitaskctl.CheckInteractiveLimitBeforeCreate).Return(nil).Build()
	mockey.Mock(vcqueue.EnsureAccountQueueExists).Return(nil).Build()
	mockey.Mock(vcqueue.EnsureUserQueueExists).Return(nil).Build()
	mockey.Mock((*service.BillingService).OnJobCreateCheck).To(func(_ *service.BillingService, _ context.Context, _, _ uint) error {
		if scenario == "billing rejected" {
			return bizerr.Conflict.ResourceStatusError.New("fixture billing rejection")
		}
		return nil
	}).Build()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := batch.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	capacity := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("8"),
		corev1.ResourceMemory: resource.MustParse("16Gi"), corev1.ResourcePods: resource.MustParse("100")}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(&corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "node", Labels: map[string]string{corev1.LabelArchStable: "amd64", corev1.LabelOSStable: "linux"}},
		Status: corev1.NodeStatus{Capacity: capacity, Allocatable: capacity,
			Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}}},
	}).Build()
	return db, user, kube
}

func resolveTestJobImage(_ context.Context, ref string) (imageregistry.ResolvedImage, error) {
	return imageregistry.ResolvedImage{ImageLink: ref[:strings.LastIndex(ref, ":")] + "@sha256:" + strings.Repeat("1", 64), Archs: []string{"linux/amd64"}}, nil
}

type testJobIngressFailure struct {
	crclient.ServiceManagerInterface
	called bool
}

func (f *testJobIngressFailure) CreateIngressWithPrefix(
	_ context.Context, _ []metav1.OwnerReference, _ map[string]string, _ *corev1.ServicePort,
	_, _ string, _ ...crclient.IngressOptions,
) (string, error) {
	f.called = true
	return "", bizerr.Internal.ServiceError.New("test ingress API failure")
}

type confirmedCreateFixture struct {
	db      *gorm.DB
	userID  uint
	router  http.Handler
	kube    client.Client
	ingress *testJobIngressFailure
}

func newConfirmedCreateFixture(t *testing.T, scenario string, configure func(*VolcanojobMgr)) *confirmedCreateFixture {
	t.Helper()
	db, user, kube := newJobCreateDependencies(t, scenario)
	ingress := &testJobIngressFailure{}
	mgr := &VolcanojobMgr{
		client: kube, serviceManager: ingress, configService: service.NewConfigService(query.Use(db)),
		resolveImage:   resolveTestJobImage,
		billingService: &service.BillingService{},
	}
	if configure != nil {
		configure(mgr)
	}
	router := gin.New()
	routes := router.Group("/jobs", func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{UserID: user.ID, Username: user.Name, AccountID: 7})
	})
	mgr.RegisterProtected(routes)
	return &confirmedCreateFixture{db: db, userID: user.ID, router: router, kube: kube, ingress: ingress}
}
