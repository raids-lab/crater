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
import { Event as KubernetesEvent } from 'kubernetes-types/core/v1'
import { ContainerState, ContainerStateTerminated } from 'kubernetes-types/core/v1'

import { apiClient, apiRequest, apiV1Delete, apiV1Get, apiV1Post } from '@/services/client'

import { IResponse } from '../types'

export type TerminatedState = ContainerStateTerminated

export interface PodIdentity {
  podUID: string
  deploymentUID: string
}

export interface PodDiagnostic {
  text: string
  fetchedAt: string
  eventsUnavailable: boolean
  eventsIncomplete: boolean
  eventsTruncated: boolean
}

interface PodDeletion {
  operationStatus: 'EvictionAccepted' | 'AlreadyTerminating'
  alreadyTerminating: boolean
}

const podPath = (admin: boolean, namespace: string, podName: string) =>
  `v1/${admin ? 'admin/' : ''}namespaces/${encodeURIComponent(namespace)}/pods/${encodeURIComponent(podName)}`

const describePod =
  (admin: boolean) =>
  (namespace: string, podName: string, identity: PodIdentity, signal?: AbortSignal) =>
    apiRequest(
      () =>
        apiClient
          .get(`${podPath(admin, namespace, podName)}/describe`, {
            searchParams: { podUID: identity.podUID, deploymentUID: identity.deploymentUID },
            signal,
            retry: 0,
            cache: 'no-store',
          })
          .json<IResponse<PodDiagnostic>>(),
      undefined,
      'caller'
    )

const deletePod =
  (admin: boolean) =>
  (namespace: string, podName: string, identity: PodIdentity, signal?: AbortSignal) =>
    apiRequest(
      () =>
        apiClient
          .delete(podPath(admin, namespace, podName), {
            searchParams: { podUID: identity.podUID, deploymentUID: identity.deploymentUID },
            signal,
            retry: 0,
          })
          .json<IResponse<PodDeletion>>(),
      undefined,
      'caller'
    )

export const apiGetPodDescribe = describePod(false)
export const apiAdminGetPodDescribe = describePod(true)
export const apiDeletePod = deletePod(false)
export const apiAdminDeletePod = deletePod(true)

export interface ContainerInfo {
  name: string
  image: string
  state: ContainerState
  node: string
  resources?: Record<string, string>
  restartCount: number
  isInitContainer: boolean
}

export interface ContainerStatusResponse {
  containers: ContainerInfo[]
}

export const apiGetPodContainers = (namespace?: string, podName?: string) =>
  apiV1Get<IResponse<ContainerStatusResponse>>(`namespaces/${namespace}/pods/${podName}/containers`)

export const apiGetPodEvents = (namespace?: string, podName?: string) =>
  apiV1Get<IResponse<KubernetesEvent[]>>(`namespaces/${namespace}/pods/${podName}/events`)

export interface PodContainerLogQueryReq {
  timestamps: boolean
  follow: boolean
  previous: boolean
  tailLines?: number
}

export const apiGetPodContainerLog = (
  namespace?: string,
  podName?: string,
  containerName?: string,
  query?: PodContainerLogQueryReq
) => {
  return apiV1Get<IResponse<string>>(
    `namespaces/${namespace}/pods/${podName}/containers/${containerName}/log`,
    {
      searchParams: { ...query },
    }
  )
}

export interface PodIngress {
  name: string
  port: number
  prefix: string
}

export interface PodIngressMgr {
  name: string
  port: number
}

export interface PodIngressesList {
  ingresses: PodIngress[]
}

export const apiGetPodIngresses = (namespace: string, podName: string) =>
  apiV1Get<IResponse<PodIngressesList>>(`namespaces/${namespace}/pods/${podName}/ingresses`)

export const apiCreatePodIngress = (
  namespace: string,
  podName: string,
  ingressMgr: PodIngressMgr
) =>
  apiV1Post<IResponse<PodIngress>>(`namespaces/${namespace}/pods/${podName}/ingresses`, ingressMgr)

export const apiDeletePodIngress = (
  namespace: string,
  podName: string,
  ingressMgr: PodIngressMgr
) => apiV1Delete<IResponse<string>>(`namespaces/${namespace}/pods/${podName}/ingresses`, ingressMgr)

export interface PodNodeport {
  name: string
  containerPort: number
  address: string
  nodePort: number
}

export interface PodNodeportMgr {
  name: string
  containerPort: number
}

export interface PodNodeportsList {
  nodeports: PodNodeport[]
}

export const apiGetPodNodeports = (namespace: string, podName: string) =>
  apiV1Get<IResponse<PodNodeportsList>>(`namespaces/${namespace}/pods/${podName}/nodeports`)

export const apiCreatePodNodeport = (
  namespace: string,
  podName: string,
  nodeportMgr: PodNodeportMgr
) =>
  apiV1Post<IResponse<PodIngress>>(`namespaces/${namespace}/pods/${podName}/nodeports`, nodeportMgr)

export const apiDeletePodNodeport = (
  namespace: string,
  podName: string,
  nodeportMgr: PodNodeportMgr
) =>
  apiV1Delete<IResponse<string>>(`namespaces/${namespace}/pods/${podName}/nodeports`, nodeportMgr)
