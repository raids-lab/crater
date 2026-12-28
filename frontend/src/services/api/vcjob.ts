/**
 * Copyright 2025 RAIDS Lab
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
import { sha256 } from '@noble/hashes/sha2'
import { bytesToHex } from '@noble/hashes/utils'
import { getDefaultStore } from 'jotai'
import { Event as KubernetesEvent } from 'kubernetes-types/core/v1'

import {
  type RemoteTableParams,
  buildFacetSearchParams,
  buildRemoteSearchParams,
} from '@/components/query-table/remote-state'

import {
  apiClient,
  apiRequest,
  apiV1Delete,
  apiV1Get,
  apiV1Post,
  apiV1Put,
} from '@/services/client'

import { V1ResourceList } from '@/utils/resource'
import { globalJobUrl } from '@/utils/store'

import type { IFacetResponse, IPage, IResponse } from '../types'
import { ImageInfoResponse } from './imagepack'
import { TerminatedState } from './tool'

const store = getDefaultStore()
const JOB_URL = store.get(globalJobUrl)

export enum JobType {
  Jupyter = 'jupyter',
  WebIDE = 'webide',
  Pytorch = 'pytorch',
  Tensorflow = 'tensorflow',
  Custom = 'custom',
  KubeRay = 'kuberay',
  DeepSpeed = 'deepspeed',
  OpenMPI = 'openmpi',
}

export type JobClientType = 'cli' | 'web' | 'unknown'

export interface JobClientInfo {
  type?: JobClientType
  version?: string
  os?: string
  browser?: string
}

export const isInteracitveJob = (jobType: JobType) => {
  return jobType === JobType.Jupyter || jobType === JobType.WebIDE
}

export const isSingleJob = (jobType: JobType) => {
  return jobType === JobType.Jupyter || jobType === JobType.WebIDE || jobType === JobType.Custom
}

export interface IJobInfo {
  name: string
  jobName: string
  owner: string
  userInfo: IUserInfo
  jobType: JobType
  clientInfo?: JobClientInfo | null
  queue: string
  accountName: string
  status: JobPhase
  podGroupPhase?: PodGroupPhase
  createdAt: string
  startedAt: string
  completedAt: string
  nodes: string[]
  resources?: Record<string, string>
  locked: boolean
  permanentLocked: boolean
  lockedTimestamp?: string | null
  billedPointsTotal: number
}

export const apiAdminGetJobList = (params: RemoteTableParams, signal?: AbortSignal) =>
  apiV1Get<IResponse<IPage<IJobInfo>>>(`admin/${JOB_URL}`, {
    searchParams: buildRemoteSearchParams(toJobProtocol(params)),
    signal,
  })

export const apiAdminGetJobFacets = (params: RemoteTableParams, signal?: AbortSignal) =>
  apiV1Get<IResponse<IFacetResponse>>(`admin/${JOB_URL}/facets`, {
    searchParams: buildFacetSearchParams(toJobProtocol(params)),
    signal,
  })

export const apiAdminGetJobDetail = (jobName: string) =>
  apiV1Get<IResponse<IJupyterDetail>>(`admin/${JOB_URL}/${jobName}/detail`)

export const apiAdminGetUserJobList = (
  username: string,
  params: RemoteTableParams,
  signal?: AbortSignal
) =>
  apiV1Get<IResponse<IPage<IJobInfo>>>(`admin/${JOB_URL}/user/${username}`, {
    searchParams: buildRemoteSearchParams(toJobProtocol(params)),
    signal,
  })

export const apiAdminGetUserJobFacets = (
  username: string,
  params: RemoteTableParams,
  signal?: AbortSignal
) =>
  apiV1Get<IResponse<IFacetResponse>>(`admin/${JOB_URL}/user/${username}/facets`, {
    searchParams: buildFacetSearchParams(toJobProtocol(params)),
    signal,
  })

export const apiGetUserJobs = (username: string, params: RemoteTableParams, signal?: AbortSignal) =>
  apiV1Get<IResponse<IPage<IJobInfo>>>(`${JOB_URL}/user/${username}`, {
    searchParams: buildRemoteSearchParams(toJobProtocol(params)),
    signal,
  })

export const apiGetUserJobFacets = (
  username: string,
  params: RemoteTableParams,
  signal?: AbortSignal
) =>
  apiV1Get<IResponse<IFacetResponse>>(`${JOB_URL}/user/${username}/facets`, {
    searchParams: buildFacetSearchParams(toJobProtocol(params)),
    signal,
  })

export const apiJobSelfList = (params: RemoteTableParams, signal?: AbortSignal) =>
  apiV1Get<IResponse<IPage<IJobInfo>>>(JOB_URL, {
    searchParams: buildRemoteSearchParams(toJobProtocol(params)),
    signal,
  })

export type JobStatsScope = 'cluster' | 'account'

const jobStatsPath = (scope: JobStatsScope) => (scope === 'account' ? 'account' : 'all')

export const apiJobAllList = (
  params: RemoteTableParams,
  signal?: AbortSignal,
  scope: JobStatsScope = 'cluster'
) =>
  apiV1Get<IResponse<IPage<IJobInfo>>>(`${JOB_URL}/${jobStatsPath(scope)}`, {
    searchParams: buildRemoteSearchParams(toJobProtocol(params)),
    signal,
  })

export const apiJobAllFacets = (
  params: RemoteTableParams,
  signal?: AbortSignal,
  scope: JobStatsScope = 'cluster'
) =>
  apiV1Get<IResponse<IFacetResponse>>(`${JOB_URL}/${jobStatsPath(scope)}/facets`, {
    searchParams: buildFacetSearchParams(toJobProtocol(params)),
    signal,
  })

interface ActiveJobCounts {
  running: number
  waiting: number
  activeUsers: number
}

export const apiJobActiveCounts = (signal?: AbortSignal, scope: JobStatsScope = 'cluster') =>
  apiV1Get<IResponse<ActiveJobCounts>>(`vcjobs/${jobStatsPath(scope)}/active-counts`, { signal })

export enum JobPhase {
  Prequeue = 'Prequeue',
  Pending = 'Pending',
  Aborting = 'Aborting',
  Aborted = 'Aborted',
  Running = 'Running',
  Restarting = 'Restarting',
  Completing = 'Completing',
  Completed = 'Completed',
  Terminating = 'Terminating',
  Terminated = 'Terminated',
  Failed = 'Failed',
  Deleted = 'Deleted',
  Freed = 'Freed',
  Cancelled = 'Cancelled',
  Init = '',
}

// Raw volcano PodGroup phase written by the backend; splits Pending into queued and starting.
export enum PodGroupPhase {
  Pending = 'Pending',
  Inqueue = 'Inqueue',
  Running = 'Running',
  Unknown = 'Unknown',
  Completed = 'Completed',
}

// UI stages use the phase query parameter, never the original status parameter.
export enum JobDisplayPhase {
  Inqueue = 'Inqueue',
  Starting = 'Starting',
}

export type JobDisplayPhaseValue = JobPhase | JobDisplayPhase

// Init is a wire encoding only: the persisted job state remains empty.
export function encodeJobFilterPhase(phase: JobDisplayPhaseValue): string {
  if (phase === JobPhase.Init) return 'Init'
  return phase === JobPhase.Prequeue ? JobPhase.Pending : phase
}

export enum JobStatus {
  NotStarted = 'NotStarted',
  Running = 'Running',
  Terminated = 'Terminated',
  MetadataOnly = 'MetadataOnly',
  Unknown = 'Unknown',
}

export const getDisplayJobPhase = (phase: JobPhase): JobPhase => phase

// Volcano keeps status Pending after admission; the PodGroup phase tells queued from starting.
export const getJobDisplayPhase = (
  status: JobPhase,
  podGroupPhase?: PodGroupPhase
): JobDisplayPhaseValue => {
  const waiting = status === JobPhase.Pending || status === JobPhase.Init
  if (!waiting || !podGroupPhase || podGroupPhase === PodGroupPhase.Pending) {
    return status
  }
  return podGroupPhase === PodGroupPhase.Running || podGroupPhase === PodGroupPhase.Completed
    ? JobDisplayPhase.Starting
    : JobDisplayPhase.Inqueue
}

export const getJobStateType = (phase: JobPhase): JobStatus => {
  // NotStarted is a coarse lifecycle bucket; queued and waiting still need separate UI copy.
  const notStartedPhases = new Set([JobPhase.Prequeue, JobPhase.Pending, JobPhase.Init])

  // 作业正在运行的状态
  const runningPhases = new Set([
    JobPhase.Running,
    JobPhase.Restarting,
    JobPhase.Completing,
    JobPhase.Aborting,
    JobPhase.Terminating,
  ])

  // 作业终态
  const terminatedPhases = new Set([
    JobPhase.Completed,
    JobPhase.Failed,
    JobPhase.Terminated,
    JobPhase.Aborted,
  ])

  // 仅保留元数据的状态
  const metadataOnlyPhases = new Set([JobPhase.Freed, JobPhase.Deleted, JobPhase.Cancelled])

  if (notStartedPhases.has(phase)) {
    return JobStatus.NotStarted
  }
  if (runningPhases.has(phase)) {
    return JobStatus.Running
  }
  if (terminatedPhases.has(phase)) {
    return JobStatus.Terminated
  }
  if (metadataOnlyPhases.has(phase)) {
    return JobStatus.MetadataOnly
  }

  return JobStatus.Unknown
}

export const canManageJobLock = (phase: JobPhase): boolean => {
  const status = getJobStateType(phase)
  return status === JobStatus.Running || status === JobStatus.NotStarted
}

export const apiJobBatchList = (params: RemoteTableParams, signal?: AbortSignal) =>
  apiV1Get<IResponse<IPage<IJobInfo>>>(JOB_URL, {
    searchParams: buildRemoteSearchParams(toJobProtocol(withJobTypes(params, batchJobTypes))),
    signal,
  })

export const apiJobBatchFacets = (params: RemoteTableParams, signal?: AbortSignal) =>
  apiV1Get<IResponse<IFacetResponse>>(`${JOB_URL}/facets`, {
    searchParams: buildFacetSearchParams(toJobProtocol(withJobTypes(params, batchJobTypes))),
    signal,
  })

export const apiJobInteractiveList = (params: RemoteTableParams, signal?: AbortSignal) =>
  apiV1Get<IResponse<IPage<IJobInfo>>>(JOB_URL, {
    searchParams: buildRemoteSearchParams(toJobProtocol(withJobTypes(params, interactiveJobTypes))),
    signal,
  })

export const apiJobInteractiveFacets = (params: RemoteTableParams, signal?: AbortSignal) =>
  apiV1Get<IResponse<IFacetResponse>>(`${JOB_URL}/facets`, {
    searchParams: buildFacetSearchParams(toJobProtocol(withJobTypes(params, interactiveJobTypes))),
    signal,
  })

export const interactiveJobTypes = [JobType.Jupyter, JobType.WebIDE]
export const batchJobTypes = Object.values(JobType).filter(
  (type) => !interactiveJobTypes.includes(type)
)

function withJobTypes(params: RemoteTableParams, allowed: JobType[]): RemoteTableParams {
  const { jobType, job_type, ...filters } = params.filters
  const selected = jobType ?? job_type
  const selectedTypes = selected?.filter((type) => allowed.includes(type as JobType)) ?? []
  const jobTypes = selectedTypes.length > 0 ? selectedTypes : allowed
  return {
    ...params,
    filters: { ...filters, job_type: jobTypes },
  }
}

export function toJobProtocol(params: RemoteTableParams): RemoteTableParams {
  const { jobType, status, ...filters } = params.filters
  const sort = params.sort
    ?.split(',')
    .map((field) => (field === 'status' ? 'phase' : field === '-status' ? '-phase' : field))
    .join(',')
  return {
    ...params,
    ...(sort ? { sort } : {}),
    filters: {
      ...filters,
      ...(jobType ? { job_type: jobType } : {}),
      ...(status
        ? {
            phase: [
              ...new Set(
                status.map((value) => encodeJobFilterPhase(value as JobDisplayPhaseValue))
              ),
            ],
          }
        : {}),
    },
  }
}

export interface PodDetail {
  name: string
  namespace: string
  nodename: string
  ip: string
  port: string
  resource?: Record<string, string>
  phase: string
}

// {
//   "cpu_usage_avg": 0.12826866,
//   "cpu_usage_max": 29.675838,
//   "cpu_usage_std": 1.0184886,
//   "cpu_mem_avg": 8204.886,
//   "cpu_mem_max": 102399.22,
//   "cpu_mem_std": 23043.736,
//   "gpu_util_avg": 0.0063490635,
//   "gpu_util_max": 0.76,
//   "gpu_util_std": 0.063120745,
//   "sm_active_avg": 0.0052751177,
//   "sm_active_max": 0.592845,
//   "sm_active_std": 0.0486276,
//   "sm_occupancy_avg": 0.0025021092,
//   "sm_occupancy_max": 0.280952,
//   "sm_occupancy_std": 0.023056554,
//   "dram_util_avg": 0.0029674373,
//   "dram_util_max": 0.376592,
//   "dram_util_std": 0.029283673,
//   "mem_copy_util_avg": 0.0039970037,
//   "mem_copy_util_max": 0.5,
//   "mem_copy_util_std": 0.040522728,
//   "pcie_tx_avg": 2.90641,
//   "pcie_tx_max": 355.19397,
//   "pcie_rx_avg": 24.02333,
//   "pcie_rx_max": 2997.0408,
//   "gpu_mem_max": 4899
// }
export interface ProfileData {
  cpu_request?: number // 展示单位m
  cpu_limit?: number // 展示单位m
  mem_request?: number // 展示单位MB
  mem_limit?: number // 展示单位MB

  cpu_usage_avg?: number //展示数值
  cpu_usage_max?: number
  cpu_usage_std?: number

  cpu_mem_avg?: number // 展示单位MB，不用进度条
  cpu_mem_max?: number // 展示单位MB，不用进度条
  cpu_mem_std?: number // 展示单位MB，不用进度条

  gpu_util_avg?: number //上限1
  gpu_util_max?: number //上限1
  gpu_util_std?: number

  sm_active_avg?: number //上限1
  sm_active_max?: number //上限1
  sm_active_std?: number

  sm_util_avg?: number //上限1
  sm_util_max?: number
  sm_util_std?: number

  sm_occupancy_avg?: number //上限1
  sm_occupancy_max?: number
  sm_occupancy_std?: number

  dram_util_avg?: number //上限1
  dram_util_max?: number
  dram_util_std?: number

  dram_active_avg?: number
  dram_active_max?: number
  dram_active_std?: number

  mem_copy_util_avg?: number //上限1
  mem_copy_util_max?: number
  mem_copy_util_std?: number

  pcie_tx_avg?: number // 展示数值 MB/s
  pcie_tx_max?: number

  pcie_rx_avg?: number // 展示数值 MB/s
  pcie_rx_max?: number

  gpu_mem_total?: number
  gpu_mem_max?: number
  gpu_mem_avg?: number
  gpu_mem_std?: number

  tensor_active_avg?: number
  tensor_active_max?: number
  tensor_active_std?: number

  fp64_active_avg?: number
  fp64_active_max?: number
  fp64_active_std?: number

  fp32_active_avg?: number
  fp32_active_max?: number
  fp32_active_std?: number

  fp16_active_avg?: number
  fp16_active_max?: number
  fp16_active_std?: number
}

export interface IUserInfo {
  username: string
  nickname: string
}

export interface ScheduleData {
  imagePullTime: string
  imageSize?: string
}

export interface IJupyterDetail {
  name: string
  namespace: string
  username: string
  nickname: string
  userInfo: IUserInfo
  jobName: string
  jobType: JobType
  clientInfo?: JobClientInfo | null
  retry: string
  queue: string
  status: JobPhase
  podGroupPhase?: PodGroupPhase
  resources?: Record<string, string>
  profileData?: ProfileData
  scheduleData?: ScheduleData
  events?: KubernetesEvent[]
  terminatedStates?: TerminatedState[]
  createdAt: string
  startedAt: string
  completedAt: string
  locked: boolean
  permanentLocked: boolean
  lockedTimestamp?: string | null
}

export interface ISSHPortDetail {
  open: boolean
  data: {
    IP: string
    nodePort: number
    username: string
  }
}

// SSH 信息接口
export interface SSHInfo {
  ip: string
  port: string
}

export interface VolumeMount {
  subPath: string
  mountPath: string
}

export interface Forward {
  name: string
  port: number
}

export interface Env {
  name: string
  value: string
}

export interface JupyterTokenInfo {
  baseURL: string
  fullURL: string
  token: string
  podName: string
  namespace: string
}

export type NodeSelectorOperator = 'In' | 'NotIn' | 'Exists' | 'DoesNotExist' | 'Gt' | 'Lt'

export interface NodeSelectorRequirement {
  key: string
  operator: NodeSelectorOperator
  values?: string[]
}

export interface IImageBaseInfo {
  imageLink: string
  archs: string[]
}

export interface IJupyterCreate {
  name: string
  resource: V1ResourceList
  image: IImageBaseInfo
  volumeMounts: VolumeMount[]
  envs: Env[]
  selectors?: NodeSelectorRequirement[]
  template: string
  alertEnabled: boolean
  sysAdminEnabled?: boolean
  cpuPinningEnabled?: boolean
  forwards: Forward[]
}

export interface ITrainingCreate extends IJupyterCreate {
  shell?: string
  command?: string
  workingDir?: string
  forwards: Forward[]
}

export interface ISparseCreate extends ITrainingCreate {
  runningType?: string
  params?: number
  macs?: number
  batchSize?: number
  vocabularySize?: number[]
  embeddingDim?: number[]
  replicas?: number
}

export interface ITensorflowCreate {
  sysAdminEnabled?: boolean
  name: string
  tasks: {
    name: string
    replicas: number
    resource: V1ResourceList
    image: IImageBaseInfo
    command?: string
    workingDir?: string
    ports: {
      name: string
      port: number
    }[]
  }[]
  volumeMounts: VolumeMount[]
  envs: Env[]
  selectors?: NodeSelectorRequirement[]
  alertEnabled: boolean
  template?: string
  forwards: Forward[]
}

export interface IJobCreateResult {
  metadata: { name: string; creationTimestamp?: string }
}

export interface JobSubmissionRef {
  conversationId: string
  messageId: string
  toolCallId: string
  revision: string
}

export type ConfirmJobSubmission = (requestDigest: string) => Promise<JobSubmissionRef>

const createJob = async (
  route: string,
  task: IJupyterCreate | ITensorflowCreate,
  confirm?: ConfirmJobSubmission
) => {
  const url = `${JOB_URL}/${route}`
  // Only Volcano checks task images sequentially, with up to 15s per distinct reference.
  const options =
    JOB_URL === 'vcjobs'
      ? { timeout: 10_000 + ('tasks' in task ? task.tasks.length : 1) * 15_000 }
      : undefined
  if (!confirm) return apiV1Post<IResponse<IJobCreateResult>>(url, task, options)

  const body = JSON.stringify(task)
  const reference = await confirm(bytesToHex(sha256(body)))
  return apiV1Post<IResponse<IJobCreateResult>>(url, undefined, {
    ...options,
    body,
    headers: {
      'Content-Type': 'application/json',
      'X-Crater-Job-Submission': JSON.stringify(reference),
    },
  })
}

export const apiJupyterCreate = (task: IJupyterCreate, confirmation?: ConfirmJobSubmission) =>
  createJob('jupyter', task, confirmation)

export const apiWebIDECreate = (task: IJupyterCreate, confirmation?: ConfirmJobSubmission) =>
  createJob('webide', task, confirmation)

export const apiTrainingCreate = (task: ITrainingCreate, confirmation?: ConfirmJobSubmission) =>
  createJob('training', task, confirmation)

export const apiSparseCreate = (task: ISparseCreate) =>
  apiV1Post<IResponse<IJobCreateResult>>(`${JOB_URL}/training`, task)

export const apiTensorflowCreate = (task: ITensorflowCreate, confirmation?: ConfirmJobSubmission) =>
  createJob('tensorflow', task, confirmation)

export const apiPytorchCreate = (task: ITensorflowCreate, confirmation?: ConfirmJobSubmission) =>
  createJob('pytorch', task, confirmation)

export const apiJobDelete = (jobName: string) =>
  apiV1Delete<IResponse<string>>(`${JOB_URL}/${jobName}`)

export const apiJobDeleteForAdmin = (jobName: string) =>
  apiV1Delete<IResponse<string>>(`admin/${JOB_URL}/${jobName}`)

export const apiJobToggleKeepForAdmin = (jobName: string) =>
  apiV1Put<IResponse<string>>(`admin/operations/keep/${jobName}`)

export const apiJobUnlock = (jobName: string) =>
  apiV1Put<IResponse<string>>('admin/operations/clear/locktime', {
    name: jobName,
  })

export interface JobLockDuration {
  isPermanent: boolean
  days: number
  hours: number
  minutes: number
}

export const apiJobLock = (params: JobLockDuration & { name: string }) =>
  apiV1Put<IResponse<string>>('admin/operations/add/locktime', params)

export const apiJobGetDetail = (jobName: string) =>
  apiV1Get<IResponse<IJupyterDetail>>(`${JOB_URL}/${jobName}/detail`)

export const apiJobGetPods = (jobName: string) =>
  apiV1Get<IResponse<PodDetail[]>>(`${JOB_URL}/${jobName}/pods`)

export const apiJobGetYaml = (jobName: string) =>
  apiV1Get<IResponse<string>>(`${JOB_URL}/${jobName}/yaml`)

export const apiJobGetEvent = (jobName: string) =>
  apiV1Get<IResponse<KubernetesEvent[]>>(`${JOB_URL}/${jobName}/event`)

export const apiJobTemplate = (jobName: string) =>
  apiV1Get<IResponse<string>>(`${JOB_URL}/${jobName}/template`)

export const apiJTaskImageList = (imageTaskType: string) =>
  apiV1Get<IResponse<{ images: ImageInfoResponse[] }>>(`images/available?type=${imageTaskType}`)

export const apiWebIDETokenGet = (jobName: string) =>
  apiV1Get<IResponse<JupyterTokenInfo>>(`${JOB_URL}/${jobName}/secret`)

export const apiJupyterTokenGet = (jobName: string) =>
  apiV1Get<IResponse<JupyterTokenInfo>>(`${JOB_URL}/${jobName}/token`)

// 保存作业快照（适用于 Jupyter 和 Custom 类型作业）
// @Router /v1/vcjobs/{name}/snapshot [post]
export const apiJobSnapshot = (jobName: string) =>
  apiV1Post<IResponse<string>>(`${JOB_URL}/${jobName}/snapshot`)

// 为了向后兼容，保留旧名称但标记为 deprecated
/** @deprecated 请使用 apiJobSnapshot 代替 */
export const apiJupyterSnapshot = apiJobSnapshot

