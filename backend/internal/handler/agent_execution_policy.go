package handler

import (
	"github.com/gin-gonic/gin"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/pkg/constants"
)

type agentExecutionPolicyResponse struct {
	Policy   service.AgentExecutionPolicy `json:"policy"`
	Defaults service.AgentExecutionPolicy `json:"defaults"`
}

// GetAgentExecutionPolicy returns the current platform policy and the server defaults.
//
//	@Summary		Get the Agent execution policy
//	@Tags			SystemConfig
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[agentExecutionPolicyResponse]
//	@Router			/v1/admin/system-config/agent-execution [get]
func (mgr *SystemConfigMgr) GetAgentExecutionPolicy(c *gin.Context) {
	policy, err := mgr.service.GetAgentExecutionPolicy(c.Request.Context())
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, agentExecutionPolicyResponse{Policy: policy, Defaults: service.DefaultAgentExecutionPolicy()})
}

// UpdateAgentExecutionPolicy replaces the policy for future Runs.
//
//	@Summary		Replace the Agent execution policy
//	@Tags			SystemConfig
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			policy	body		service.AgentExecutionPolicy	true	"Complete execution policy"
//	@Success		200		{object}	resputil.Response[agentExecutionPolicyResponse]
//	@Failure		400		{object}	resputil.Response[any]
//	@Router			/v1/admin/system-config/agent-execution [put]
func (mgr *SystemConfigMgr) UpdateAgentExecutionPolicy(c *gin.Context) {
	var policy service.AgentExecutionPolicy
	if err := c.ShouldBindJSON(&policy); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid Agent execution policy"))
		return
	}
	err := mgr.service.UpdateAgentExecutionPolicy(c.Request.Context(), policy)
	status := constants.OpStatusSuccess
	if err != nil {
		status = constants.OpStatusFailed
	}
	RecordOperationLog(c, constants.OpTypeUpdateAgentExecutionPolicy, model.ConfigKeyAgentExecutionPolicy,
		status, "Update Agent execution policy", nil)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, agentExecutionPolicyResponse{Policy: policy, Defaults: service.DefaultAgentExecutionPolicy()})
}
