// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package tool

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	policy "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/middleware"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

const (
	identityQuery  = "?podUID=pod-id&deploymentUID=deployment-id"
	privateMarker  = "CANARY_PRIVATE_BODY"
	servicePodName = "web-1"
	adminMode      = "admin"
	otherUID       = "other"
)

type podFixture struct {
	client.Reader
	pod     v1.Pod
	set     apps.ReplicaSet
	service apps.Deployment
	reads   int
	change  string
}

func newPodFixture() *podFixture {
	ns := config.GetConfig().Namespaces.Job
	fixture := &podFixture{}
	fixture.service.ObjectMeta = metav1.ObjectMeta{Name: "web", UID: "deployment-id", Namespace: ns, Labels: map[string]string{
		workload.ManagedBy: workload.Managed, workload.Instance: "instance", workload.User: "7", workload.Account: "4"}}
	fixture.set.ObjectMeta = metav1.ObjectMeta{Name: "web-set", Namespace: ns, UID: "set-id", OwnerReferences: []metav1.OwnerReference{
		*metav1.NewControllerRef(&fixture.service, apps.SchemeGroupVersion.WithKind("Deployment"))}}
	fixture.pod.ObjectMeta = metav1.ObjectMeta{Name: servicePodName, Namespace: ns, UID: "pod-id", ResourceVersion: "982", OwnerReferences: []metav1.OwnerReference{
		*metav1.NewControllerRef(&fixture.set, apps.SchemeGroupVersion.WithKind("ReplicaSet"))}}
	addPrivateFields(&fixture.pod)
	return fixture
}

func addPrivateFields(pod *v1.Pod) {
	ref := v1.LocalObjectReference{Name: privateMarker}
	pod.Labels = map[string]string{"private": privateMarker}
	pod.Annotations = map[string]string{"private": privateMarker}
	pod.Spec.NodeSelector = map[string]string{"private": privateMarker}
	pod.Spec.Volumes = []v1.Volume{
		{Name: privateMarker, VolumeSource: v1.VolumeSource{PersistentVolumeClaim: &v1.PersistentVolumeClaimVolumeSource{ClaimName: privateMarker}}},
		{Name: "host", VolumeSource: v1.VolumeSource{HostPath: &v1.HostPathVolumeSource{Path: privateMarker}}},
		{Name: "secret", VolumeSource: v1.VolumeSource{Secret: &v1.SecretVolumeSource{SecretName: privateMarker}}},
	}
	pod.Spec.Containers = []v1.Container{{
		Name: "main", Command: []string{privateMarker}, Args: []string{privateMarker},
		Env: []v1.EnvVar{{Name: "KEY", Value: privateMarker}, {Name: "REF", ValueFrom: &v1.EnvVarSource{
			SecretKeyRef: &v1.SecretKeySelector{LocalObjectReference: ref, Key: privateMarker},
		}}},
		EnvFrom:      []v1.EnvFromSource{{SecretRef: &v1.SecretEnvSource{LocalObjectReference: ref}}},
		VolumeMounts: []v1.VolumeMount{{Name: privateMarker, MountPath: "/data", SubPath: privateMarker}},
		ReadinessProbe: &v1.Probe{ProbeHandler: v1.ProbeHandler{HTTPGet: &v1.HTTPGetAction{
			Path: "/ready?token=" + privateMarker, HTTPHeaders: []v1.HTTPHeader{{Name: "Authorization", Value: privateMarker}},
		}}},
		StartupProbe: &v1.Probe{ProbeHandler: v1.ProbeHandler{Exec: &v1.ExecAction{Command: []string{privateMarker}}}},
	}}
	pod.Spec.InitContainers = pod.Spec.Containers
	pod.Status.Message = privateMarker
	pod.Status.ContainerStatuses = []v1.ContainerStatus{{
		Name: "main", State: v1.ContainerState{Waiting: &v1.ContainerStateWaiting{Message: privateMarker}},
		LastTerminationState: v1.ContainerState{Terminated: &v1.ContainerStateTerminated{Message: privateMarker}},
	}}
	pod.Status.InitContainerStatuses = pod.Status.ContainerStatuses
}

