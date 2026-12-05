import { apiV1Delete, apiV1Get, apiV1Post } from '../client'
import { IResponse } from '../types'

export interface KthenaService {
  id: string
  platformModelId: number
  name: string
  servedModel: string
  phase: string
  createdAt: string
  desiredReplicas: number
  readyReplicas?: number
  totalResources: Record<string, string>
  queue: string
  access?: { modelName: string; routeId: string; proxyBaseURL: string }
  diagnostics?: { reason: string; message: string }[]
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

export const apiListKthenaServices = () => apiV1Get<IResponse<KthenaService[]>>(deployments)

export const apiGetKthenaService = (id: string) =>
  apiV1Get<IResponse<KthenaService>>(deployments + '/' + encodeURIComponent(id))

export const apiCreateKthenaService = (request: SingleNodeServingRequest) =>
  apiV1Post<IResponse<{ id: string; name: string }>>(deployments, request)

export const apiStopKthenaService = (id: string) =>
  apiV1Post<IResponse<string>>(deployments + '/' + encodeURIComponent(id) + '/stop')

export const apiDeleteKthenaService = (id: string) =>
  apiV1Delete<IResponse<string>>(deployments + '/' + encodeURIComponent(id))
