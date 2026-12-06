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

import { cn } from '@/lib/utils'

import ContainerStatusBadge, { ContainerStatus } from '../badge/container-status-badge'
import LoadingCircleIcon from '../icon/loading-circle-icon'
import { LogCard, type PodLogSource } from './log-dialog'
import { ContainerSelect, PodNamespacedName, TableCellForm } from './pod-container-dialog'

export default function DetailPageLog({
  namespacedName,
  children,
  appendInfos,
  source,
}: {
  namespacedName?: PodNamespacedName
  children?: React.ReactNode
  appendInfos?: {
    title: string
    content: React.ReactNode
  }[]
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

  if (source && selectedContainer && namespacedName) {
    const { name, image, state, restartCount } = selectedContainer
    const status = state.running
      ? ContainerStatus.Running
      : state.terminated
        ? ContainerStatus.Terminated
        : ContainerStatus.Waiting
    const reason = state.waiting?.reason || state.terminated?.reason
    const message = state.waiting?.message || state.terminated?.message
    return (
      <div className="grid min-w-0 items-start gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(17rem,27%)]">
        <section
          className="order-last h-[clamp(22rem,65dvh,52rem)] min-w-0 lg:order-first"
          aria-label={t('kthena.runtime.logs')}
        >
          <LogCard
            key={`${source.uid}/${name}`}
            namespacedName={namespacedName}
            selectedContainer={selectedContainer}
            source={source}
          />
        </section>
        <aside className="min-w-0 space-y-4">
          {children}
          <fieldset className="border-input min-w-0 space-y-3 rounded-lg border p-4 shadow-xs">
            <legend className="-ml-1 px-2 text-sm font-medium">{t('podLogs.containerInfo')}</legend>
            <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-sm">
              {containers.length > 1 ? (
                <ContainerSelect
                  currentContainer={selectedContainer}
                  containers={containers}
                  setCurrentContainer={(container) => setContainerName(container.name)}
                  compact
                />
              ) : (
                <span title={image} className="font-mono wrap-anywhere">
                  {name}
                </span>
              )}
              <ContainerStatusBadge containerStatus={status} />
            </div>
            <p className="text-muted-foreground text-sm">
              {t('podLogs.restarts')}{' '}
              <span className="text-foreground tabular-nums">{restartCount}</span>
            </p>
            {(reason || message || state.terminated) && (
              <p className="text-muted-foreground text-sm wrap-anywhere">
                {[
                  reason,
                  message,
                  state.terminated && `${t('podLogs.exitCode')} ${state.terminated.exitCode}`,
                ]
                  .filter(Boolean)
                  .join(' · ')}
              </p>
            )}
          </fieldset>
        </aside>
      </div>
    )
  }

  return (
    <>
      {containersQuery.isLoading ? (
        <div className="flex h-[calc(100vh_-_300px)] w-full items-center justify-center">
          <LoadingCircleIcon />
        </div>
      ) : !selectedContainer ? (
        <p className="text-muted-foreground p-4 text-sm">
          {containersQuery.error?.message ?? t('podLogs.noContainers')}
        </p>
      ) : (
        <div className="grid h-[calc(100vh_-_300px)] w-full gap-6 md:grid-cols-3 xl:grid-cols-4">
          {namespacedName && (
            <LogCard
              key={`${namespace}/${podName}/${selectedContainer.name}`}
              namespacedName={namespacedName}
              selectedContainer={selectedContainer}
            />
          )}
          <div className="space-y-4">
            {children ?? (
              <ContainerSelect
                currentContainer={selectedContainer}
                setCurrentContainer={(container) => setContainerName(container.name)}
                containers={containers}
              />
            )}
            <fieldset
              className={cn(
                'border-input hidden max-h-full gap-6 overflow-y-auto rounded-lg border p-4 shadow-xs md:grid',
                children ? 'h-[calc(100vh_-350px)]' : 'h-[calc(100vh_-374px)]'
              )}
            >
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
          </div>
        </div>
      )}
    </>
  )
}
