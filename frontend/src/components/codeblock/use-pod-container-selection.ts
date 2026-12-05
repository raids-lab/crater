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
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'

import { ContainerInfo, apiGetPodContainers } from '@/services/api/tool'

import { REFETCH_INTERVAL } from '@/lib/constants'

export const podContainersQueryKey = (namespace?: string, podName?: string) =>
  ['log', 'containers', namespace, podName] as const

function findSelectedContainer(containers: ContainerInfo[] | undefined, name?: string) {
  return (
    containers?.find((container) => container.name === name) ??
    containers?.find((container) => container.name && !container.isInitContainer)
  )
}

export function usePodContainerSelection(
  namespace?: string,
  podName?: string,
  pollUntilReady = true
) {
  const [selection, setSelection] = useState<{
    namespace?: string
    podName?: string
    name: string
  }>()
  const name =
    selection?.namespace === namespace && selection?.podName === podName
      ? selection?.name
      : undefined

  const { data: containers } = useQuery({
    queryKey: podContainersQueryKey(namespace, podName),
    queryFn: () => apiGetPodContainers(namespace, podName),
    select: (response) => response.data.containers.filter((container) => container.name),
    enabled: !!namespace && !!podName,
    refetchInterval: (query) => {
      if (!pollUntilReady || query.state.status === 'error') return false
      const container = findSelectedContainer(query.state.data?.data.containers, name)
      return !container || container.state.waiting ? REFETCH_INTERVAL : false
    },
  })

  return {
    containers,
    selectedContainer: findSelectedContainer(containers, name),
    setSelectedContainer: (container: ContainerInfo) =>
      setSelection({ namespace, podName, name: container.name }),
  }
}
