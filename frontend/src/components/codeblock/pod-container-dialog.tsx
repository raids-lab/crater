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
import { useQuery } from '@tanstack/react-query'
import { BoxIcon } from 'lucide-react'
import { Fragment, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import NodeBadges from '@/components/badge/node-badges'
import PodPhaseLabel from '@/components/badge/pod-phase-badge'
import TooltipCopy from '@/components/label/tooltop-copy'

import { ContainerInfo, apiGetPodContainers } from '@/services/api/tool'

import useNamespacedState from '@/hooks/use-namespaced-state'

import { shortenImageName, shortestImageName } from '@/utils/formatter'
import { convertKResourceToResource } from '@/utils/resource'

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
  allowResourceEdit?: boolean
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
  setCurrentContainer: (name: string) => void
  containers: ContainerInfo[]
}) {
  const { t } = useTranslation()
  return (
    <Select value={currentContainer.name} onValueChange={setCurrentContainer}>
      <SelectTrigger
        aria-label={t('podLogs.selectContainer')}
        className="h-14 w-full min-w-0 data-[size=default]:h-14"
      >
        <SelectValue placeholder={t('podLogs.selectContainer')} />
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
              <div className="flex min-w-0 flex-col items-start gap-0.5">
                <p className="text-foreground max-w-full truncate">{container.name}</p>
                <p className="max-w-full truncate font-mono text-xs" data-description>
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

type Field = readonly [label: string, content: React.ReactNode]

export function PodDetailFields({
  fields,
  columns,
}: {
  fields: readonly (Field | false | undefined)[]
  columns?: string
}) {
  return (
    <dl
      className={cn(
        'grid text-sm',
        columns ?? 'grid-cols-[minmax(6rem,1fr)_minmax(0,1.4fr)] gap-x-2 gap-y-1.5 px-1'
      )}
    >
      {fields.map((field) => {
        if (!field) return null
        const [label, content] = field
        return (
          <div key={label} className={columns ? 'min-w-0 space-y-1' : 'contents'}>
            <dt className="text-muted-foreground min-w-0 wrap-anywhere">{label}</dt>
            <dd className="min-w-0 wrap-anywhere">{content}</dd>
          </div>
        )
      })}
    </dl>
  )
}

function CopyableRuntimeValue({ value, label = value }: { value: string; label?: string }) {
  const { t } = useTranslation()
  return (
    <Popover>
      <PopoverTrigger asChild>
        <button
          type="button"
          className="hover:text-primary block max-w-full truncate text-left font-mono underline decoration-dotted underline-offset-2"
          title={value}
        >
          {label}
        </button>
      </PopoverTrigger>
      <PopoverContent
        align="end"
        className="max-h-[min(22rem,70dvh)] w-[min(24rem,calc(100vw-2rem))] overflow-y-auto p-3"
      >
        <TooltipCopy
          name={value}
          copyMessage={t('podLogs.copied')}
          showIcon
          className="max-w-full text-left font-mono text-sm wrap-anywhere [&>svg]:shrink-0"
        />
      </PopoverContent>
    </Popover>
  )
}

const runtimeMessage = (message: string) =>
  message.length > 160 ? <CopyableRuntimeValue value={message} /> : message

function TableCellForm({
  selectedContainer,
  sharedRequests,
  resizeTarget,
}: {
  selectedContainer: ContainerInfo
  sharedRequests: boolean
  resizeTarget?: PodNamespacedName
}) {
  const { t } = useTranslation()
  const { name, image, resources, restartCount, state } = selectedContainer
  const status = state.running
    ? ContainerStatus.Running
    : state.terminated
      ? ContainerStatus.Terminated
      : ContainerStatus.Waiting
  const { terminated, waiting } = state
  const problem = terminated ?? waiting
  const fields: (Field | false | undefined)[] = [
    [t('podLogs.state'), <ContainerStatusBadge containerStatus={status} />],
    [t('podLogs.name'), <span className="font-mono">{name}</span>],
    [
      t('podLogs.image'),
      image ? <CopyableRuntimeValue value={image} label={shortenImageName(image)} /> : '—',
    ],
    !!resources &&
      Object.keys(resources).length > 0 && [
        t(sharedRequests ? 'podLogs.sharedRequests' : 'podLogs.containerRequests'),
        <ResourceBadges
          resources={resources}
          namespace={resizeTarget?.namespace}
          podName={resizeTarget?.name}
          showEdit={!!resizeTarget && !selectedContainer.isInitContainer}
        />,
      ],
    [t('podLogs.restarts'), restartCount],
    terminated && [t('podLogs.exitCode'), terminated.exitCode],
    !!terminated?.startedAt && [
      t('podLogs.startedAt'),
      <TimeDistance date={terminated.startedAt} />,
    ],
    !!terminated?.finishedAt && [
      t('podLogs.finishedAt'),
      <TimeDistance date={terminated.finishedAt} />,
    ],
    !!problem?.reason && [
      t(terminated ? 'podLogs.exitReason' : 'podLogs.waitReason'),
      problem.reason,
    ],
    !!problem?.message && [
      t(terminated ? 'podLogs.exitMessage' : 'podLogs.waitMessage'),
      runtimeMessage(problem.message),
    ],
  ]

  return <PodDetailFields fields={fields} />
}

export type PodContainerPanelProps = {
  namespacedName?: PodNamespacedName
  children?: React.ReactNode
  pod?: {
    phase: string
    ready?: boolean
    podReady?: boolean
    terminating?: boolean
    stage?: string
    nodeName?: string
    ip?: string
    createdAt?: string
    resources?: Record<string, string>
    reason?: string
    message?: string
  }
  instanceFields?: React.ComponentProps<typeof PodDetailFields>['fields']
  allowResourceEdit?: boolean
  suppliedContainers?: ContainerInfo[]
  renderContainer: (props: {
    namespacedName: PodNamespacedName
    selectedContainer: ContainerInfo
  }) => React.ReactNode
  dialog?: boolean
}

export function PodContainerPanel({
  namespacedName,
  children,
  pod,
  instanceFields,
  suppliedContainers,
  allowResourceEdit = false,
  renderContainer,
  dialog = false,
}: PodContainerPanelProps) {
  const { t } = useTranslation()
  const { namespace, name: podName } = namespacedName ?? {}
  const [containerName, setContainerName] = useState('')

  const containersQuery = useQuery({
    queryKey: ['log', 'containers', namespace, podName],
    queryFn: () => apiGetPodContainers(namespace, podName),
    select: (res) => res.data.containers.filter((c) => c.name !== ''),
    enabled: !suppliedContainers && !!namespace && !!podName,
  })
  const containers = suppliedContainers ?? containersQuery.data ?? []
  const selectedContainer =
    containers.find((container) => container.name === containerName) ??
    containers.find((container) => !container.isInitContainer) ??
    containers[0]

  const podRequests = Object.entries(pod?.resources ?? {})
  const containerRequests = selectedContainer?.resources
  const sharedRequests =
    !!containerRequests &&
    podRequests.length > 0 &&
    Object.keys(containerRequests).length === podRequests.length &&
    podRequests.every(([key, value]) => {
      const amount = convertKResourceToResource(key, value)
      return (
        containerRequests[key] === value ||
        (amount !== undefined && amount === convertKResourceToResource(key, containerRequests[key]))
      )
    })
  const effectiveReady = pod?.terminating ? false : pod?.ready
  const rawReady = pod?.podReady ?? pod?.ready
  const containerProblem = selectedContainer?.state.waiting ?? selectedContainer?.state.terminated
  const problem = [
    pod?.reason !== containerProblem?.reason && pod?.reason,
    pod?.message !== containerProblem?.message && pod?.message,
  ]
    .filter(Boolean)
    .join(' · ')

  return (
    <div className="grid min-w-0 items-start gap-6 md:grid-cols-3 xl:grid-cols-4">
      <section
        aria-label={t('podLogs.containerInfo')}
        className={cn(
          'min-w-0 md:col-span-2 xl:col-span-3',
          dialog
            ? 'h-[max(18rem,calc(100dvh-13rem))]'
            : 'h-[max(18rem,min(calc(100dvh-300px),calc(100cqh-1rem)))]'
        )}
      >
        {namespacedName && selectedContainer ? (
          <Fragment key={`${namespace}/${podName}/${selectedContainer.name}`}>
            {renderContainer({ namespacedName, selectedContainer })}
          </Fragment>
        ) : containersQuery.isLoading ? (
          <div className="flex h-full items-center justify-center">
            <LoadingCircleIcon />
          </div>
        ) : (
          <p className="text-muted-foreground p-4 text-sm">
            {containersQuery.error?.message ?? t('podLogs.noContainers')}
          </p>
        )}
      </section>
      <aside className="min-w-0 space-y-3">
        {children}
        {(namespacedName || selectedContainer) && (
          <fieldset className="border-input min-w-0 space-y-3 rounded-lg border p-3 shadow-xs">
            <legend className="-ml-1 px-2 text-sm font-medium">{t('podLogs.instanceInfo')}</legend>
            {namespacedName && (
              <section className="space-y-2">
                <h3 className="text-sm font-medium">Pod</h3>
                <PodDetailFields
                  fields={[
                    [t('podLogs.name'), <CopyableRuntimeValue value={namespacedName.name} />],
                    [t('kthena.runtime.namespace'), namespace],
                    ...(pod
                      ? ([
                          [
                            t('kthena.runtime.column.nodename'),
                            pod.nodeName ? <NodeBadges nodes={[pod.nodeName]} /> : '—',
                          ],
                          [
                            t('kthena.runtime.column.ip'),
                            pod.ip ? <TooltipCopy name={pod.ip} className="font-mono" /> : '—',
                          ],
                          [
                            t('podLogs.state'),
                            <PodPhaseLabel
                              podPhase={pod.phase}
                              nodeName={pod.nodeName}
                              terminating={pod.terminating}
                            />,
                          ],
                          !!pod.terminating && [
                            t('podLogs.podPhase'),
                            <PodPhaseLabel podPhase={pod.phase} />,
                          ],
                          effectiveReady !== undefined && [
                            t('podLogs.podReadiness'),
                            t(effectiveReady ? 'kthena.runtime.stage.ready' : 'podLogs.notReady'),
                          ],
                          rawReady !== undefined &&
                            rawReady !== effectiveReady && [
                              t('podLogs.readyCondition'),
                              rawReady ? 'True' : 'False',
                            ],
                          !!pod.stage && [
                            t('podLogs.lifecycle'),
                            t(`kthena.runtime.stage.${pod.stage}`, { defaultValue: pod.stage }),
                          ],
                          !!pod.createdAt && [
                            t('kthena.table.createdAt'),
                            <TimeDistance date={pod.createdAt} />,
                          ],
                          !sharedRequests &&
                            podRequests.length > 0 && [
                              t('podLogs.podRequests'),
                              <ResourceBadges resources={pod.resources} />,
                            ],
                        ] satisfies (Field | false)[])
                      : []),
                    ...(instanceFields ?? []),
                  ]}
                />
                {problem && (
                  <p role="status" className="text-muted-foreground px-1 text-sm wrap-anywhere">
                    {runtimeMessage(problem)}
                  </p>
                )}
              </section>
            )}
            {selectedContainer && (
              <section className="space-y-2 border-t pt-2">
                <h3 className="text-sm font-medium">
                  {t(
                    selectedContainer.isInitContainer
                      ? 'podLogs.initContainer'
                      : 'podLogs.containerInfo'
                  )}
                </h3>
                {(containers.length > 1 || dialog) && (
                  <ContainerSelect
                    currentContainer={selectedContainer}
                    setCurrentContainer={setContainerName}
                    containers={containers}
                  />
                )}
                <TableCellForm
                  selectedContainer={selectedContainer}
                  sharedRequests={sharedRequests}
                  resizeTarget={allowResourceEdit && !pod?.terminating ? namespacedName : undefined}
                />
              </section>
            )}
          </fieldset>
        )}
      </aside>
    </div>
  )
}

export function PodContainerDialog({
  namespacedName,
  setNamespacedName,
  allowResourceEdit,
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
        className="h-[calc(100dvh-2rem)] w-[calc(100vw-2rem)] max-w-[calc(100vw-2rem)] auto-rows-max gap-5 overflow-y-auto sm:h-[calc(100dvh-104px)] sm:w-[calc(100vw-104px)] sm:max-w-full"
        onOpenAutoFocus={(e) => e.preventDefault()}
        onEscapeKeyDown={(e) => {
          // 当类型为 shell 时，阻止 ESC 关闭对话框
          if (type === 'shell') {
            e.preventDefault()
          }
        }}
      >
        <DialogHeader>
          <DialogTitle className="flex flex-row items-center gap-1.5 font-semibold">
            <span className="min-w-0 font-mono wrap-anywhere">{namespacedName?.name}</span>
            <TipBadge title={type} className="uppercase" />
          </DialogTitle>
        </DialogHeader>
        {namespacedName && (
          <PodContainerPanel
            key={`${namespacedName.namespace}/${namespacedName.name}`}
            namespacedName={namespacedName}
            allowResourceEdit={allowResourceEdit}
            renderContainer={(props) => <ActionComponent {...props} />}
            dialog
          />
        )}
      </DialogContent>
    </Dialog>
  )
}