func (fixture *podFixture) modify(change string) {
	now := ptr.To(metav1.Now())
	switch change {
	case "terminating":
		fixture.pod.DeletionTimestamp = now
	case "parent":
		fixture.service.DeletionTimestamp = now
	case "set":
		fixture.set.DeletionTimestamp = now
	case "network":
		fixture.service.Annotations = map[string]string{"crater.raids.io/network-bindings": `{"adopting":true}`}
	case "foreign":
		fixture.service.Labels[workload.User] = "8"
	case "replacement":
		fixture.pod.UID = otherUID
	case "recreated":
		fixture.service.UID = otherUID
		fixture.set.OwnerReferences[0].UID = otherUID
	}
}

func (fixture *podFixture) Get(_ context.Context, _ client.ObjectKey, obj client.Object, _ ...client.GetOption) error {
	switch target := obj.(type) {
	case *v1.Pod:
		fixture.reads++
		if fixture.reads > 1 {
			if fixture.change == "gone" {
				return apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, servicePodName)
			}
			fixture.modify(fixture.change)
		}
		fixture.pod.DeepCopyInto(target)
	case *apps.ReplicaSet:
		fixture.set.DeepCopyInto(target)
	case *apps.Deployment:
		if fixture.reads > 1 && fixture.change == "fault" {
			return apierrors.NewServiceUnavailable(privateMarker)
		}
		fixture.service.DeepCopyInto(target)
	}
	return nil
}

type evictionCase struct {
	before, after string
	status        int32
	code          int
	outcome       string
}

func checkEviction(t *testing.T, req *http.Request, ns string) {
	t.Helper()
	var body policy.Eviction
	if req.URL.Path != "/api/v1/namespaces/"+ns+"/pods/"+servicePodName+"/eviction" || json.NewDecoder(req.Body).Decode(&body) != nil ||
		body.APIVersion != "policy/v1" || body.Kind != "Eviction" || body.Namespace != ns || body.Name != servicePodName || body.DeleteOptions == nil ||
		body.DeleteOptions.GracePeriodSeconds != nil || body.DeleteOptions.Preconditions == nil {
		t.Errorf("invalid eviction %s %+v", req.URL.Path, body)
		return
	}
	pre := body.DeleteOptions.Preconditions
	if pre.UID == nil || *pre.UID != "pod-id" || pre.ResourceVersion == nil || *pre.ResourceVersion != "982" {
		t.Errorf("bad preconditions %+v", pre)
	}
}

func respondEviction(writer http.ResponseWriter, tc evictionCase) {
	if tc.status == http.StatusRequestTimeout {
		time.Sleep(300 * time.Millisecond)
		return
	}
	result := metav1.Status{TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}, Code: tc.status, Status: metav1.StatusFailure, Message: privateMarker}
	if tc.status == http.StatusCreated {
		result.Status = metav1.StatusSuccess
	}
	if tc.status == http.StatusTooManyRequests || tc.status == http.StatusServiceUnavailable {
		writer.Header().Set("Retry-After", "1")
	}
	if tc.outcome == "PDB_BLOCKED" {
		result.Details = &metav1.StatusDetails{Causes: []metav1.StatusCause{{Type: policy.DisruptionBudgetCause}}}
	}
	writer.WriteHeader(int(tc.status))
	_ = json.NewEncoder(writer).Encode(result)
}

func (fixture *podFixture) execute(t *testing.T, tc evictionCase, describe bool) *httptest.ResponseRecorder {
	t.Helper()
	var posts, deletes atomic.Int32
	ns := fixture.pod.Namespace
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case http.MethodPost:
			posts.Add(1)
			checkEviction(t, req, ns)
			respondEviction(writer, tc)
		case http.MethodDelete:
			deletes.Add(1)
		case http.MethodGet:
			obj := v1.ObjectReference{Kind: "Pod", UID: "pod-id", Name: servicePodName, Namespace: ns}
			_ = json.NewEncoder(writer).Encode(v1.EventList{Items: []v1.Event{
				{InvolvedObject: obj, Reason: "Unhealthy", Message: "Readiness probe failed: HTTP 503 " + privateMarker},
				{InvolvedObject: obj, Reason: "NewReason", Message: privateMarker},
			}})
		}
	}))
	defer server.Close()
	conf := &rest.Config{Host: server.URL}
	if tc.status == http.StatusRequestTimeout {
		conf.Timeout = 150 * time.Millisecond
	}
	kube, err := kubernetes.NewForConfig(conf)
	if err != nil {
		t.Fatal(err)
	}
	mgr := &APIServerMgr{reader: fixture, kubeClient: kube}
	fixture.modify(tc.before)
	fixture.change = tc.after
	recorder := runPodRoute(mgr, tc.before, ns, describe)
	want := int32(0)
	if tc.status != 0 {
		want = 1
	}
	if posts.Load() != want || deletes.Load() != 0 || strings.Contains(recorder.Body.String(), privateMarker) {
		t.Fatalf("POST=%d DELETE=%d response=%s", posts.Load(), deletes.Load(), recorder.Body)
	}
	return recorder
}