// 开启 SSH 端口
export const apiOpenSSH = (jobName: string) =>
  apiV1Post<IResponse<SSHInfo>>(`${JOB_URL}/${jobName}/ssh`)

// CronJob 状态枚举
export enum CronJobConfigStatus {
  Unknown = 'unknown',
  Suspended = 'suspended',
  Idle = 'idle',
  Running = 'running',
}

export type CronJobConfigStatusType = `${CronJobConfigStatus}`

export const CRONJOB_CONFIG_STATUSES = [
  CronJobConfigStatus.Unknown,
  CronJobConfigStatus.Suspended,
  CronJobConfigStatus.Idle,
  CronJobConfigStatus.Running,
] as const

export interface CronJobConfig {
  name: string
  type: string
  spec: string
  config: object
  status: CronJobConfigStatusType
  executing?: boolean
  entry_id: number
}

export interface CronJobConfigListResp {
  configs: CronJobConfig[]
  total: number
}

export const apiJobScheduleAdmin = () =>
  apiV1Get<IResponse<CronJobConfigListResp>>('admin/operations/cronjob')

export const apiJobScheduleChangeAdmin = (schedule: object) =>
  apiV1Put<IResponse<string>>('admin/operations/cronjob', schedule)

export const CRONJOB_RECORD_STATUSES = [
  'success',
  'running',
  'partial_failure',
  'failed',
  'canceled',
  'unknown',
] as const

