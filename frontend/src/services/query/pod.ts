// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { QueryClient, queryOptions } from '@tanstack/react-query'
import { HTTPError, TimeoutError } from 'ky'

import { type ContainerInfo, apiGetPodContainerLog, apiGetPodContainers } from '@/services/api/tool'
import { getApiErrorData } from '@/services/client'
import {
  ERROR_GATEWAY_TIMEOUT,
  ERROR_K8S_RESOURCE_NOT_FOUND,
  ERROR_K8S_SERVICE_ERROR,
  ERROR_RESOURCE_STATUS_ERROR,
  ERROR_SERVICE_UNAVAILABLE,
  ERROR_TOO_MANY_REQUESTS,
} from '@/services/error_code'
import { LEGACY_ERROR_NOT_SPECIFIED } from '@/services/error_code_legacy'

import { REFETCH_INTERVAL } from '@/lib/constants'

import { accountListQueryOptions } from './account-list-scope'

export interface PodQueryScope {
  scope: string | undefined
  isCurrentScope: () => boolean
}

export interface PodNamespacedName {
  namespace: string
  name: string
}

export interface PodLogSnapshot {
  encoded: string
  fromFinalRead: boolean
}

interface PodReadState {
  status: string
  error: unknown
  errorUpdateCount?: number
}

export function podReadPollInterval(state: PodReadState, allowNotReady = false) {
  if (state.status !== 'error') return REFETCH_INTERVAL
  const { error, errorUpdateCount = 1 } = state
  const code = getApiErrorData(error)?.code
  let retry: boolean
  let ambiguous = false
  if (code != null && code !== LEGACY_ERROR_NOT_SPECIFIED) {
    ambiguous = code === ERROR_K8S_SERVICE_ERROR
    retry =
      ambiguous ||
      code === ERROR_K8S_RESOURCE_NOT_FOUND ||
      code === ERROR_TOO_MANY_REQUESTS ||
      code === ERROR_SERVICE_UNAVAILABLE ||
      code === ERROR_GATEWAY_TIMEOUT ||
      (allowNotReady && code === ERROR_RESOURCE_STATUS_ERROR)
  } else if (error instanceof HTTPError) {
    const { status } = error.response
    ambiguous = status === 500
    retry = ambiguous || [404, 408, 429, 502, 503, 504].includes(status)
  } else {
    retry = error instanceof TypeError || error instanceof TimeoutError
  }

  if (!retry || (ambiguous && errorUpdateCount >= 5)) return false
  return REFETCH_INTERVAL * Math.min(Math.max(errorUpdateCount, 1), 3)
}

export const podContainersQueryOptions = (
  namespace?: string,
  podName?: string,
  account?: PodQueryScope
) =>
  queryOptions({
    ...accountListQueryOptions(
      ['log', 'containers', namespace, podName, account?.scope],
      account?.isCurrentScope ?? (() => true),
      (signal) => apiGetPodContainers(namespace, podName, signal)
    ),
    retry: false,
  })

export function isWaitingToRestart(container?: ContainerInfo) {
  return !!(
    container?.state.waiting &&
    (container.state.waiting.reason === 'CrashLoopBackOff' || container.restartCount > 0)
  )
}

export function canReadContainerLogs(container?: ContainerInfo) {
  return !!(
    container?.state.running ||
    container?.state.terminated ||
    isWaitingToRestart(container)
  )
}

export function podLogQueryOptions(
  client: QueryClient,
  pod: PodNamespacedName,
  container: ContainerInfo,
  {
    tailLines,
    timestamps,
    streaming,
    terminal = false,
    account,
  }: {
    tailLines: number
    timestamps: boolean
    streaming: boolean
    terminal?: boolean
    account?: PodQueryScope
  }
) {
  const containers = podContainersQueryOptions(pod.namespace, pod.name, account)
  const final = terminal || !!container.state.terminated
  const refreshFinalStatus = terminal && !container.state.terminated
  const logKey = [
    'logtext',
    pod.namespace,
    pod.name,
    container.name,
    account?.scope,
    tailLines,
    timestamps,
  ] as const
  const runningKey = [...logKey, false] as const
  const queryKey = [...logKey, final] as const
  const read = async (signal: AbortSignal) => {
    const { data } = await client.fetchQuery({
      ...containers,
      ...(refreshFinalStatus ? { staleTime: 0 } : {}),
    })
    signal.throwIfAborted()
    const current = data.containers.find((item) => item.name === container.name)
    const saved = client.getQueryData<PodLogSnapshot>(queryKey) ?? {
      encoded: '',
      fromFinalRead: false,
    }
    // The final key owns the read even when a running query discovered termination itself.
    if (!canReadContainerLogs(current) || (!final && current?.state.terminated)) return saved

    const response = await apiGetPodContainerLog(
      pod.namespace,
      pod.name,
      container.name,
      { tailLines, timestamps, follow: false, previous: isWaitingToRestart(current) },
      signal,
      'caller'
    )
    return response.data ? { encoded: response.data, fromFinalRead: final } : saved
  }
  return queryOptions({
    ...accountListQueryOptions(queryKey, account?.isCurrentScope ?? (() => true), read),
    enabled:
      (!account || !!account.scope) &&
      (final || canReadContainerLogs(container)) &&
      !!pod.namespace &&
      !!pod.name &&
      !!container.name &&
      !!tailLines,
    initialData: () => (final ? client.getQueryData<PodLogSnapshot>(runningKey) : undefined),
    initialDataUpdatedAt: 0,
    retry: false,
    retryOnMount: !final,
    refetchOnMount: (query) =>
      !final || (query.state.dataUpdateCount === 0 && query.state.errorUpdateCount === 0),
    refetchOnWindowFocus: !final,
    refetchOnReconnect: !final,
    refetchInterval: (query) => {
      if (streaming || final) return false
      const current = client
        .getQueryData(containers.queryKey)
        ?.data.containers.find((item) => item.name === container.name)
      if (!canReadContainerLogs(current) || current?.state.terminated) return false
      return query.state.status === 'error' || !query.state.data?.encoded
        ? podReadPollInterval(query.state, true)
        : false
    },
  })
}
