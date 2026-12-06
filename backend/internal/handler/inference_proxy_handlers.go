package handler

import (
	"github.com/raids-lab/crater/internal/util"

	"github.com/gin-gonic/gin"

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
//	@Param			id	path		string				true	"Deployment UUID"
//	@Param			request	body		map[string]any	true	"OpenAI-compatible request body"
//	@Success		200		{object}	any
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		404		{object}	any				"Deployment not found or no runtime endpoint"
//	@Failure		409		{object}	resputil.Response[any]	"Deployment route unavailable or deployment stopping"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/kthena/inference-services/{id}/openai/v1/chat/completions [post]
func (mgr *KthenaMgr) UserProxyKthenaService(c *gin.Context) {
	err := mgr.deployments.Chat(c.Request.Context(), c.Param("id"), util.GetToken(c), c.Request.Body, c.GetHeader("Accept"), c.Writer)
	if err != nil {
		resputil.HandleError(c, err)
	}
}
