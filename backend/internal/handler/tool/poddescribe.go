// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package tool

import (
	"regexp"
	"time"

	"github.com/gin-gonic/gin"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service/podauth"
	"github.com/raids-lab/crater/internal/service/poddescribe"
	"github.com/raids-lab/crater/internal/util"
)

const (
	podDeletePath   = ":namespace/pods/:name"
	podDescribePath = podDeletePath + "/describe"
)

var podIdentity = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

type PodDescribeResponse struct {
	Text              string    `json:"text"`
	FetchedAt         time.Time `json:"fetchedAt"`
	EventsUnavailable bool      `json:"eventsUnavailable"`
	EventsIncomplete  bool      `json:"eventsIncomplete"`
	EventsTruncated   bool      `json:"eventsTruncated"`
}

type podRequest struct {
	token                                                  util.JWTMessage
	action                                                 podauth.DeploymentPodAction
	namespace, name, podUID, deploymentUID, deploymentName string
}

func queryUID(ctx *gin.Context, key string) string {
	values, ok := ctx.GetQueryArray(key)
	if !ok || len(values) != 1 || !podIdentity.MatchString(values[0]) {
		return ""
	}
	return values[0]
}

func newPodRequest(ctx *gin.Context, action podauth.DeploymentPodAction) *podRequest {
	req := &podRequest{token: util.GetToken(ctx), action: action, namespace: ctx.Param("namespace"), name: ctx.Param("name"),
		podUID: queryUID(ctx, "podUID"), deploymentUID: queryUID(ctx, "deploymentUID")}
	if len(validation.IsDNS1123Subdomain(req.name)) != 0 {
		req.name = ""
	}
	if len(validation.IsDNS1123Label(req.namespace)) != 0 {
		req.namespace = ""
	}
	return req
}

func (mgr *APIServerMgr) identifyPod(ctx *gin.Context, req *podRequest) (*podauth.DeploymentPod, error) {
	if req.podUID == "" || req.deploymentUID == "" {
		return nil, bizerr.BadRequest.ParameterError.New("Both podUID and deploymentUID are required")
	}
	ref, err := podauth.AuthorizeDeploymentPod(ctx.Request.Context(), mgr.reader, req.token, req.namespace, req.name, req.action)
	if err != nil {
		return nil, err
	}
	req.deploymentName = ref.Deployment.Name
	if string(ref.Pod.UID) != req.podUID || string(ref.Deployment.UID) != req.deploymentUID {
		return nil, bizerr.Conflict.ResourceStatusError.New("Pod or deployment identity changed")
	}
	return ref, nil
}

// UserGetPodDescribe godoc
// @Summary Describe an owned service Pod
// @Description Return a live, allowlisted diagnostic and bounded event summaries for the exact Pod and Deployment.
// @Tags Pod
// @Produce json
// @Security Bearer
// @Param namespace path string true "Job namespace"
// @Param name path string true "Pod name"
// @Param podUID query string true "Pod UID"
// @Param deploymentUID query string true "Deployment UID"
// @Success 200 {object} resputil.Response[PodDescribeResponse] "Diagnostic"
// @Failure 400,401,403,404,409,500 {object} resputil.Response[any] "Invalid request, access, identity or API error"
// @Router /v1/namespaces/{namespace}/pods/{name}/describe [get]
func (mgr *APIServerMgr) UserGetPodDescribe(ctx *gin.Context) {
	mgr.describePod(ctx, podauth.DeploymentPodUserDescribe)
}

// AdminGetPodDescribe godoc
// @Summary Describe a managed service Pod as administrator
// @Description Return a live, allowlisted diagnostic and bounded event summaries for the exact Pod and Deployment.
// @Tags Pod
// @Produce json
// @Security Bearer
// @Param namespace path string true "Job namespace"
// @Param name path string true "Pod name"
// @Param podUID query string true "Pod UID"
// @Param deploymentUID query string true "Deployment UID"
// @Success 200 {object} resputil.Response[PodDescribeResponse] "Diagnostic"
// @Failure 400,401,403,404,409,500 {object} resputil.Response[any] "Invalid request, access, identity or API error"
// @Router /v1/admin/namespaces/{namespace}/pods/{name}/describe [get]
func (mgr *APIServerMgr) AdminGetPodDescribe(ctx *gin.Context) {
	mgr.describePod(ctx, podauth.DeploymentPodAdminDescribe)
}

func (mgr *APIServerMgr) describePod(ctx *gin.Context, action podauth.DeploymentPodAction) {
	ctx.Header("Cache-Control", "no-store")
	ref, err := mgr.identifyPod(ctx, newPodRequest(ctx, action))
	if err != nil {
		resputil.HandleError(ctx, err)
		return
	}
	events := poddescribe.LoadEvents(ctx.Request.Context(), mgr.kubeClient.CoreV1().Events(ref.Pod.Namespace), ref.Pod)
	now := time.Now().UTC()
	resputil.Success(ctx, PodDescribeResponse{
		Text: poddescribe.Format(poddescribe.Project(ref.Pod, events, now)), FetchedAt: now,
		EventsUnavailable: events.Unavailable, EventsIncomplete: events.Incomplete, EventsTruncated: events.Truncated,
	})
}
