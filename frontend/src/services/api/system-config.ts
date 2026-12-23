// src/services/api/system-config.ts
import {
  apiClient,
  apiRequest,
  apiV1Delete,
  apiV1Get,
  apiV1Post,
  apiV1Put,
} from '@/services/client'

import { IResponse } from '../types'
import type { UserFields } from '../user-fields'

export interface AgentExecutionPolicy {
  maxSteps: number
  maxToolCalls: number
  maxRepeatedToolCalls: number
  maxConcurrentToolCalls: number
  totalTimeoutSeconds: number
  stepTimeoutSeconds: number
  summaryReserveSeconds: number
}

interface AgentExecutionPolicyConfig {
  policy: AgentExecutionPolicy
  defaults: AgentExecutionPolicy
}

export const apiAdminGetAgentExecutionPolicy = () =>
  apiV1Get<IResponse<AgentExecutionPolicyConfig>>('admin/system-config/agent-execution')

export const apiAdminUpdateAgentExecutionPolicy = (policy: AgentExecutionPolicy) =>
  apiV1Put<IResponse<AgentExecutionPolicyConfig>>('admin/system-config/agent-execution', policy)

export interface ILLMConfig {
  baseUrl: string
  apiKey: string
  modelName: string
}

export interface IUpdateLLMConfigReq extends ILLMConfig {
  validate: boolean
}

export interface IGpuAnalysisStatus {
  enabled: boolean
}

export interface IKthenaInferenceStatus {
  maxRuntimeMinutes: number
  enabled: boolean
}

export interface IUserApprovalConfig {
  enabled: boolean
}

export const apiAdminGetUserApprovalConfig = () =>
  apiV1Get<IResponse<IUserApprovalConfig>>('admin/system-config/user-approval')

export const apiAdminSetUserApprovalConfig = (enabled: boolean) =>
  apiV1Put<IResponse<string>>('admin/system-config/user-approval', { enabled })

export interface ISchedulerExtenderConfig {
  schedulerExtenderEnabled: boolean
  queueQuotaEnabled: boolean
  jobWaitingToleranceSeconds: number
}

export interface IModelDownloadLimitConfig {
  enabled: boolean
  maxConcurrent: number
  windowHours: number
  maxSuccessfulDownloads: number
  exempt: boolean
}

export interface IAdminModelDownloadLimitConfig {
  enabled: boolean
  maxConcurrent: number
  windowHours: number
  maxSuccessfulDownloads: number
  whitelistUserIds: number[]
}

export interface ILargeFileUploadLimits {
  maxPendingPerUser: number
  maxActiveTotal: number
}

const largeFileUploadLimitsPath = 'admin/system-config/large-file-upload-limits'

export const apiAdminGetLargeFileUploadLimits = () =>
  apiV1Get<IResponse<ILargeFileUploadLimits>>(largeFileUploadLimitsPath)

export const apiAdminUpdateLargeFileUploadLimits = (data: ILargeFileUploadLimits) =>
  apiV1Put<IResponse<ILargeFileUploadLimits>>(largeFileUploadLimitsPath, data)

export interface IPodBandwidthConfig {
  enabled: boolean
  modelDownloadBandwidth: string
  jobIngressBandwidth: string
  jobEgressBandwidth: string
  capabilityAvailable: boolean
  capabilityMessage: string
}

export interface IUpdatePodBandwidthConfig {
  enabled: boolean
  modelDownloadBandwidth: string
  jobIngressBandwidth: string
  jobEgressBandwidth: string
}

export interface IBillingStatus {
  featureEnabled: boolean
  active: boolean
  runningSettlementEnabled: boolean
  runningSettlementIntervalMinutes: number
  jobFreeMinutes: number
  defaultIssueAmount: number
  defaultIssuePeriodMinutes: number
  accountIssueAmountOverrideEnabled: boolean
  accountIssuePeriodOverrideEnabled: boolean
  baseLoopCronStatus: string
  baseLoopCronEnabled: boolean
}

export interface ISetBillingStatusReq {
  featureEnabled?: boolean
  active?: boolean
  runningSettlementEnabled?: boolean
  runningSettlementIntervalMinutes?: number
  jobFreeMinutes?: number
  defaultIssueAmount?: number
  defaultIssuePeriodMinutes?: number
  accountIssueAmountOverrideEnabled?: boolean
  accountIssuePeriodOverrideEnabled?: boolean
}

export interface IResetAllBillingBalancesResp {
  accountsAffected: number
  userAccountsAffected: number
  issuedAt: string
}

export interface IGrantAllUsersExtraBalanceReq {
  delta: number
  reason?: string
}

export interface IGrantAllUsersExtraBalanceResp {
  usersAffected: number
  delta: number
  reason?: string
  issuedAt: string
}

/** 获取 LLM 配置 */
export const apiAdminGetLLMConfig = () => apiV1Get<IResponse<ILLMConfig>>('admin/system-config/llm')

