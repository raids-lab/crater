// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { QueryClient, queryOptions } from '@tanstack/react-query'

import { ContainerInfo, apiGetPodContainerLog, apiGetPodContainers } from '@/services/api/tool'

import { REFETCH_INTERVAL } from '@/lib/constants'

import type { PodNamespacedName } from './pod-container-dialog'

export const podContainersQueryOptions = (namespace?: string, podName?: string) =>
  queryOptions({
    queryKey: ['log', 'containers', namespace, podName] as const,
    queryFn: ({ signal }) => apiGetPodContainers(namespace, podName, signal),
  })

export const podLogQueryKey = ({ namespace, name }: PodNamespacedName, containerName: string) =>
  ['logtext', namespace, name, containerName] as const

export function podLogQueryOptions(
  client: QueryClient,
  pod: PodNamespacedName,
  container: ContainerInfo,
  {
    tailLines,
    timestamps,
    streaming,
  }: { tailLines: number; timestamps: boolean; streaming: boolean }
) {
  const containersKey = podContainersQueryOptions(pod.namespace, pod.name).queryKey
  return queryOptions({
    queryKey: [...podLogQueryKey(pod, container.name), tailLines, timestamps] as const,
    queryFn: async ({ queryKey: [, namespace, podName, name, lines, showTimestamps], signal }) => {
      // Use the shared container query so the status panel and the log request see the same state.
      const { data } = await client.fetchQuery(podContainersQueryOptions(namespace, podName))
      signal.throwIfAborted()
      const current = data.containers.find((item) => item.name === name)
      if (!current?.state.running && !current?.state.terminated) return ''

      const response = await apiGetPodContainerLog(
        namespace,
        podName,
        name,
        { tailLines: lines, timestamps: showTimestamps, follow: false, previous: false },
        signal
      )
      return response.data ?? ''
    },
    enabled:
      !!(container.state.running || container.state.terminated) &&
      !!pod.namespace &&
      !!pod.name &&
      !!container.name &&
      !!tailLines,
    refetchInterval: (query) => {
      const current = client
        .getQueryData(containersKey)
        ?.data.containers.find((item) => item.name === container.name)
      return !streaming &&
        current?.state.running &&
        (query.state.status === 'error' || !query.state.data)
        ? REFETCH_INTERVAL
        : false
    },
  })
}
