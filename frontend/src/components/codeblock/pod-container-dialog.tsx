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
import { BoxIcon } from 'lucide-react'
import { Fragment, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import { ContainerInfo } from '@/services/api/tool'
import { getApiErrorData } from '@/services/client'

import useNamespacedState from '@/hooks/use-namespaced-state'

import { shortenImageName, shortestImageName } from '@/utils/formatter'

import { cn } from '@/lib/utils'

import ContainerStatusBadge, { ContainerStatus } from '../badge/container-status-badge'
import ResourceBadges from '../badge/resource-badges'
import TipBadge from '../badge/tip-badge'
import { TimeDistance } from '../custom/time-distance'
import LoadingCircleIcon from '../icon/loading-circle-icon'
import { usePodContainerSelection } from './use-pod-container-selection'

export interface PodNamespacedName {
  namespace: string
  name: string
}

export type NamespacedName = PodNamespacedName | undefined

export interface PodContainerDialogProps {
  namespacedName: NamespacedName
  setNamespacedName: (namespacedName: NamespacedName) => void
}

export interface PodContainerActionProps {
  namespacedName: PodNamespacedName
  selectedContainer: ContainerInfo
  watchStartup?: boolean
  containerError?: Error | null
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
}: {
  currentContainer: ContainerInfo
  setCurrentContainer: (container: ContainerInfo) => void
  containers: ContainerInfo[]
}) {
  return (
    <Select
      value={currentContainer.name}
      onValueChange={(name) => {
        const container = containers.find((container) => container.name === name)
        if (container) {
          setCurrentContainer(container)
        } else {
          toast.error('Container not found.')
        }
      }}
    >
      <SelectTrigger className="h-14 w-full data-[size=default]:h-14">
        <SelectValue placeholder="请选择 Container" />
      </SelectTrigger>
      <SelectContent>
        {containers.map((container) => (
          <SelectItem key={container.name} value={container.name}>
            <div className="text-muted-foreground flex items-center gap-3">
              <div
                className={cn('flex size-8 items-center justify-center rounded-full font-normal', {
                  'bg-primary/15': !container.isInitContainer,
                  'bg-purple-500/15': container.isInitContainer,
                })}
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
      <p className="text-muted-foreground">状态</p>
      <div className="group flex flex-row items-center justify-start gap-1 sm:col-span-2">
        <ContainerStatusBadge containerStatus={containerStatus} />
      </div>
      <p className="text-muted-foreground">名称</p>
      <p className="font-mono break-all sm:col-span-2">{selectedContainer.name}</p>
      <p className="text-muted-foreground">镜像</p>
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
          <div className="text-muted-foreground">申请资源</div>
          <div className="sm:col-span-2">
            <ResourceBadges
              namespace={namespace}
              podName={podName}
              resources={selectedContainer.resources}
              showEdit={true}
            />
          </div>
        </>
      )}
      <div className="text-muted-foreground">重启次数</div>
      <div className="font-mono sm:col-span-2">{selectedContainer.restartCount}</div>
      {selectedContainer.state.terminated && (
        <>
          <div className="text-muted-foreground">退出代码</div>
          <div className="font-mono sm:col-span-2">
            {selectedContainer.state.terminated.exitCode}
          </div>
          <div className="text-muted-foreground">退出原因</div>
          <div className="font-mono break-all whitespace-normal sm:col-span-2">
            {selectedContainer.state.terminated.reason}
          </div>
          {!!selectedContainer.state.terminated.message && (
            <>
              <div className="text-muted-foreground">退出消息</div>
              <div className="font-mono break-all whitespace-normal sm:col-span-2">
                {selectedContainer.state.terminated.message}
              </div>
            </>
          )}
          <div className="text-muted-foreground">开始时间</div>
          <div className="sm:col-span-2">
            <TimeDistance date={selectedContainer.state.terminated.startedAt} />
          </div>
          <div className="text-muted-foreground">结束时间</div>
          <div className="sm:col-span-2">
            <TimeDistance date={selectedContainer.state.terminated.finishedAt} />
          </div>
        </>
      )}
      {selectedContainer.state.waiting && (
        <>
          {!!selectedContainer.state.waiting.reason && (
            <>
              <div className="text-muted-foreground">等待原因</div>
              <div className="font-mono break-all whitespace-normal sm:col-span-2">
                {selectedContainer.state.waiting.reason}
              </div>
            </>
          )}
          {!!selectedContainer.state.waiting.message && (
            <>
              <div className="text-muted-foreground">等待消息</div>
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

export function PodContainerLoadState({
  className,
  error,
  isFetching,
  onRefresh,
}: {
  className?: string
  error: Error | null
  isFetching: boolean
  onRefresh?: () => void
}) {
  const { t } = useTranslation()
  const errorMessage = getApiErrorData(error)?.msg
  return (
    <div className={cn('flex w-full flex-col items-center justify-center gap-3', className)}>
      {error ? (
        <p role="alert" className="text-muted-foreground text-sm">
          {t('jobs.logs.containerLoadError')}
          {errorMessage && <span className="block">{errorMessage}</span>}
        </p>
      ) : (
        <LoadingCircleIcon />
      )}
      {onRefresh && (
        <Button type="button" variant="outline" size="sm" disabled={isFetching} onClick={onRefresh}>
          {t(error ? 'dataList.retry' : 'jobs.logs.refreshContainers')}
        </Button>
      )}
    </div>
  )
}

function Content({
  namespacedName,
  ActionComponent,
  watchStartup,
  allowInitFallback,
}: {
  namespacedName?: PodNamespacedName
  watchStartup: boolean
  allowInitFallback: boolean
  ActionComponent: React.ComponentType<PodContainerActionProps>
}) {
  const { namespace, name: podName } = namespacedName ?? {}
  const { containers, selectedContainer, setSelectedContainer, error, isFetching, refetch } =
    usePodContainerSelection(namespace, podName, { watchStartup, allowInitFallback })

  return (
    <>
      {!containers || !selectedContainer ? (
        <PodContainerLoadState
          className="h-[calc(100vh_-190px)]"
          error={error}
          isFetching={isFetching}
          onRefresh={namespace && podName ? () => void refetch() : undefined}
        />
      ) : (
        <div className="grid h-[calc(100vh_-190px)] w-full min-w-0 gap-6 md:grid-cols-3 xl:grid-cols-4">
          {namespacedName && selectedContainer && (
            <ActionComponent
              namespacedName={namespacedName}
              selectedContainer={selectedContainer}
              watchStartup={watchStartup}
              containerError={error}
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
  watchStartup = true,
}: PodContainerDialogProps & {
  ActionComponent: React.ComponentType<PodContainerActionProps>
  type: 'shell' | 'log'
  watchStartup?: boolean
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
        <Content
          namespacedName={namespacedName}
          ActionComponent={ActionComponent}
          watchStartup={type === 'log' && watchStartup}
          allowInitFallback={type === 'log'}
        />
      </DialogContent>
    </Dialog>
  )
}
