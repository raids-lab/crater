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
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	. "github.com/bytedance/mockey"
	"github.com/gin-gonic/gin"
	. "github.com/smartystreets/goconvey/convey"
	v1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apiresource "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/handler"
	"github.com/raids-lab/crater/internal/handler/tool"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/crclient"
)

func TestJobCreationRestrictions(t *testing.T) {
	Convey("system settings control job submissions and Pod Ingress creation independently", t, func() {
		db, user, kube := newJobCreateDependencies(t, "created")
		So(networkingv1.AddToScheme(kube.Scheme()), ShouldBeNil)
		ns := config.GetConfig().Namespaces.Job
		pod := &v1.Pod{ObjectMeta: metav1.ObjectMeta{
			Name: "existing", Namespace: ns, Labels: map[string]string{crclient.LabelKeyTaskUser: user.Name},
		}}
		So(kube.Create(t.Context(), pod), ShouldBeNil)
		conf := &handler.RegisterConfig{
			Client: kube, ConfigService: service.NewConfigService(query.Use(db)), ServiceManager: crclient.NewServiceManager(kube, nil),
		}
		router := gin.New()
		router.Use(func(c *gin.Context) {
			util.SetJWTContext(c, util.JWTMessage{UserID: user.ID, Username: user.Name, AccountID: 7})
		})
		settings := handler.NewSystemConfigMgr(conf)
		settings.RegisterAdmin(router.Group("/v1/admin/system-config"))
		settings.RegisterProtected(router.Group("/v1/system-config"))
		jobsMgr := NewVolcanojobMgr(conf).(*VolcanojobMgr)
		jobsMgr.resolveImage = resolveTestJobImage
		jobsMgr.RegisterProtected(router.Group("/v1/vcjobs"))
		tool.NewAPIServerMgr(conf).RegisterProtected(router.Group("/v1/namespaces"))

		request := func(method, path, body string, status int) []byte {
			t.Helper()
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(method, path, strings.NewReader(body)))
			if response.Code != status {
				t.Fatalf("%s %s: got %d, want %d: %s", method, path, response.Code, status, response.Body)
			}
			return response.Body.Bytes()
		}
		const admin = "/v1/admin/system-config/job-creation-restrictions"
		const protected = "/v1/system-config/job-creation-restrictions"
		const job = `{"name":"test","workingDir":"/tmp","image":{"imageLink":"example.invalid/app:v1"},"resource":{"cpu":"1","memory":"1Gi"}}`
		const rule = `{"name":"http","port":8080}`
		forwarded := strings.TrimSuffix(job, "}") + `,"forwards":[` + rule + `]}`
		ingresses := "/v1/namespaces/" + ns + "/pods/existing/ingresses"
		check := func(ingress, webIDE bool) {
			var resp resputil.Response[map[string]bool]
			So(json.Unmarshal(request(http.MethodGet, protected, "", 200), &resp), ShouldBeNil)
			So(resp.Data, ShouldResemble, map[string]bool{"disableCustomIngress": ingress, "disableWebIDE": webIDE})
		}

		check(false, false)
		request(http.MethodPut, protected, `{"disableWebIDE":true}`, 404)
		request(http.MethodPut, admin, `{}`, 400)
		request(http.MethodPut, admin, `{"disableWebIDE":"false"}`, 400)
		request(http.MethodPost, ingresses, rule, 200)
		request(http.MethodPut, admin, `{"disableCustomIngress":true}`, 200)
		check(true, false)
		request(http.MethodPost, ingresses, rule, 403)
		request(http.MethodGet, ingresses, "", 200)
		request(http.MethodDelete, ingresses, rule, 200)
		for _, route := range []string{"webide", "jupyter", "training", "pytorch", "tensorflow"} {
			request(http.MethodPost, "/v1/vcjobs/"+route, forwarded, 403)
		}
		request(http.MethodPost, "/v1/vcjobs/webide", job, 200)
		request(http.MethodPut, admin, `{"disableWebIDE":true}`, 200)
		check(true, true)
		request(http.MethodPost, "/v1/vcjobs/webide", job, 403)
		request(http.MethodPost, "/v1/vcjobs/jupyter", job, 200)
		request(http.MethodPut, admin, `{"disableCustomIngress":false}`, 200)
		check(false, true)
		request(http.MethodPost, "/v1/vcjobs/training", forwarded, 200)
		request(http.MethodPost, "/v1/vcjobs/webide", job, 403)
		request(http.MethodPut, admin, `{"disableWebIDE":false}`, 200)
		check(false, false)
		request(http.MethodPost, "/v1/vcjobs/webide", job, 200)

		var jobs batch.JobList
		var rules networkingv1.IngressList
		So(kube.List(t.Context(), &jobs), ShouldBeNil)
		So(kube.List(t.Context(), &rules), ShouldBeNil)
		So(jobs.Items, ShouldHaveLength, 4)
		So(rules.Items, ShouldHaveLength, 4)
	})
}

