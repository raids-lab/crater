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
import { useTranslation } from 'react-i18next'

import { ContainerInfo, apiGetPodContainers } from '@/services/api/tool'

import LoadingCircleIcon from '../icon/loading-circle-icon'
import { LogCard, type PodLogSource } from './log-dialog'
import { ContainerSelect, PodNamespacedName, TableCellForm } from './pod-container-dialog'

export default function DetailPageLog({
  namespacedName,
  children,
  appendInfos,
  podDetails,
  source,
}: {
  namespacedName?: PodNamespacedName
  children?: React.ReactNode
  appendInfos?: {
    title: string
    content: React.ReactNode
  }[]
  podDetails?: React.ReactNode
  source?: PodLogSource & { containers: ContainerInfo[] }
}) {
  const { t } = useTranslation()
  const { namespace, name: podName } = namespacedName ?? {}
  const [containerName, setContainerName] = useState('')

  const containersQuery = useQuery({
    queryKey: ['log', 'containers', namespace, podName],
    queryFn: () => apiGetPodContainers(namespace, podName),
    select: (res) => res.data.containers.filter((c) => c.name !== ''),
    enabled: !source && !!namespace && !!podName,
  })
  const containers = source?.containers ?? containersQuery.data ?? []
  const selectedContainer =
    containers.find((container) => container.name === containerName) ??
    containers.find((container) => !container.isInitContainer) ??
    containers[0]

  if (containersQuery.isLoading) {
    return (
      <div className="flex h-[calc(100vh_-_300px)] w-full items-center justify-center">
        <LoadingCircleIcon />
      </div>
    )
  }

  return (
    <div className="grid min-w-0 items-start gap-6 md:grid-cols-[minmax(0,1fr)_minmax(18rem,25%)]">
      <section
        aria-label={t('kthena.runtime.logs')}
        className="order-last h-[clamp(22rem,65dvh,52rem)] min-w-0 md:order-first"
      >
        {namespacedName && selectedContainer ? (
          <LogCard
            key={`${source?.uid ?? `${namespace}/${podName}`}/${selectedContainer.name}`}
            namespacedName={namespacedName}
            selectedContainer={selectedContainer}
            source={source}
          />
        ) : (
          <p className="text-muted-foreground p-4 text-sm">
            {containersQuery.error?.message ?? t('podLogs.noContainers')}
          </p>
        )}
      </section>
      <aside className="min-w-0 space-y-4 md:max-h-[clamp(22rem,65dvh,52rem)] md:overflow-y-auto md:p-1">
        {children}
        {selectedContainer && (
          <>
            {(containers.length > 1 || (!source && !children)) && (
              <ContainerSelect
                currentContainer={selectedContainer}
                setCurrentContainer={(container) => setContainerName(container.name)}
                containers={containers}
              />
            )}
            <fieldset className="border-input min-w-0 rounded-lg border p-4 shadow-xs">
              <legend className="-ml-1 px-2 text-sm font-medium">
                {t(
                  selectedContainer.isInitContainer
                    ? 'podLogs.initContainer'
                    : 'podLogs.containerInfo'
                )}
              </legend>
              <TableCellForm
                namespace={namespace}
                podName={podName}
                selectedContainer={selectedContainer}
                appendInfos={appendInfos}
              />
            </fieldset>
          </>
        )}
        {podDetails}
      </aside>
    </div>
  )
}
