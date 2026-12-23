// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package tool

import (
	"context"
	"errors"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	v1 "k8s.io/api/core/v1"
	policy "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service/deployment"
	"github.com/raids-lab/crater/internal/service/podauth"
)

const (
	evictionTimeout    = 10 * time.Second
	alreadyTerminating = "AlreadyTerminating"
	evictionAccepted   = "EvictionAccepted"
)

type PodDeleteResponse struct {
	OperationStatus    string `json:"operationStatus"`
	AlreadyTerminating bool   `json:"alreadyTerminating"`
}

// UserDeletePod godoc
// @Summary Request eviction of an owned service Pod
// @Description Parent checks are not atomic. Kubernetes enforces applicable budgets; availability is not guaranteed.
// @Tags Pod
// @Produce json
// @Security Bearer
// @Param namespace path string true "Job namespace"
// @Param name path string true "Pod name"
// @Param podUID query string true "Pod UID"
// @Param deploymentUID query string true "Deployment UID"
// @Success 200 {object} resputil.Response[PodDeleteResponse] "Eviction accepted or already terminating"
// @Failure 400,401,403,404,409,500 {object} resputil.Response[any] "Invalid request, access, state or API error"
// @Failure 429 {object} resputil.Response[map[string]string] "PDB_BLOCKED or API_THROTTLED"
// @Router /v1/namespaces/{namespace}/pods/{name} [delete]
func (mgr *APIServerMgr) UserDeletePod(ctx *gin.Context) {
	mgr.deletePod(ctx, podauth.DeploymentPodUserDelete)
}

// AdminDeletePod godoc
// @Summary Request eviction of a managed service Pod as administrator
// @Description Parent checks are not atomic. Kubernetes enforces applicable budgets; availability is not guaranteed.
// @Tags Pod
// @Produce json
// @Security Bearer
// @Param namespace path string true "Job namespace"
// @Param name path string true "Pod name"
// @Param podUID query string true "Pod UID"
// @Param deploymentUID query string true "Deployment UID"
// @Success 200 {object} resputil.Response[PodDeleteResponse] "Eviction accepted or already terminating"
// @Failure 400,401,403,404,409,500 {object} resputil.Response[any] "Invalid request, access, state or API error"
// @Failure 429 {object} resputil.Response[map[string]string] "PDB_BLOCKED or API_THROTTLED"
// @Router /v1/admin/namespaces/{namespace}/pods/{name} [delete]
func (mgr *APIServerMgr) AdminDeletePod(ctx *gin.Context) {
	mgr.deletePod(ctx, podauth.DeploymentPodAdminDelete)
}

// Authentication middleware rejections never enter this business audit point.
func (req *podRequest) audit(requestID, outcome string, code bizerr.BizCode) {
	route := "user"
	if req.action == podauth.DeploymentPodAdminDelete {
		route = "admin"
	}
	klog.InfoS("Deployment Pod eviction", "requestID", requestID, "userID", req.token.UserID, "accountID", req.token.AccountID,
		"rolePlatform", req.token.RolePlatform, "routeKind", route, "deploymentName", req.deploymentName, "deploymentUID", req.deploymentUID,
		"namespace", req.namespace, "podName", req.name, "podUID", req.podUID, "outcome", outcome,
		"bizCode", code, "alreadyTerminating", outcome == alreadyTerminating)
}

func (mgr *APIServerMgr) deletePod(ctx *gin.Context, action podauth.DeploymentPodAction) {
	req := newPodRequest(ctx, action)
	requestID := uuid.NewString()
	req.audit(requestID, "Attempt", 0)
	outcome, err := mgr.requestEviction(ctx, req)
	if err != nil {
		outcome = "Failed"
		if apierrors.IsTooManyRequests(err) {
			outcome = evictionLimited(ctx, err)
		} else {
			resputil.HandleError(ctx, err)
		}
	} else {
		resputil.Success(ctx, PodDeleteResponse{OperationStatus: outcome, AlreadyTerminating: outcome == alreadyTerminating})
	}
	req.audit(requestID, outcome, resputil.ResponseCode(ctx))
}

func (mgr *APIServerMgr) evictionTarget(ctx *gin.Context, req *podRequest) (*v1.Pod, error) {
	ref, err := mgr.identifyPod(ctx, req)
	if err != nil {
		return nil, err
	}
	if err := deployment.GuardNetwork(&ref.Deployment); err != nil {
		return nil, err
	}
	if ref.Deployment.DeletionTimestamp != nil || ref.ReplicaSet.DeletionTimestamp != nil {
		return nil, bizerr.Conflict.ResourceStatusError.New("Pod parent is terminating")
	}
	return ref.Pod, nil
}

func (mgr *APIServerMgr) requestEviction(ctx *gin.Context, req *podRequest) (string, error) {
	pod, err := mgr.evictionTarget(ctx, req)
	if err != nil {
		return "", err
	}
	if pod.DeletionTimestamp != nil {
		return alreadyTerminating, nil
	}
	if pod.ResourceVersion == "" {
		return "", bizerr.Conflict.ResourceStatusError.New("Pod version unavailable")
	}
	err = mgr.evict(ctx.Request.Context(), pod)
	switch {
	case err == nil:
		return evictionAccepted, nil
	case apierrors.IsNotFound(err):
		return "", bizerr.NotFound.K8sResourceNotFound.New("Pod not found")
	case apierrors.IsTooManyRequests(err):
		return "", err
	case apierrors.IsConflict(err):
		current, checkErr := mgr.evictionTarget(ctx, req)
		if checkErr != nil {
			return "", checkErr
		}
		if current.DeletionTimestamp != nil {
			return alreadyTerminating, nil
		}
		return "", bizerr.Conflict.ResourceStatusError.New("Pod state changed")
	default:
		return "", podauth.APIError(err)
	}
}

func (mgr *APIServerMgr) evict(ctx context.Context, pod *v1.Pod) error {
	evictCtx, cancel := context.WithTimeout(ctx, evictionTimeout)
	defer cancel()
	// UID pins the object. Some API servers refresh the resource version for unready Pods during PDB checks.
	eviction := &policy.Eviction{
		TypeMeta:      metav1.TypeMeta{Kind: "Eviction", APIVersion: policy.SchemeGroupVersion.String()},
		ObjectMeta:    metav1.ObjectMeta{Name: pod.Name, Namespace: pod.Namespace},
		DeleteOptions: &metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &pod.UID, ResourceVersion: &pod.ResourceVersion}},
	}
	return mgr.kubeClient.CoreV1().RESTClient().Post().Namespace(pod.Namespace).Resource("pods").Name(pod.Name).
		SubResource("eviction").MaxRetries(0).Body(eviction).Do(evictCtx).Error()
}

func evictionLimited(ctx *gin.Context, err error) string {
	reason, message := "API_THROTTLED", "Kubernetes API is busy. Retry later"
	var status *apierrors.StatusError
	if errors.As(err, &status) && status.ErrStatus.Details != nil {
		for _, cause := range status.ErrStatus.Details.Causes {
			if cause.Type == policy.DisruptionBudgetCause {
				reason, message = "PDB_BLOCKED", "Pod eviction is blocked by the service PodDisruptionBudget"
				break
			}
		}
	}
	limited, _ := bizerr.FromError(bizerr.RateLimit.TooManyRequests.New(message))
	resputil.ErrorWithData(ctx, limited, map[string]string{"reason": reason})
	return reason
}
