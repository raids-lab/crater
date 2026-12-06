import { apiV1Delete, apiV1Get, apiV1Post } from '../client'
import { IResponse } from '../types'
import type { ContainerInfo } from './tool'

export interface KthenaService {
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
  queue: string
  access?: { modelName: string; routeId: string; proxyBaseURL: string }
  diagnostics?: { reason: string; level: string; message: string }[]
  history?: {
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
    instances: { name: string; ready: boolean; podNames: string[] }[]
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

const deployments = 'kthena/inference-services'

export const kthenaPodPath = (id: string, name: string) =>
  `${deployments}/${encodeURIComponent(id)}/pods/${encodeURIComponent(name)}`

export const apiKthenaEvents = (id: string, signal?: AbortSignal) =>
  apiV1Get<IResponse<KthenaEvent[]>>(`${deployments}/${encodeURIComponent(id)}/events`, { signal })

export const apiKthenaPodMetrics = (
  id: string,
  pod: Pick<KthenaPod, 'name' | 'uid'>,
  signal?: AbortSignal
) =>
  apiV1Get<IResponse<KthenaPodMetrics | null>>(`${kthenaPodPath(id, pod.name)}/metrics`, {
    searchParams: { uid: pod.uid },
    signal,
  })

export const apiKthenaPodStatistics = (id: string, uid: string, signal?: AbortSignal) =>
  apiV1Get<IResponse<KthenaPodStatistics | null>>(
    `${deployments}/${encodeURIComponent(id)}/statistics`,
    { searchParams: { uid }, signal, timeout: 120_000 }
  )

export const apiListKthenaServices = () => apiV1Get<IResponse<KthenaService[]>>(deployments)

export const apiGetKthenaService = (id: string) =>
  apiV1Get<IResponse<KthenaService>>(deployments + '/' + encodeURIComponent(id))

export const apiCreateKthenaService = (request: SingleNodeServingRequest) =>
  apiV1Post<IResponse<{ id: string; name: string }>>(deployments, request)

export const apiStopKthenaService = (id: string) =>
  apiV1Post<IResponse<string>>(deployments + '/' + encodeURIComponent(id) + '/stop')

export const apiDeleteKthenaService = (id: string) =>
  apiV1Delete<IResponse<string>>(deployments + '/' + encodeURIComponent(id))
