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
// Reference: https://github.com/kubesphere/console/blob/master/packages/shared/src/stores/pod.ts#L187
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { BoxIcon } from 'lucide-react'
import { Fragment, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import { ContainerInfo, apiGetPodContainers } from '@/services/api/tool'

import useNamespacedState from '@/hooks/use-namespaced-state'

import { shortenImageName, shortestImageName } from '@/utils/formatter'

import { cn } from '@/lib/utils'

import ContainerStatusBadge, { ContainerStatus } from '../badge/container-status-badge'
import ResourceBadges from '../badge/resource-badges'
import TipBadge from '../badge/tip-badge'
import { TimeDistance } from '../custom/time-distance'
import LoadingCircleIcon from '../icon/loading-circle-icon'

export interface PodNamespacedName {
  namespace: string
  name: string
}

export type NamespacedName = PodNamespacedName | undefined

export interface PodContainerDialogProps {
  namespacedName: NamespacedName
  setNamespacedName: (namespacedName: NamespacedName) => void
}

export interface PodIngressDialogProps {
  namespacedName: NamespacedName
  setNamespacedName: (namespacedName: NamespacedName) => void
  userName: string
  jobType?: string
}

export function ContainerSelect({
  currentContainer,
  setCurrentContainer,
  containers,
  compact = false,
}: {
  currentContainer: ContainerInfo
  setCurrentContainer: (container: ContainerInfo) => void
  containers: ContainerInfo[]
  compact?: boolean
}) {
  const { t } = useTranslation()
  return (
    <Select
      value={currentContainer.name}
      onValueChange={(name) => {
        const container = containers.find((container) => container.name === name)
        if (container) {
          setCurrentContainer(container)
        } else {
          toast.error(t('podLogs.noContainers'))
        }
      }}
    >
      <SelectTrigger
        aria-label={t('podLogs.selectContainer')}
        className={cn('min-w-0', compact ? 'max-w-full' : 'h-14 w-full data-[size=default]:h-14')}
      >
        <SelectValue placeholder={t('podLogs.selectContainer')} />
      </SelectTrigger>
      <SelectContent>
        {containers.map((container) => (
          <SelectItem key={container.name} value={container.name}>
            {compact ? (
              <span className="font-mono" title={container.image}>
                {container.name}
              </span>
            ) : (
              <div className="text-muted-foreground flex items-center gap-3">
                <div
                  className={cn(
                    'flex size-8 items-center justify-center rounded-full font-normal',
                    {
                      'bg-primary/15': !container.isInitContainer,
                      'bg-purple-500/15': container.isInitContainer,
                    }
                  )}
                >
                  <BoxIcon
                    className={cn('size-5', {
                      'text-primary': !container.isInitContainer,
                      'text-purple-500': container.isInitContainer,
                    })}
                  />
                </div>
                <div className="flex flex-col items-start gap-0.5">
                  <p className="text-foreground">{container.name}</p>
                  <p className="truncate font-mono text-xs" data-description>
                    {shortestImageName(container.image)}
                  </p>
                </div>
              </div>
            )}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

export const TableCellForm = ({
  namespace,
  podName,
  selectedContainer,
  appendInfos,
}: {
  namespace?: string
  podName?: string
  selectedContainer: ContainerInfo
  appendInfos?: {
    title: string
    content: React.ReactNode
  }[]
}) => {
  const { t } = useTranslation()
  const containerStatus: ContainerStatus = useMemo(() => {
    if (selectedContainer.state.running) {
      return ContainerStatus.Running
    } else if (selectedContainer.state.terminated) {
      return ContainerStatus.Terminated
    } else {
      return ContainerStatus.Waiting
    }
  }, [selectedContainer])

  return (
    <div className="grid grid-cols-1 content-start gap-2 px-1 text-sm sm:grid-cols-3 sm:gap-4">
      <p className="text-muted-foreground">{t('podLogs.state')}</p>
      <div className="group flex flex-row items-center justify-start gap-1 sm:col-span-2">
        <ContainerStatusBadge containerStatus={containerStatus} />
      </div>
      <p className="text-muted-foreground">{t('podLogs.name')}</p>
      <p className="font-mono break-all sm:col-span-2">{selectedContainer.name}</p>
      <p className="text-muted-foreground">{t('podLogs.image')}</p>
      <p
        className="overflow-hidden font-mono break-words whitespace-normal sm:col-span-2"
        title={selectedContainer.image}
      >
        {shortenImageName(selectedContainer.image)}
      </p>
      {appendInfos?.map((info, index) => (
        <Fragment key={index}>
          <div className="text-muted-foreground">{info.title}</div>
          <div className="font-mono break-all whitespace-normal sm:col-span-2">{info.content}</div>
        </Fragment>
      ))}
      {!!selectedContainer.resources && (
        <>
          <div className="text-muted-foreground">{t('kthena.detail.requestedResources')}</div>
          <div className="sm:col-span-2">
            <ResourceBadges
              namespace={namespace}
              podName={podName}
              resources={selectedContainer.resources}
            />
          </div>
        </>
      )}
      <div className="text-muted-foreground">{t('podLogs.restarts')}</div>
      <div className="font-mono sm:col-span-2">{selectedContainer.restartCount}</div>
      {selectedContainer.state.terminated && (
        <>
          <div className="text-muted-foreground">{t('podLogs.exitCode')}</div>
          <div className="font-mono sm:col-span-2">
            {selectedContainer.state.terminated.exitCode}
          </div>
          <div className="text-muted-foreground">{t('podLogs.exitReason')}</div>
          <div className="font-mono break-all whitespace-normal sm:col-span-2">
            {selectedContainer.state.terminated.reason}
          </div>
          {!!selectedContainer.state.terminated.message && (
            <>
              <div className="text-muted-foreground">{t('podLogs.exitMessage')}</div>
              <div className="font-mono break-all whitespace-normal sm:col-span-2">
                {selectedContainer.state.terminated.message}
              </div>
            </>
          )}
          <div className="text-muted-foreground">{t('podLogs.startedAt')}</div>
          <div className="sm:col-span-2">
            <TimeDistance date={selectedContainer.state.terminated.startedAt} />
          </div>
          <div className="text-muted-foreground">{t('podLogs.finishedAt')}</div>
          <div className="sm:col-span-2">
            <TimeDistance date={selectedContainer.state.terminated.finishedAt} />
          </div>
        </>
      )}
      {selectedContainer.state.waiting && (
        <>
          {!!selectedContainer.state.waiting.reason && (
            <>
              <div className="text-muted-foreground">{t('podLogs.waitReason')}</div>
              <div className="font-mono break-all whitespace-normal sm:col-span-2">
                {selectedContainer.state.waiting.reason}
              </div>
            </>
          )}
          {!!selectedContainer.state.waiting.message && (
            <>
              <div className="text-muted-foreground">{t('podLogs.waitMessage')}</div>
              <div className="font-mono break-all whitespace-normal sm:col-span-2">
                {selectedContainer.state.waiting.message}
              </div>
            </>
          )}
        </>
      )}
    </div>
  )
}

function Content({
  namespacedName,
  ActionComponent,
}: {
  namespacedName?: PodNamespacedName
  ActionComponent: React.ComponentType<{
    namespacedName: PodNamespacedName
    selectedContainer: ContainerInfo
  }>
}) {
  const { namespace, name: podName } = namespacedName ?? {}
  const queryClient = useQueryClient()

  const [selectedContainer, setSelectedContainer] = useState<ContainerInfo | undefined>()

  const { data: containers } = useQuery({
    queryKey: ['log', 'containers', namespace, podName],
    queryFn: () => apiGetPodContainers(namespace, podName),
    select: (res) => res.data.containers.filter((c) => c.name !== ''),
    enabled: !!namespace && !!podName,
  })

  useEffect(() => {
    for (const container of containers || []) {
      if (!container.isInitContainer) {
        setSelectedContainer((prev) => {
          return prev || container
        })
        void queryClient.invalidateQueries({ queryKey: ['logtext'] })
        break
      }
    }
  }, [containers, queryClient])

  return (
    <>
      {!containers || !selectedContainer ? (
        <div className="flex h-[calc(100vh_-190px)] w-full items-center justify-center">
          <LoadingCircleIcon />
        </div>
      ) : (
        <div className="grid h-[calc(100vh_-190px)] w-full min-w-0 gap-6 md:grid-cols-3 xl:grid-cols-4">
          {namespacedName && selectedContainer && (
            <ActionComponent
              namespacedName={namespacedName}
              selectedContainer={selectedContainer}
            />
          )}
          <div className="space-y-4">
            <ContainerSelect
              currentContainer={selectedContainer}
              setCurrentContainer={setSelectedContainer}
              containers={containers}
            />
            <fieldset className="border-input hidden h-[calc(100vh_-264px)] max-h-full gap-6 overflow-y-auto rounded-lg border p-4 shadow-xs md:grid">
              <legend className="-ml-1 px-2 text-sm font-medium">
                {selectedContainer.isInitContainer ? '初始化容器' : '容器信息'}
              </legend>
              <TableCellForm
                namespace={namespace}
                podName={podName}
                selectedContainer={selectedContainer}
              />
            </fieldset>
          </div>
        </div>
      )}
    </>
  )
}

export function PodContainerDialog({
  // props
  namespacedName,
  setNamespacedName,
  ActionComponent,
  type,
}: PodContainerDialogProps & {
  ActionComponent: React.ComponentType<{
    namespacedName: PodNamespacedName
    selectedContainer: ContainerInfo
  }>
  type: 'shell' | 'log'
}) {
  const [isOpen, setIsOpen] = useNamespacedState(namespacedName, setNamespacedName)

  return (
    <Dialog open={isOpen} onOpenChange={setIsOpen} modal={true}>
      <DialogContent
        className="h-[calc(100vh_-2rem)] w-[calc(100vw_-2rem)] max-w-[calc(100vw_-2rem)] gap-5 sm:h-[calc(100vh_-104px)] sm:w-[calc(100vw_-104px)] sm:max-w-full"
        onOpenAutoFocus={(e) => e.preventDefault()}
        onEscapeKeyDown={(e) => {
          // 当类型为 shell 时，阻止 ESC 关闭对话框
          if (type === 'shell') {
            e.preventDefault()
          }
        }}
        // onPointerDownOutside={(e) => {
        //   // 当类型为 shell 时，阻止点击外部关闭对话框
        //   if (type === "shell") {
        //     toast.warning("请使用右上角关闭按钮，手动关闭终端");
        //     e.preventDefault();
        //   }
        // }}
      >
        <DialogHeader>
          <DialogTitle className="flex flex-row items-center gap-1.5 font-semibold">
            <span className="font-mono">{namespacedName?.name}</span>
            <TipBadge title={type} className="uppercase" />
          </DialogTitle>
        </DialogHeader>
        <Content namespacedName={namespacedName} ActionComponent={ActionComponent} />
      </DialogContent>
    </Dialog>
  )
}
