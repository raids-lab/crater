// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { QueryClient, queryOptions } from '@tanstack/react-query'

import { ContainerInfo, apiGetPodContainerLog, apiGetPodContainers } from '@/services/api/tool'
import { canRetryPodRead } from '@/services/query/pod'

import { REFETCH_INTERVAL } from '@/lib/constants'

import type { PodNamespacedName } from './pod-container-dialog'

export const podContainersQueryOptions = (namespace?: string, podName?: string) =>
  queryOptions({
    queryKey: ['log', 'containers', namespace, podName] as const,
    queryFn: ({ signal }) => apiGetPodContainers(namespace, podName, signal),
    retry: false,
  })

export const podLogQueryKey = ({ namespace, name }: PodNamespacedName, containerName: string) =>
  ['logtext', namespace, name, containerName] as const

export function canReadContainerLogs(container: ContainerInfo | undefined) {
  return !!(
    container?.state.running ||
    container?.state.terminated ||
    (container?.state.waiting &&
      (container.state.waiting.reason === 'CrashLoopBackOff' || container.restartCount > 0))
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
    watchStartup = true,
  }: { tailLines: number; timestamps: boolean; streaming: boolean; watchStartup?: boolean }
) {
  const containersKey = podContainersQueryOptions(pod.namespace, pod.name).queryKey
  const terminated = !!container.state.terminated
  return queryOptions({
    queryKey: [...podLogQueryKey(pod, container.name), tailLines, timestamps, terminated] as const,
    queryFn: async ({
      queryKey: [, namespace, podName, name, lines, showTimestamps, finalRead],
      signal,
    }) => {
      // Use the shared container query so the status panel and the log request see the same state.
      const { data } = await client.fetchQuery(podContainersQueryOptions(namespace, podName))
      signal.throwIfAborted()
      const current = data.containers.find((item) => item.name === name)
      // When any observer reports termination, the final query owns the next log read.
      if (!canReadContainerLogs(current) || !!current?.state.terminated !== finalRead) return ''

      const response = await apiGetPodContainerLog(
        namespace,
        podName,
        name,
        { tailLines: lines, timestamps: showTimestamps, follow: false, previous: false },
        signal,
        'caller'
      )
      return response.data ?? ''
    },
    enabled:
      canReadContainerLogs(container) &&
      !!pod.namespace &&
      !!pod.name &&
      !!container.name &&
      !!tailLines,
    retry: false,
    refetchInterval: (query) => {
      if (!watchStartup || streaming || terminated) return false
      if (query.state.status === 'error' && !canRetryPodRead(query.state.error)) return false

      const current = client
        .getQueryData(containersKey)
        ?.data.containers.find((item) => item.name === container.name)
      return canReadContainerLogs(current) &&
        !current?.state.terminated &&
        (query.state.status === 'error' || !query.state.data)
        ? REFETCH_INTERVAL
        : false
    },
  })
}