func runPodRoute(mgr *APIServerMgr, mode, ns string, describe bool) *httptest.ResponseRecorder {
	token := util.JWTMessage{UserID: 7, AccountID: 4}
	prefix, query, method := "/v1/namespaces/", identityQuery, http.MethodDelete
	switch mode {
	case "missing":
		query = "?podUID=pod-id"
	case "invalid":
		query += "&podUID=duplicate"
	case adminMode, "nonadmin":
		prefix = "/v1/admin/namespaces/"
		if mode == adminMode {
			token.RolePlatform = model.RoleAdmin
			token.UserID = 8
		}
	}
	path := prefix + ns + "/pods/" + servicePodName
	if describe {
		method = http.MethodGet
		path += "/describe"
	}
	router := gin.New()
	router.Use(func(ctx *gin.Context) { util.SetJWTContext(ctx, token) })
	mgr.RegisterProtected(router.Group("/v1/namespaces"))
	mgr.RegisterAdmin(router.Group("/v1/admin/namespaces", middleware.AuthAdmin()))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(method, path+query, http.NoBody))
	return recorder
}

func TestEvictionHTTPMatrix(t *testing.T) {
	captureErrors(t)
	for _, tc := range []evictionCase{
		{"missing", "", 0, 40004, ""}, {"invalid", "", 0, 40004, ""}, {"nonadmin", "", 0, 40301, ""}, {"foreign", "", 0, 40301, ""},
		{"replacement", "", 0, 40902, ""}, {"recreated", "", 0, 40902, ""}, {"network", "", 0, 40910, ""}, {"parent", "", 0, 40902, ""}, {"set", "", 0, 40902, ""},
		{"terminating", "", 0, 0, alreadyTerminating}, {adminMode, "", 201, 0, evictionAccepted}, {"", "", 201, 0, evictionAccepted},
		{"", "", 429, 42901, "PDB_BLOCKED"}, {"", "", 429, 42901, "API_THROTTLED"}, {"", "", 503, 50006, ""}, {"", "", 408, 50006, ""}, {"", "", 404, 40403, ""},
		{"", "terminating", 409, 0, alreadyTerminating}, {"", "gone", 409, 40403, ""}, {"", "foreign", 409, 40301, ""}, {"", "network", 409, 40910, ""},
		{"", "replacement", 409, 40902, ""}, {"", "recreated", 409, 40902, ""}, {"", "parent", 409, 40902, ""}, {"", "set", 409, 40902, ""},
		{"", "", 409, 40902, ""}, {"", "fault", 409, 50006, ""},
	} {
		recorder := newPodFixture().execute(t, tc, false)
		var response struct {
			Code int
			Data struct {
				PodDeleteResponse
				Reason string
			}
		}
		if json.Unmarshal(recorder.Body.Bytes(), &response) != nil || response.Code != tc.code || recorder.Code != max(200, tc.code/100) ||
			response.Data.OperationStatus+response.Data.Reason != tc.outcome || response.Data.AlreadyTerminating != (tc.outcome == alreadyTerminating) {
			t.Errorf("%+v: %d %s", tc, recorder.Code, recorder.Body)
		}
	}
}

func captureErrors(t *testing.T) {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "log")
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdout
	os.Stdout = file
	t.Cleanup(func() {
		os.Stdout = original
		_ = file.Close()
		content, readErr := os.ReadFile(file.Name())
		if readErr != nil || strings.Contains(string(content), privateMarker) {
			t.Error("unsafe error log")
		}
	})
}

func TestDescribePodRoutes(t *testing.T) {
	captureErrors(t)
	for mode, code := range map[string]int{"": 200, adminMode: 200, "nonadmin": 403, "replacement": 409, "missing": 400, "network": 200, "terminating": 200} {
		recorder := newPodFixture().execute(t, evictionCase{before: mode}, true)
		if recorder.Code != code || (mode != "nonadmin" && recorder.Header().Get("Cache-Control") != "no-store") || (code == 200 && !strings.Contains(recorder.Body.String(), "HTTP 503")) {
			t.Errorf("%s: %d %s", mode, recorder.Code, recorder.Body)
		}
	}
}
