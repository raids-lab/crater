// 请将此文件保存为 dao/model/system_config.go

package model

// SystemConfig 用于存储系统级别的键值对配置
type SystemConfig struct {
	Key   string `gorm:"primarykey;size:100;comment:配置项的键"`
	Value string `gorm:"type:text;comment:配置项的值"`
}

const (
	// LLM 相关配置键
	ConfigKeyLLMBaseURL           = "LLM_API_BASE_URL" // 例如: https://api.openai.com/v1
	ConfigKeyLLMAPIKey            = "LLM_API_KEY"      // #nosec G101
	ConfigKeyLLMModelName         = "LLM_MODEL_NAME"
	ConfigKeyAgentExecutionPolicy = "AGENT_EXECUTION_POLICY"

	// 功能开关配置键
	ConfigKeyEnableGpuAnalysis        = "ENABLE_GPU_ANALYSIS" // 值: "true" or "false"
	ConfigKeyServingMaxRuntimeMinutes = "SERVING_MAX_RUNTIME_MINUTES"
	ConfigKeyEnableKthenaInference    = "ENABLE_KTHENA_INFERENCE" // 值: "true" or "false"
	// ConfigKeyUserApprovalRequired 控制新用户是否需要管理员审核，值为 "true" 或 "false"，默认 "false"。
	ConfigKeyUserApprovalRequired = "USER_APPROVAL_REQUIRED"

	// Billing 功能与调度配置键
	ConfigKeyEnableBillingFeature                     = "ENABLE_BILLING_FEATURE"
	ConfigKeyEnableBillingActive                      = "ENABLE_BILLING_ACTIVE"
	ConfigKeyEnableRunningSettlement                  = "ENABLE_RUNNING_SETTLEMENT"
	ConfigKeyRunningSettlementIntervalMinute          = "RUNNING_SETTLEMENT_INTERVAL_MINUTES"
	ConfigKeyBillingJobFreeMinutes                    = "BILLING_JOB_FREE_MINUTES"
	ConfigKeyBillingDefaultIssueAmount                = "BILLING_DEFAULT_ISSUE_AMOUNT"
	ConfigKeyBillingDefaultIssuePeriodMinute          = "BILLING_DEFAULT_ISSUE_PERIOD_MINUTES"
	ConfigKeyBillingAccountIssueAmountOverrideEnabled = "ENABLE_BILLING_ACCOUNT_ISSUE_AMOUNT_OVERRIDE"
	ConfigKeyBillingAccountIssuePeriodOverrideEnabled = "ENABLE_BILLING_ACCOUNT_ISSUE_PERIOD_OVERRIDE"

	// 模型与数据集下载额度配置键
	ConfigKeyModelDownloadLimitEnabled           = "MODEL_DOWNLOAD_LIMIT_ENABLED"
	ConfigKeyModelDownloadMaxConcurrent          = "MODEL_DOWNLOAD_MAX_CONCURRENT"
	ConfigKeyModelDownloadWindowHours            = "MODEL_DOWNLOAD_WINDOW_HOURS"
	ConfigKeyModelDownloadMaxSuccessfulDownloads = "MODEL_DOWNLOAD_MAX_SUCCESSFUL_DOWNLOADS"
	ConfigKeyModelDownloadWhitelistUsers         = "MODEL_DOWNLOAD_WHITELIST_USER_IDS"

	// Pod bandwidth limit configuration keys.
	ConfigKeyPodBandwidthEnabled    = "POD_BANDWIDTH_LIMIT_ENABLED"
	ConfigKeyModelDownloadBandwidth = "POD_BANDWIDTH_MODEL_DOWNLOAD"
	ConfigKeyJobIngressBandwidth    = "POD_BANDWIDTH_JOB_INGRESS"
	ConfigKeyJobEgressBandwidth     = "POD_BANDWIDTH_JOB_EGRESS"

	// Scheduler extender configuration keys: the master switch for crater's share of volcano's
	// scheduling decisions, plus the two inputs it judges with.
	ConfigKeySchedulerExtenderEnabled   = "SCHEDULER_EXTENDER_ENABLED"
	ConfigKeyQueueQuotaEnabled          = "QUEUE_QUOTA_ENABLED"
	ConfigKeyJobWaitingToleranceSeconds = "JOB_WAITING_TOLERANCE_SECONDS"
)

// DefaultConfigKeys 定义了系统启动时必须存在的键
var DefaultConfigKeys = []string{
	ConfigKeyLLMBaseURL,
	ConfigKeyLLMAPIKey,
	ConfigKeyLLMModelName,
	ConfigKeyEnableGpuAnalysis,
	ConfigKeyEnableKthenaInference,
	ConfigKeyServingMaxRuntimeMinutes,
	ConfigKeyUserApprovalRequired,
	ConfigKeyEnableBillingFeature,
	ConfigKeyEnableBillingActive,
	ConfigKeyEnableRunningSettlement,
	ConfigKeyRunningSettlementIntervalMinute,
	ConfigKeyBillingJobFreeMinutes,
	ConfigKeyBillingDefaultIssueAmount,
	ConfigKeyBillingDefaultIssuePeriodMinute,
	ConfigKeyBillingAccountIssueAmountOverrideEnabled,
	ConfigKeyBillingAccountIssuePeriodOverrideEnabled,
	ConfigKeyModelDownloadLimitEnabled,
	ConfigKeyModelDownloadMaxConcurrent,
	ConfigKeyModelDownloadWindowHours,
	ConfigKeyModelDownloadMaxSuccessfulDownloads,
	ConfigKeyModelDownloadWhitelistUsers,
	ConfigKeyPodBandwidthEnabled,
	ConfigKeyModelDownloadBandwidth,
	ConfigKeyJobIngressBandwidth,
	ConfigKeyJobEgressBandwidth,
	ConfigKeySchedulerExtenderEnabled,
	ConfigKeyQueueQuotaEnabled,
	ConfigKeyJobWaitingToleranceSeconds,
}