/** 更新 LLM 配置 */
export const apiAdminUpdateLLMConfig = (data: IUpdateLLMConfigReq) =>
  apiV1Put<IResponse<string>>('admin/system-config/llm', data)

/** 重置 LLM 配置 */
export const apiAdminResetLLMConfig = () =>
  apiV1Delete<IResponse<string>>('admin/system-config/llm')

/** 获取 GPU 分析开关状态 */
export const apiAdminGetGpuAnalysisStatus = () =>
  apiV1Get<IResponse<IGpuAnalysisStatus>>('admin/system-config/gpu-analysis')

/** 设置 GPU 分析开关状态 */
export const apiAdminSetGpuAnalysisStatus = (enable: boolean) =>
  apiV1Put<IResponse<string>>('admin/system-config/gpu-analysis', { enable })

/** 获取模型部署开关状态 */
export const apiGetKthenaInferenceStatus = () =>
  apiRequest(
    () =>
      apiClient.get('v1/kthena/status').json<
        IResponse<
          IKthenaInferenceStatus & {
            hasDeployments: boolean
            hasSharedDeployments: boolean
            canCreate: boolean
            supportedGpuModels?: string[]
          }
        >
      >(),
    undefined,
    'caller'
  )

/** 管理员获取模型部署开关状态 */
export const apiAdminGetKthenaInferenceStatus = () =>
  apiV1Get<IResponse<IKthenaInferenceStatus>>('admin/system-config/kthena-inference')

/** 管理员更新指定的模型部署策略字段 */
export const apiAdminSetKthenaInferenceStatus = (policy: {
  enabled?: boolean
  maxRuntimeMinutes?: number
}) => apiV1Put<IResponse<string>>('admin/system-config/kthena-inference', policy)

/** 获取调度插件配置 */
export const apiAdminGetSchedulerExtenderConfig = () =>
  apiV1Get<IResponse<ISchedulerExtenderConfig>>('admin/system-config/scheduler-extender')

/** 更新调度插件配置 */
export const apiAdminUpdateSchedulerExtenderConfig = (data: ISchedulerExtenderConfig) =>
  apiV1Put<IResponse<string>>('admin/system-config/scheduler-extender', data)

/** 获取当前账号的模型与数据集下载额度及白名单豁免状态 */
export const apiGetModelDownloadLimitConfig = () =>
  apiV1Get<IResponse<IModelDownloadLimitConfig>>('system-config/model-download-limit')

/** 管理员获取模型与数据集下载额度 */
export const apiAdminGetModelDownloadLimitConfig = () =>
  apiV1Get<IResponse<IAdminModelDownloadLimitConfig>>('admin/system-config/model-download-limit')

/** 管理员更新模型与数据集下载额度 */
export const apiAdminUpdateModelDownloadLimitConfig = (data: IAdminModelDownloadLimitConfig) =>
  apiV1Put<IResponse<string>>('admin/system-config/model-download-limit', data)

/** 管理员获取 Pod 带宽限制及集群 CNI 能力状态 */
export const apiAdminGetPodBandwidthConfig = () =>
  apiV1Get<IResponse<IPodBandwidthConfig>>('admin/system-config/pod-bandwidth')

/** 管理员更新 Pod 带宽限制 */
export const apiAdminUpdatePodBandwidthConfig = (data: IUpdatePodBandwidthConfig) =>
  apiV1Put<IResponse<string>>('admin/system-config/pod-bandwidth', data)

/** 获取计费开关状态 */
export const apiGetBillingStatus = () =>
  apiV1Get<IResponse<IBillingStatus>>('system-config/billing')

/** 获取计费开关状态 */
export const apiAdminGetBillingStatus = () =>
  apiV1Get<IResponse<IBillingStatus>>('admin/system-config/billing')

/** 设置计费开关状态 */
export const apiAdminSetBillingStatus = (data: ISetBillingStatusReq) =>
  apiV1Put<IResponse<string>>('admin/system-config/billing', data)

/** 手动执行一次计费基础循环 */
export const apiAdminTriggerBillingReconcile = () =>
  apiV1Post<IResponse<unknown>>('admin/system-config/billing/reconcile')

/** 重置全平台所有账户成员的免费额度 */
export const apiAdminResetAllBillingBalances = () =>
  apiV1Post<IResponse<IResetAllBillingBalancesResp>>('admin/system-config/billing/reset-all')

/** 给所有用户发放额外点数 */
export const apiAdminGrantAllUsersExtraBalance = (data: IGrantAllUsersExtraBalanceReq) =>
  apiV1Post<IResponse<IGrantAllUsersExtraBalanceResp>>(
    'admin/system-config/billing/extra-balance-all',
    data
  )

export const apiGetUserFields = () => apiV1Get<IResponse<UserFields>>('system-config/user-fields')