export interface CleanupIssue {
  job?: string
  stage: string
  reason: string
}

export interface CleanupActions {
  reminded?: string[] | null
  deleted?: string[] | null
  skipped?: CleanupIssue[]
  failed?: CleanupIssue[]
}

export interface CleanupExecution extends CleanupActions {
  executionId: number
  status: (typeof CRONJOB_RECORD_STATUSES)[number]
  message?: string
}

export const apiAdminRunCleanupPolicy = (name: string) =>
  apiRequest(
    () =>
      apiClient
        .post(`v1/admin/operations/cronjob/${encodeURIComponent(name)}/run`, { timeout: 150_000 })
        .json<IResponse<CleanupExecution>>(),
    undefined,
    'caller'
  )

// Cronjob 执行记录
export interface CronJobRecord {
  ID: number
  createdAt: string
  updatedAt: string
  name: string
  executeTime: string
  status: string
  message: string
  jobData?: CleanupActions & {
    trigger?: 'manual' | 'scheduled' | 'ad_hoc'
    operator?: { userId: number; username: string }
    parameters?: object
    paused?: boolean
    finishedAt?: string
  }
}

export const apiAdminCronJobNameList = () =>
  apiV1Post<IResponse<string[]>>('admin/operations/cronjob/config/name')

export const apiAdminCronJobRecordTimeRange = () =>
  apiV1Post<IResponse<{ startTime: string; endTime: string }>>(
    'admin/operations/cronjob/record/time'
  )

