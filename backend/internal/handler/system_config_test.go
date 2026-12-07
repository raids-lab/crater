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

package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/pkg/config"

	"github.com/raids-lab/crater/internal/kthena/kthenatest"
	"github.com/raids-lab/crater/internal/service/inference"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/middleware"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
)

func TestUpdatePodBandwidthConfigRejectsUnavailableCNI(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:pod_bandwidth_handlers?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.SystemConfig{}); err != nil {
		t.Fatal(err)
	}
	configService := service.NewConfigService(query.Use(db))
	mgr := &SystemConfigMgr{service: configService, kubeClient: fake.NewSimpleClientset()}
	router := gin.New()
	mgr.RegisterAdmin(router.Group("/v1/admin/system-config"))

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(
		http.MethodPut,
		"/v1/admin/system-config/pod-bandwidth",
		bytes.NewBufferString(`{
			"enabled": true,
			"modelDownloadBandwidth": "1G",
			"jobIngressBandwidth": "1G",
			"jobEgressBandwidth": "1G"
		}`),
	)
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("PUT returned HTTP %d: %s", recorder.Code, recorder.Body.String())
	}

	cfg, err := configService.GetPodBandwidthConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Enabled {
		t.Fatal("failed CNI capability check must not persist enabled=true")
	}
}

func TestModelDownloadLimitConfigRoutesHideWhitelistFromProtectedUsers(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:model_download_limit_handlers?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.SystemConfig{}); err != nil {
		t.Fatal(err)
	}
	configService := service.NewConfigService(query.Use(db))
	if err := configService.UpdateModelDownloadLimitConfig(t.Context(), service.ModelDownloadLimitConfig{
		Enabled: true, MaxConcurrent: 1, WindowHours: 2, MaxSuccessfulDownloads: 5,
		WhitelistUserIDs: []uint{7, 9},
	}); err != nil {
		t.Fatal(err)
	}

	mgr := &SystemConfigMgr{service: configService}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{UserID: 7, RolePlatform: model.RoleAdmin})
		c.Next()
	})
	mgr.RegisterProtected(router.Group("/v1/system-config"))
	mgr.RegisterAdmin(router.Group("/v1/admin/system-config"))

	protectedData := requestModelDownloadLimitConfig(t, router, "/v1/system-config/model-download-limit")
	if _, exposed := protectedData["whitelistUserIds"]; exposed {
		t.Fatal("protected model download config must not expose the full whitelist")
	}
	var exempt bool
	if err := json.Unmarshal(protectedData["exempt"], &exempt); err != nil {
		t.Fatal(err)
	}
	if !exempt {
		t.Fatal("whitelisted current user should be marked exempt")
	}

	adminData := requestModelDownloadLimitConfig(t, router, "/v1/admin/system-config/model-download-limit")
	if _, exposed := adminData["exempt"]; exposed {
		t.Fatal("admin model download config should return the whitelist instead of a current-user exemption")
	}
	var whitelistUserIDs []uint
	if err := json.Unmarshal(adminData["whitelistUserIds"], &whitelistUserIDs); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(whitelistUserIDs, []uint{7, 9}) {
		t.Fatalf("admin whitelist = %v, want [7 9]", whitelistUserIDs)
	}
}

