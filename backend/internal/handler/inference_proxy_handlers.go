package handler

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
)

// UserProxyKthenaService godoc
//
//	@Summary		Proxy OpenAI-compatible inference request
//	@Description	Proxy an OpenAI-compatible request to kthena-router for an inference service owned by the current user and account.
//	@Tags			kthena
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			name	path		string				true	"Inference service name"
//	@Param			request	body		map[string]any	true	"OpenAI-compatible request body"
//	@Success		200		{object}	any
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		404		{object}	any				"Deployment not found or no runtime endpoint"
//	@Failure		409		{object}	resputil.Response[any]	"Deployment route unavailable or deployment stopping"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/kthena/inference-services/{name}/openai/v1/chat/completions [post]
func (mgr *KthenaMgr) UserProxyKthenaService(c *gin.Context) {
	obj, ok := mgr.loadKthenaService(c, false)
	if !ok {
		return
	}
	replicas, _, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas")
	if !obj.GetDeletionTimestamp().IsZero() || replicas < 1 {
		resputil.HandleError(c, bizerr.Conflict.ResourceStatusError.New("deployment is not accepting inference requests"))
		return
	}
	resources, err := mgr.readKthenaResources(c.Request.Context(), obj)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.K8sServiceError.Wrap(err, "check inference route failed"))
		return
	}
	access := buildKthenaAccess(obj, resources)
	if access.RouteName == "" || access.ServerName == "" {
		resputil.HandleError(c, bizerr.Conflict.ResourceStatusError.New("deployment route is not ready"))
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, kthenaMaxProxyBodyBytes)
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.Wrap(err, "failed to read request body"))
		return
	}
	body, err = bindServingModel(body, access.ModelName, kthenaRouterModel(obj))
	if err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, err.Error()))
		return
	}

	response, err := mgr.openKthenaRouterResponse(c.Request.Context(), http.MethodPost, kthenaChatCompletionsPath, body, c.Request.Header)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.K8sServiceError.Wrap(err, "proxy inference request failed"))
		return
	}
	defer func() { _ = response.Body.Close() }()
	forwardKthenaResponse(c.Writer, response)
}

func bindServingModel(body []byte, modelName, routerModel string) ([]byte, error) {
	if len(bytes.TrimSpace(body)) == 0 || strings.TrimSpace(modelName) == "" {
		return nil, bizerr.BadRequest.InvalidRequest.New("request body and deployment model are required")
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, bizerr.BadRequest.InvalidRequest.New("request body must be valid JSON")
	}
	if payload == nil {
		return nil, bizerr.BadRequest.InvalidRequest.New("request body must be a JSON object")
	}
	requested := strings.TrimSpace(stringValue(payload["model"]))
	if requested != "" && requested != modelName {
		return nil, bizerr.BadRequest.ParameterError.New("model must match the authorized deployment route")
	}
	payload["model"] = routerModel
	return json.Marshal(payload)
}
