package constants

const (
	// Operation Types
	OpTypeDataReclaim                = "DataReclaim"
	OpTypeSetExclusive               = "SetExclusive"
	OpTypeCancelExclusive            = "CancelExclusive"
	OpTypeSetUnschedulable           = "SetUnschedulable"
	OpTypeCancelUnschedulable        = "CancelUnschedulable"
	OpTypeDrainNode                  = "DrainNode"
	OpTypeUpdateVPA                  = "UpdateVPA"
	OpTypeDeleteJob                  = "DeleteJob"
	OpTypeAdminJobExec               = "AdminJobExec"
	OpTypeSetStorageQuota            = "SetStorageQuota"
	OpTypeSetImageQuota              = "SetImageQuota"
	OpTypeSubmitApprovalOrder        = "SubmitApprovalOrder"
	OpTypeEditApprovalOrder          = "EditApprovalOrder"
	OpTypeWithdrawApprovalOrder      = "WithdrawApprovalOrder"
	OpTypeUpdateAgentExecutionPolicy = "UpdateAgentExecutionPolicy"
	OpTypeUpdateLLMConfig            = "UpdateLLMConfig"
	OpTypeResetLLMConfig             = "ResetLLMConfig"
	OpTypeApproveUser                = "ApproveUser"
	OpTypeUpdateUserApprovalConfig   = "UpdateUserApprovalConfig"
	OpTypeAutoActivateUser           = "AutoActivateUser"
	OpTypePublishNotice              = "PublishNotice"
	OpTypeUpdateNotice               = "UpdateNotice"
	OpTypeWithdrawNotice             = "WithdrawNotice"

	// Execution Status
	OpStatusSuccess = "Success"
	OpStatusFailed  = "Failed"
)