export const apiAdminCronJobRecordPage = (
  params: RemoteTableParams,
  options: { startTime?: string; endTime?: string; scopeNames?: string[] },
  signal?: AbortSignal
) => {
  const searchParams = buildRemoteSearchParams(params)
  if (options.startTime) searchParams.set('start_time', options.startTime)
  if (options.endTime) searchParams.set('end_time', options.endTime)
  for (const name of options.scopeNames ?? []) searchParams.append('scope_name', name)

  return apiV1Get<IResponse<IPage<CronJobRecord>>>('admin/operations/cronjob/record/list', {
    searchParams,
    signal,
  })
}

export interface DeleteCronJobRecordsReq {
  id?: number[]
  startTime?: string
  endTime?: string
}

export const apiAdminCronJobRecordDelete = (param: DeleteCronJobRecordsReq) =>
  apiV1Post<IResponse<{ deleted: string }>>('admin/operations/cronjob/record/delete', param)

// Cronjob 配置状态
export interface GetCronjobConfigStatusReq {
  name: string[]
}

export interface GetCronjobConfigStatusRespItem {
  name: string
  status: CronJobConfigStatusType
  executing?: boolean
  entry_id: number
  scheduled?: boolean
  next_run?: string
  timezone: string
}

export type GetCronjobConfigStatusResp = Record<string, GetCronjobConfigStatusRespItem>

export const apiAdminCronJobConfigStatus = (param: GetCronjobConfigStatusReq) =>
  apiV1Post<IResponse<GetCronjobConfigStatusResp>>('admin/operations/cronjob/config/status', param)
