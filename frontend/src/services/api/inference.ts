import { apiV1Delete, apiV1Get, apiV1Post } from '../client'
import { IResponse } from '../types'

export interface KthenaService {
  name: string
  servedModel: string
  phase: string
  createdAt: string
  desiredReplicas: number
  readyReplicas?: number
  totalResources: Record<string, string>
  queue: string
  access?: { modelName: string; proxyBaseURL: string }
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

export const apiGetKthenaService = (name: string) =>
  apiV1Get<IResponse<KthenaService>>(deployments + '/' + encodeURIComponent(name))

export const apiCreateKthenaService = (request: SingleNodeServingRequest) =>
  apiV1Post<IResponse<{ name: string }>>(deployments, request)

export const apiStopKthenaService = (name: string) =>
  apiV1Post<IResponse<string>>(deployments + '/' + encodeURIComponent(name) + '/stop')

export const apiDeleteKthenaService = (name: string) =>
  apiV1Delete<IResponse<string>>(deployments + '/' + encodeURIComponent(name))