func TestKthenaInferenceStatusRoutes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:kthena_inference_status_handlers?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.SystemConfig{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.User{Name: "deployment-owner", Space: "/owner", Role: model.RoleUser, Status: model.StatusActive}).Error; err != nil {
		t.Fatal(err)
	}
	configService := service.NewConfigService(query.Use(db))
	mgr := &SystemConfigMgr{service: configService, client: kthenatest.Client(), kubeClient: fake.NewClientset()}
	deploymentMgr := testInferenceHandler(
		&inference.Options{ConfigService: configService, DB: query.Use(db), Client: mgr.client, APIReader: mgr.client, Namespace: "workspace"},
	)
	router := gin.New()
	role := model.RoleUser
	router.Use(func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{UserID: 1, AccountID: model.DefaultAccountID, RolePlatform: role})
	})
	mgr.RegisterAdmin(router.Group("/v1/admin/system-config", middleware.AuthAdmin()))
	deploymentMgr.RegisterProtected(router.Group("/v1/kthena"))

	const adminStatus = "/v1/admin/system-config/kthena-inference"
	const portalStatus = "/v1/kthena/status"
	setKthenaInferenceStatus(t, router, true, http.StatusForbidden)
	putKthenaInferencePolicy(t, router, `{"maxRuntimeMinutes":45}`, http.StatusForbidden)
	assertKthenaInferenceStatus(t, router, portalStatus, false)
	assertKthenaInferenceCreationGate(t, router, http.StatusConflict)

	role = model.RoleAdmin
	assertKthenaInferenceStatus(t, router, adminStatus, false)
	setKthenaInferenceStatus(t, router, true, http.StatusConflict)
	assertKthenaInferenceStatus(t, router, adminStatus, false)
	mgr.kubeClient = fake.NewClientset(servingPrerequisites(config.GetConfig().Namespaces.Job)...)
	setKthenaInferenceStatus(t, router, true, http.StatusOK)
	assertKthenaInferenceStatus(t, router, adminStatus, true)

	role = model.RoleUser
	assertKthenaInferenceStatus(t, router, portalStatus, true)
	assertKthenaInferenceCreationGate(t, router, http.StatusForbidden)
	if err := db.Model(&model.User{}).Where("name = ?", "deployment-owner").Update("model_deployment_enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	assertKthenaInferenceCreationGate(t, router, http.StatusBadRequest)
	if err := db.Model(&model.User{}).Where("name = ?", "deployment-owner").Update("model_deployment_enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	assertKthenaInferenceCreationGate(t, router, http.StatusForbidden)

	role = model.RoleAdmin
	mgr.kubeClient = fake.NewClientset()
	putKthenaInferencePolicy(t, router, `{}`, http.StatusBadRequest)
	putKthenaInferencePolicy(t, router, `{"maxRuntimeMinutes":45}`, http.StatusOK)
	if policy := assertKthenaInferenceStatus(t, router, adminStatus, true); policy.MaxRuntimeMinutes != 45 {
		t.Fatalf("maximum runtime = %d, want 45", policy.MaxRuntimeMinutes)
	}
	setKthenaInferenceStatus(t, router, false, http.StatusOK)
	if policy := assertKthenaInferenceStatus(t, router, adminStatus, false); policy.MaxRuntimeMinutes != 45 {
		t.Fatalf("pausing creation changed maximum runtime to %d", policy.MaxRuntimeMinutes)
	}
	putKthenaInferencePolicy(t, router, `{"maxRuntimeMinutes":0}`, http.StatusOK)
	if policy := assertKthenaInferenceStatus(t, router, adminStatus, false); policy.MaxRuntimeMinutes != 0 {
		t.Fatalf("maximum runtime = %d, want 0", policy.MaxRuntimeMinutes)
	}
	role = model.RoleUser
	assertKthenaInferenceStatus(t, router, portalStatus, false)
	assertKthenaInferenceCreationGate(t, router, http.StatusConflict)
}

func servingPrerequisites(namespace string) []runtime.Object {
	return []runtime.Object{servingRouterFixture(),
		inferencePolicy(
			inference.RouterNamespace,
			inference.RouterPolicy,
			"app.kubernetes.io/component",
			inference.RouterService,
			"crater",
			"app",
			"crater-backend",
		),
		inferencePolicy(
			namespace,
			inference.EnginePolicy,
			kthena.ManagedByLabel,
			kthena.ManagedByValue,
			inference.RouterNamespace,
			"app.kubernetes.io/component",
			inference.RouterService,
		)}
}
func inferencePolicy(ns, name, selectedKey, selected, sourceNS, sourceKey, source string) *networkingv1.NetworkPolicy {
	httpPort := intstr.FromString("http")
	return &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}, Spec: networkingv1.NetworkPolicySpec{
		PodSelector: metav1.LabelSelector{
			MatchLabels: map[string]string{selectedKey: selected},
		}, PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
		Ingress: []networkingv1.NetworkPolicyIngressRule{
			{Ports: []networkingv1.NetworkPolicyPort{{Port: &httpPort}}, From: []networkingv1.NetworkPolicyPeer{{
				PodSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{sourceKey: source},
				}, NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": sourceNS}},
			}}},
		}}}
}
func servingRouterFixture() *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: inference.RouterService, Namespace: inference.RouterNamespace},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Name: "http", Port: 80}}},
	}
}

func assertKthenaInferenceStatus(t *testing.T, router http.Handler, path string, wantEnabled bool) service.KthenaInferencePolicy {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, path, http.NoBody)
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET %s returned HTTP %d: %s", path, recorder.Code, recorder.Body.String())
	}

	var response struct {
		Data service.KthenaInferencePolicy `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Data.Enabled != wantEnabled {
		t.Fatalf("GET %s enabled = %t, want %t", path, response.Data.Enabled, wantEnabled)
	}
	return response.Data
}

func assertKthenaInferenceCreationGate(t *testing.T, router http.Handler, wantStatus int) {
	t.Helper()
	recorder := httptest.NewRecorder()
	body := `{"name":" ","platformModelId":1,"cpu":1,"memoryGiB":1,"gpuCount":1,"gpuModel":"nvidia.com/gpu"}`
	request := httptest.NewRequest(http.MethodPost, "/v1/kthena/inference-services", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, request)
	if recorder.Code != wantStatus {
		t.Fatalf("POST inference-services returned HTTP %d, want %d: %s", recorder.Code, wantStatus, recorder.Body.String())
	}
}

func setKthenaInferenceStatus(t *testing.T, router http.Handler, enabled bool, wantStatus int) {
	t.Helper()
	body := `{"enabled":false}`
	if enabled {
		body = `{"enabled":true}`
	}
	putKthenaInferencePolicy(t, router, body, wantStatus)
}

func putKthenaInferencePolicy(t *testing.T, router http.Handler, body string, wantStatus int) {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(
		http.MethodPut,
		"/v1/admin/system-config/kthena-inference",
		bytes.NewBufferString(body),
	)
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, request)
	if recorder.Code != wantStatus {
		t.Fatalf("PUT returned HTTP %d, want %d: %s", recorder.Code, wantStatus, recorder.Body.String())
	}
}

func requestModelDownloadLimitConfig(
	t *testing.T, router http.Handler, path string,
) map[string]json.RawMessage {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, path, http.NoBody)
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET %s returned HTTP %d: %s", path, recorder.Code, recorder.Body.String())
	}
	var response struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return response.Data
}
