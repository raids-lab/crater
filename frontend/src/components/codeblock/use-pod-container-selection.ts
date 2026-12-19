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

import { ContainerInfo } from '@/services/api/tool'
import {
  type PodQueryScope,
  podContainersQueryOptions,
  podReadPollInterval,
} from '@/services/query/pod'

import { REFETCH_INTERVAL } from '@/lib/constants'

function findSelectedContainer(
  containers: ContainerInfo[] | undefined,
  name: string | undefined,
  allowInitFallback: boolean
) {
  return (
    containers?.find((container) => container.name === name) ??
    containers?.find((container) => container.name && !container.isInitContainer) ??
    (allowInitFallback ? containers?.find((container) => container.name) : undefined)
  )
}

export function usePodContainerSelection(
  namespace?: string,
  podName?: string,
  {
    watchStartup = true,
    allowInitFallback = true,
    account,
  }: {
    watchStartup?: boolean
    allowInitFallback?: boolean
    account?: PodQueryScope
  } = {}
) {
  const [selection, setSelection] = useState<{
    namespace?: string
    podName?: string
    name: string
    scope?: string
  }>()
  const name =
    selection?.namespace === namespace &&
    selection?.podName === podName &&
    selection?.scope === account?.scope
      ? selection?.name
      : undefined

  const {
    data: containers,
    error,
    isFetching,
    refetch,
  } = useQuery({
    ...podContainersQueryOptions(namespace, podName, account),
    select: (response) => response.data.containers.filter((container) => container.name),
    enabled: !!namespace && !!podName && (!account || !!account.scope),
    refetchInterval: (query) => {
      if (!watchStartup) return false
      if (query.state.status === 'error') {
        return podReadPollInterval(query.state)
      }
      // Even a completed Init Container needs discovery to continue until an app container appears.
      const container = findSelectedContainer(query.state.data?.data.containers, name, false)
      const appContainer = container?.isInitContainer
        ? findSelectedContainer(query.state.data?.data.containers, undefined, false)
        : container
      return appContainer?.state.running || appContainer?.state.terminated
        ? false
        : REFETCH_INTERVAL
    },
  })

  return {
    containers,
    error,
    isFetching,
    refetch,
    selectedContainer: findSelectedContainer(containers, name, allowInitFallback),
    setSelectedContainer: (container: ContainerInfo) =>
      setSelection({ namespace, podName, name: container.name, scope: account?.scope }),
  }
}
