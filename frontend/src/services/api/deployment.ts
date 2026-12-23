// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { apiV1Delete, apiV1Get, apiV1Post, apiV1Put } from '@/services/client'
import type { IResponse } from '@/services/types'

export interface DeploymentCapabilities {
  nodePortMin?: number
  nodePortMax?: number
  enabled: boolean
  billingActive: boolean
  billingExempt: boolean
  canCreate: boolean
  reason: string
}
export interface Probe {
  type: 'HTTPGet' | 'TCPSocket'
  port: number
  path?: string
  initialDelaySeconds?: number
  periodSeconds?: number
  timeoutSeconds?: number
  failureThreshold?: number
  successThreshold?: number
}
export interface DeploymentTemplate {
  shmSize?: string
  image: string
  resources: Record<string, string>
  archs?: string[]
  haMode?: 'preferred' | 'required'
  nodeSelector?: Record<string, string>
  commandMode?: 'image' | 'custom'
  command?: string[]
  args?: string[]
  useCraterStartScript?: boolean
  terminationGracePeriodSeconds?: number
  env?: { name: string; value: string }[]
  volumeMounts?: ({ mountPath: string } & (
    | { type: 1; subPath: string; datasetID?: 0 }
    | { type: 2; datasetID: number; subPath?: '' }
  ))[]
  readinessProbe?: Probe
  livenessProbe?: Probe
  startupProbe?: Probe
}
export interface DeploymentPort {
  name: string
  port: number
  exposure: 'ClusterIP' | 'Ingress' | 'NodePort'
  host?: string
  nodePort?: number
}
export interface Endpoint extends DeploymentPort {
  service: string
}
export interface Revision {
  revision: number
  name: string
  image: string
}
export interface DeploymentConfig {
  template: DeploymentTemplate
  strategy:
    | { type: 'RollingUpdate'; maxSurge: string; maxUnavailable: string }
    | { type: 'Recreate' }
  network: { ports: DeploymentPort[]; pdb: boolean }
}
export interface Version {
  resourceVersion: string
}
export interface Deployment extends Version {
  name: string
  replicas: number
  strategy: DeploymentConfig['strategy']
  network: { ports: DeploymentPort[] | null; pdb: boolean }
  namespace: string
  uid: string
  instanceId: string
  userID: number
  accountID: number
  queue: string
  paused: boolean
  rolling: boolean
  actualReplicas: number
  readyReplicas: number
  updatedReplicas: number
  reconcileHealth: 'Ready' | 'Degraded'
  reason?: string
  endpoints: Endpoint[] | null
  pods: string[]
  image: string
}
export interface PodInfo {
  uid?: string
  describable?: boolean
  deletable?: boolean
  createdAt: string
  ready: boolean
  deleting: boolean
  isCurrent?: boolean
}
export interface DeploymentDetail extends Deployment {
  template?: DeploymentTemplate
  currentRevision?: number
  revisions?: Revision[]
  podPhases?: Record<string, string>
  podInfo?: Record<string, PodInfo>
  events?: { type: string; reason: string; time: string; count: number }[]
  eventsUnavailable?: boolean
}
export type CreateDeployment = DeploymentConfig & { name: string; replicas: number }
export type UpdateDeployment = DeploymentConfig & Version
export type UpdateDeploymentNetwork = Version & Pick<DeploymentConfig, 'network'>
type Result = IResponse<DeploymentDetail>
const item = (name: string) => `deployments/${encodeURIComponent(name)}`
const remove = (path: string, resourceVersion: string) =>
  apiV1Delete<IResponse<string>>(`${path}?${new URLSearchParams({ resourceVersion })}`)

export const apiGetDeploymentCapabilities = () =>
  apiV1Get<IResponse<DeploymentCapabilities>>('deployments/capabilities')
export const apiListDeployments = () => apiV1Get<IResponse<Deployment[]>>('deployments')
export const apiCreateDeployment = (input: CreateDeployment) =>
  apiV1Post<Result>('deployments', input)
export const apiGetDeployment = (name: string) => apiV1Get<Result>(item(name))
export const apiUpdateDeployment = (name: string, input: UpdateDeployment) =>
  apiV1Put<Result>(item(name), input)
export const apiUpdateDeploymentNetwork = (name: string, input: UpdateDeploymentNetwork) =>
  apiV1Put<Result>(item(name), input)
export const apiDeleteDeployment = (name: string, version: string) => remove(item(name), version)
export const apiScaleDeployment = (name: string, input: Version & { replicas: number }) =>
  apiV1Put<Result>(`${item(name)}/scale`, input)
export const apiRestartDeployment = (name: string, input: Version) =>
  apiV1Post<Result>(`${item(name)}/restart`, input)
export const apiPauseDeployment = (name: string, input: Version & { paused: boolean }) =>
  apiV1Put<Result>(`${item(name)}/pause`, input)
export const apiListDeploymentRevisions = (name: string) =>
  apiV1Get<IResponse<Revision[]>>(`${item(name)}/revisions`)
export const apiRollbackDeployment = (name: string, input: Version & { revision: number }) =>
  apiV1Post<Result>(`${item(name)}/rollback`, input)

export const apiAdminListDeployments = () => apiV1Get<IResponse<Deployment[]>>('admin/deployments')
export const apiAdminGetDeployment = (name: string) => apiV1Get<Result>(`admin/${item(name)}`)
export const apiAdminDeleteDeployment = (name: string, version: string) =>
  remove(`admin/${item(name)}`, version)