func twoReplicaJob() *batch.Job {
	return &batch.Job{Spec: batch.JobSpec{
		Queue: "default",
		Tasks: []batch.TaskSpec{{
			Replicas: 2,
			Template: v1.PodTemplateSpec{Spec: v1.PodSpec{Containers: []v1.Container{{
				Name:      "main",
				Resources: v1.ResourceRequirements{Requests: v1.ResourceList{v1.ResourceCPU: apiresource.MustParse("1")}},
			}}}},
		}},
	}}
}

func TestCheckRequestedResourceLimit(t *testing.T) {
	token := util.JWTMessage{UserID: 7, AccountID: 1}

	PatchConvey("hands the replicated demand to the service", t, func() {
		var seenQueue string
		var seenRequest map[string]string
		Mock((*service.QueueQuotaService).CheckRequestedResourceLimit).To(
			func(_ *service.QueueQuotaService, _ context.Context, _, _ uint, queue string, requested map[string]string,
			) (*service.ResourceLimitCheckResult, error) {
				seenQueue = queue
				seenRequest = requested
				return &service.ResourceLimitCheckResult{Enabled: true}, nil
			}).Build()

		mgr := &VolcanojobMgr{queueQuotaSvc: &service.QueueQuotaService{}}
		So(mgr.checkRequestedResourceLimit(t.Context(), token, twoReplicaJob()), ShouldBeNil)
		So(seenQueue, ShouldEqual, "default")
		So(seenRequest, ShouldResemble, map[string]string{"cpu": "2"})
	})

	t.Run("service failures and exceeded requests", func(t *testing.T) {
		PatchConvey("service failure", t, func() {
			Mock((*service.QueueQuotaService).CheckRequestedResourceLimit).
				Return(nil, bizerr.Internal.DatabaseError.New("db down")).Build()
			mgr := &VolcanojobMgr{queueQuotaSvc: &service.QueueQuotaService{}}
			err := mgr.checkRequestedResourceLimit(t.Context(), token, twoReplicaJob())
			So(errors.Is(err, bizerr.Internal.Base), ShouldBeTrue)
		})
		PatchConvey("exceeded request", t, func() {
			Mock((*service.QueueQuotaService).CheckRequestedResourceLimit).Return(&service.ResourceLimitCheckResult{
				Enabled:  true,
				Exceeded: true,
				Details:  []service.ResourceLimitDetail{{Resource: "cpu", Used: "3", Limit: "2", Exceeded: true}},
			}, nil).Build()
			mgr := &VolcanojobMgr{queueQuotaSvc: &service.QueueQuotaService{}}
			err := mgr.checkRequestedResourceLimit(t.Context(), token, twoReplicaJob())
			So(errors.Is(err, bizerr.BadRequest.Base), ShouldBeTrue)
			So(err.Error(), ShouldContainSubstring, "cpu requested 3 exceeds limit 2")
		})
	})
}
