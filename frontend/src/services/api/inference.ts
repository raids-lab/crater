import { apiV1Delete, apiV1Get, apiV1Post, apiV1Put } from '../client'
import { IResponse } from '../types'
import type { ContainerInfo } from './tool'

export interface DeploymentResources {
  quotaResources?: Record<string, string> | null
  allocatedResources?: Record<string, string>
}

export interface DeploymentRow extends DeploymentResources {
  id: string
  phase: string
  canManage: boolean
}

export interface CallableDeployment {
  id: string
  name: string
  servedModel: string
  phase: string
  endpoint: string
}

export interface KthenaService extends DeploymentResources {
  shared: boolean
  shareable: boolean
  maxRuntimeMinutes: number
  runtimeStartedAt?: string
  runtimeDeadline?: string
  stopRequestedAt?: string
  stopActor?: string
  stopReason?: 'owner' | 'administrator' | 'runtime_limit'
  id: string
  platformModelId: number
  name: string
  owner: string
  userInfo: { username: string; nickname: string }
  servedModel: string
  phase: string
  createdAt: string
  desiredReplicas: number
  readyReplicas?: number
  totalResources: Record<string, string>
  instanceResources?: Record<string, string>
  account?: string
  queue: string
  access?: { modelName: string; routeId?: string; proxyBaseURL: string }
  diagnostics?: { reason: string; level: string; message: string }[]
  billedPoints?: number
  history?: {
    settlementBlocked?: boolean
    billedPoints: number
    meteredPods: number
    podSeconds: number
    firstPodStartedAt?: string
    lastPodEndedAt?: string
    lastSettledAt?: string
    podRuns?: KthenaPodRun[]
  }
  historyUnavailable?: boolean
  pods?: KthenaPod[]
  runtimeGroups?: KthenaRuntimeGroup[]
  configuration?: {
    engine: string
    roles: {
      name: string
      image: string
      instances: number
      nodesPerInstance: number
      tensorParallel: number
    }[]
  }
}

export interface KthenaPodRun {
  uid: string
  startedAt: string
  endedAt: string
}

type KthenaMetricSummary = { average?: number; peak?: number }

export interface KthenaPodStatistics {
  podName: string
  from: string
  to: string
  cpuCores?: KthenaMetricSummary
  memoryMiB?: KthenaMetricSummary
  gpuUtilization?: KthenaMetricSummary
  gpuMemoryMiB?: KthenaMetricSummary
}

export interface KthenaPod {
  uid: string
  name: string
  namespace: string
  ip?: string
  nodeName?: string
  group: string
  role: string
  instance: string
  entry: boolean
  ready: boolean
  phase: string
  podReady?: boolean
  stage: string
  reason?: string
  message?: string
  resources: Record<string, string>
  containers: (ContainerInfo & { ready: boolean })[]
  createdAt: string
}

export interface KthenaRuntimeGroup {
  name: string
  ready: boolean
  roles: {
    name: string
    desiredInstances: number
    readyInstances: number
  }[]
}

export interface KthenaEvent {
  id: string
  type: string
  reason: string
  message: string
  lastTimestamp: string
  reportingComponent?: string
  involvedObject: { name?: string; kind?: string }
}

export interface KthenaPodMetrics {
  from: string
  to: string
  cpuCores?: number
  memoryMiB?: number
  gpuUtilization?: number
  gpuMemoryMiB?: number
}

export interface SingleNodeServingRequest {
  name: string
  platformModelId: number
  cpu: number
  memoryGiB: number
  gpuCount: number
  gpuModel: string
}

const deployments = (admin = false) =>
  admin ? 'admin/kthena/inference-services' : 'kthena/inference-services'

const deploymentPath = (id: string, admin = false) =>
  `${deployments(admin)}/${encodeURIComponent(id)}`

export const kthenaPodPath = (id: string, name: string, admin = false) =>
  `${deploymentPath(id, admin)}/pods/${encodeURIComponent(name)}`

export const apiKthenaEvents = (id: string, signal?: AbortSignal, admin = false) =>
  apiV1Get<IResponse<KthenaEvent[]>>(`${deploymentPath(id, admin)}/events`, { signal })

export const apiKthenaPodMetrics = (
  id: string,
  pod: Pick<KthenaPod, 'name' | 'uid'>,
  signal?: AbortSignal,
  admin = false
) =>
  apiV1Get<IResponse<KthenaPodMetrics | null>>(`${kthenaPodPath(id, pod.name, admin)}/metrics`, {
    searchParams: { uid: pod.uid },
    signal,
  })

export const apiKthenaPodStatistics = (
  id: string,
  uid: string,
  signal?: AbortSignal,
  admin = false
) =>
  apiV1Get<IResponse<KthenaPodStatistics | null>>(`${deploymentPath(id, admin)}/statistics`, {
    searchParams: { uid },
    signal,
    timeout: 120_000,
  })

export const apiListKthenaServices = (admin = false) =>
  apiV1Get<IResponse<KthenaService[]>>(deployments(admin))

export const apiListSharedKthenaServices = () =>
  apiV1Get<IResponse<CallableDeployment[]>>('kthena/shared-services')

export const apiGetKthenaService = (id: string, admin = false) =>
  apiV1Get<IResponse<KthenaService>>(deploymentPath(id, admin))

export const apiCreateKthenaService = (request: SingleNodeServingRequest) =>
  apiV1Post<IResponse<{ id: string; name: string }>>(deployments(), request)

export const apiStopKthenaService = (id: string, admin = false) =>
  apiV1Post<IResponse<string>>(`${deploymentPath(id, admin)}/stop`)

export const apiDeleteKthenaService = (id: string, admin = false) =>
  apiV1Delete<IResponse<string>>(deploymentPath(id, admin))

export const apiSetKthenaSharing = (id: string, shared: boolean) =>
  apiV1Put<IResponse<string>>(`${deploymentPath(id, true)}/sharing`, { shared })
