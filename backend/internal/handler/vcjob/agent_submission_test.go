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
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bytedance/mockey"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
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
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/aitaskctl"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/crclient"
	"github.com/raids-lab/crater/pkg/imageregistry"
	"github.com/raids-lab/crater/pkg/vcqueue"
)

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

// The real Portal create routes and Agent service run against a test DB and
// a fake Kubernetes client. No Volcano or Ingress objects leave this test.
const jupyterCreateRoute = string(CraterJobTypeJupyter)

func TestAgentConfirmationThroughCreateHandler(t *testing.T) {
	for _, tc := range []struct {
		name, route, body, phase, errorCode string
		status                              int
	}{
		{"created", "training", `{"name":"clone","workingDir":"/tmp","image":{"imageLink":"example.invalid/ubuntu:22.04"},"resource":{"cpu":"1","memory":"1Gi"}}`, "submitted", "", 200},
		{"input rejected", "training", `{"resource":[]}`, "failed", "invalid_request", 400},
		{"source inaccessible", "training", `{}`, "failed", "permission_denied", 403},
		{"billing rejected", "training", `{"name":"clone","workingDir":"/tmp","image":{"imageLink":"example.invalid/ubuntu:22.04"}}`, "failed", "billing_blocked", 500},
		{"quota rejected", "training", `{"name":"clone","workingDir":"/tmp"}`, "failed", "quota_exceeded", 500},
		{"admission rejected", "training", `{"name":"clone","workingDir":"/tmp","image":{"imageLink":"example.invalid/ubuntu:22.04"},"resource":{"cpu":"64","memory":"1Gi"}}`, "failed", "admission_failed", 409},
		{"ingress rolled back", jupyterCreateRoute, `{"name":"clone","workingDir":"/tmp","image":{"imageLink":"example.invalid/ubuntu:22.04"},"resource":{"cpu":"1","memory":"1Gi"}}`, "failed", "request_failed", 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newConfirmedCreateFixture(t, tc.name, nil)
			reference, save := confirmHandlerClone(t, fixture.db, fixture.userID, tc.route, tc.body)
			if tc.status == 200 {
				invalid := invokeConfirmedCreate(fixture.router, tc.route, tc.body+" ", reference)
				if invalid.Code != http.StatusConflict {
					t.Fatalf("altered confirmed create returned %d", invalid.Code)
				}
			}
			response := invokeConfirmedCreate(fixture.router, tc.route, tc.body, reference)
			if response.Code != tc.status {
				t.Fatalf("create status = %d, want %d: %s", response.Code, tc.status, response.Body.String())
			}
			receipt := save(service.AgentJobSubmission{Phase: "reconcile", Revision: reference.Revision})
			if receipt.Phase != tc.phase || receipt.ErrorCode != tc.errorCode {
				t.Fatalf("unexpected saved receipt %+v", receipt)
			}
			var job batch.Job
			err := fixture.kube.Get(t.Context(), client.ObjectKey{Name: receipt.JobName, Namespace: config.GetConfig().Namespaces.Job}, &job)
			if tc.phase == "submitted" {
				if err != nil || job.Annotations[vcjobservice.AnnotationKeyAgentJobCompleted] != reference.Revision {
					t.Fatalf("missing completed Volcano job: %v", err)
				}
			} else if !apierrors.IsNotFound(err) {
				t.Fatalf("rejected or rolled-back job should be absent: %v", err)
			}
			if tc.route == jupyterCreateRoute && !fixture.ingress.called {
				t.Fatalf("Jupyter never attempted to create its ingress: %s", response.Body.String())
			}
			if replay := invokeConfirmedCreate(fixture.router, tc.route, tc.body, reference); replay.Code != http.StatusConflict {
				t.Fatalf("replayed confirmation returned %d", replay.Code)
			}
		})
	}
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
	ingress := &testJobIngressFailure{}
	mgr := &VolcanojobMgr{
		client: kube, serviceManager: ingress, configService: service.NewConfigService(q),
		resolveImage: func(_ context.Context, ref string) (imageregistry.ResolvedImage, error) {
			return imageregistry.ResolvedImage{ImageLink: strings.TrimSuffix(ref, ":22.04") + "@sha256:" + strings.Repeat("1", 64), Archs: []string{"linux/amd64"}}, nil
		},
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

func confirmHandlerClone(t *testing.T, db *gorm.DB, userID uint, route, body string) (ref service.AgentJobSubmissionRef, save func(service.AgentJobSubmission) service.AgentJobSubmission) {
	t.Helper()
	conversationID, instanceID, revision := uuid.NewString(), uuid.NewString(), uuid.NewString()
	ref = service.AgentJobSubmissionRef{ConversationID: conversationID, MessageID: "answer", ToolCallID: "clone", Revision: revision}
	svc := service.NewAgentConversationService(db)
	capability, path := "job.single", "/portal/jobs/new/single-job"
	if route == jupyterCreateRoute {
		capability, path = "job.jupyter", "/portal/jobs/new/jupyter-job"
	}
	scope := service.AgentRunScope{AccountID: 7}
	user := &service.AgentUIMessage{ID: "question", Role: "user", Parts: json.RawMessage(`[{"type":"text","text":"Clone this job"}]`)}
	run, err := svc.PrepareRun(t.Context(), userID, service.AgentIdentityUser, conversationID, nil, service.AgentRunModeAppend, user, scope)
	if err != nil {
		t.Fatal(err)
	}
	answer := &service.AgentUIMessage{ID: ref.MessageID, Role: "assistant", Parts: json.RawMessage(fmt.Sprintf(`[
		{"type":"tool-navigate_to_page","toolCallId":"clone","state":"input-available","input":{
			"path":%q,"capabilityId":%q,"assistForm":true,"cloneJobName":"sg-source"
		}}
	]`, path, capability))}
	if err := svc.CompleteRun(t.Context(), userID, service.AgentIdentityUser, run.RunID, service.AgentRunCompletion{
		Status: service.AgentRunStatusCompleted, Message: answer,
	}); err != nil {
		t.Fatal(err)
	}
	page := &service.AgentPageContext{
		Route: path, Action: "assist-form", Title: "Clone", Prompt: "Validate configuration",
		Form: &service.AgentFormContext{InstanceID: instanceID, CapabilityID: capability, SchemaVersion: 1, Title: "Clone",
			Fields: []service.AgentFormFieldDescriptor{{Path: "jobName", Label: "Name", ValueType: "string"}}},
	}
	update := func(payload []byte) *service.AgentToolOutput {
		t.Helper()
		entry := &service.AgentToolOutput{MessageID: ref.MessageID, ToolCallID: ref.ToolCallID,
			State: "output-available", AccountID: scope.AccountID, PageContext: page, Output: payload,
			ReserveJobName: func(prefix string) string { return prefix + "-cloned-job" }}
		if err := svc.SaveToolOutput(t.Context(), userID, service.AgentIdentityUser, conversationID, entry); err != nil {
			t.Fatal(err)
		}
		return entry
	}
	update([]byte(fmt.Sprintf(`{"status":"accepted","path":%q}`, path)))
	save = func(next service.AgentJobSubmission) service.AgentJobSubmission {
		t.Helper()
		encoded, err := json.Marshal(map[string]any{"status": "accepted", "submission": next})
		if err != nil {
			t.Fatal(err)
		}
		entry := update(encoded)
		var output struct {
			Submission service.AgentJobSubmission `json:"submission"`
		}
		if err := json.Unmarshal(entry.Output, &output); err != nil {
			t.Fatal(err)
		}
		return output.Submission
	}
	next := service.AgentJobSubmission{Phase: "prepared", Revision: revision, InstanceID: instanceID, SchemaVersion: 1}
	save(next)
	digest := sha256.Sum256([]byte(body))
	next.Phase, next.RequestDigest = "confirmed", hex.EncodeToString(digest[:])
	save(next)
	return ref, save
}

func invokeConfirmedCreate(router http.Handler, route, body string, ref service.AgentJobSubmissionRef) *httptest.ResponseRecorder {
	header, _ := json.Marshal(ref)
	request := httptest.NewRequest(http.MethodPost, "/jobs/"+route, bytes.NewBufferString(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(service.AgentJobSubmissionHeader, strings.TrimSpace(string(header)))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}
