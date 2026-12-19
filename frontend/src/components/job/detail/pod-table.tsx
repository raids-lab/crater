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
import { UseQueryResult } from '@tanstack/react-query'
import { ColumnDef } from '@tanstack/react-table'
import { useAtomValue } from 'jotai'
import { EthernetPort, GaugeIcon, LogsIcon, SquareTerminalIcon, TerminalIcon } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Sheet, SheetContent, SheetHeader, SheetTitle } from '@/components/ui/sheet'

import NodeBadges from '@/components/badge/node-badges'
import PodPhaseLabel, { podPhases } from '@/components/badge/pod-phase-badge'
import ResourceBadges from '@/components/badge/resource-badges'
import TooltipButton from '@/components/button/tooltip-button'
import DetailPageLog from '@/components/codeblock/detail-page-log'
import LogDialog from '@/components/codeblock/log-dialog'
import { NamespacedName } from '@/components/codeblock/pod-container-dialog'
import TerminalDialog from '@/components/codeblock/terminal-dialog'
import TooltipCopy from '@/components/label/tooltop-copy'
import GrafanaIframe from '@/components/layout/embed/grafana-iframe'
import Nothing from '@/components/placeholder/nothing'
import { DataTable } from '@/components/query-table'
import { DataTableColumnHeader } from '@/components/query-table/column-header'
import { DataTableToolbarConfig } from '@/components/query-table/toolbar'

import { type JobType, type PodDetail, isSingleJob } from '@/services/api/vcjob'
import { getApiErrorData } from '@/services/client'

import { configGrafanaJobAtom } from '@/utils/store/config'

import PodIngressDialog from './ingress'

interface PodTableProps {
  query: UseQueryResult<PodDetail[]>
  userName: string
  jobType?: JobType
  terminal: boolean
}

const isPodFinished = (pod?: PodDetail) => pod?.phase === 'Succeeded' || pod?.phase === 'Failed'

const getHeader = (key: string): string => {
  switch (key) {
    case 'name':
      return 'Pod 名称'
    case 'namespace':
      return '命名空间'
    case 'nodename':
      return '节点'
    case 'ip':
      return '内网 IP'
    case 'port':
      return '端口'
    case 'resource':
      return '申请资源'
    case 'phase':
      return '状态'
    default:
      return key
  }
}

const toolbarConfig: DataTableToolbarConfig = {
  filterInput: {
    placeholder: '搜索 Pod 名称',
    key: 'name',
  },
  filterOptions: [
    {
      key: 'phase',
      title: '状态',
      option: podPhases,
    },
  ],
  getHeader: getHeader,
}

const getPodMonitorUrl = (baseURL: string, pod: PodDetail) => {
  return `${baseURL}?orgId=1&refresh=5s&var-node_name=${pod.nodename}&var-pod_name=${pod.name}&var-gpu=All&from=now-15m&to=now`
}

const PodInfo = ({
  pod,
  setShowTerminal,
  setShowIngress,
  terminal,
}: {
  pod: PodDetail
  setShowTerminal: (namespacedName: NamespacedName) => void
  setShowIngress: (namespacedName: NamespacedName) => void
  terminal: boolean
}) => {
  return (
    <DetailPageLog
      namespacedName={{
        name: pod.name,
        namespace: pod.namespace,
      }}
      terminal={terminal}
      appendInfos={[
        {
          title: '内网 IP',
          content: <TooltipCopy name={pod.ip} className="font-mono" />,
        },
        {
          title: '节点',
          content: <NodeBadges nodes={[pod.nodename]} />,
        },
      ]}
      children={
        <div className="grid h-8 grid-cols-2 gap-2">
          <TooltipButton
            variant="outline"
            className="cursor-pointer"
            disabled={pod.phase !== 'Running'}
            onClick={() => {
              setShowTerminal({
                namespace: pod.namespace,
                name: pod.name,
              })
            }}
            tooltipContent="网页终端"
          >
            <SquareTerminalIcon className="text-primary size-4" />
            网页终端
          </TooltipButton>
          <TooltipButton
            variant="outline"
            className="cursor-pointer"
            disabled={pod.phase !== 'Running'}
            onClick={() => {
              setShowIngress({
                namespace: pod.namespace,
                name: pod.name,
              })
            }}
            tooltipContent="外部访问"
          >
            <EthernetPort className="text-primary size-4" />
            外部访问
          </TooltipButton>
        </div>
      }
    />
  )
}

export const PodTable = ({ query, userName, jobType, terminal }: PodTableProps) => {
  const { t } = useTranslation()
  const [showLog, setShowLog] = useState<NamespacedName>()
  const [showTerminal, setShowTerminal] = useState<NamespacedName>()
  const [showIngress, setShowIngress] = useState<NamespacedName>()
  const [showMonitor, setShowMonitor] = useState(false)
  const grafanaJob = useAtomValue(configGrafanaJobAtom)
  const [grafanaUrl, setGrafanaUrl] = useState<string>('')

  const columns: ColumnDef<PodDetail>[] = useMemo(
    () => [
      {
        accessorKey: 'name',
        header: ({ column }) => <DataTableColumnHeader column={column} title={getHeader('name')} />,
        cell: ({ row }) => {
          const pod = row.original
          return pod.name ? (
            <TooltipButton
              name={pod.name}
              tooltipContent={`查看 Pod 监控`}
              className="text-foreground hover:text-primary cursor-pointer font-mono hover:no-underline"
              variant="link"
              onClick={() => {
                setGrafanaUrl(getPodMonitorUrl(grafanaJob.pod, pod))
                setShowMonitor(true)
              }}
            >
              {pod.name}
            </TooltipButton>
          ) : (
            '---'
          )
        },
      },
      {
        accessorKey: 'phase',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('phase')} />
        ),
        cell: ({ row }) => (
          <PodPhaseLabel podPhase={row.getValue('phase')} nodeName={row.original.nodename} />
        ),
        filterFn: (row, id, value) => {
          return (value as string[]).includes(row.getValue(id))
        },
      },
      {
        accessorKey: 'ip',
        header: ({ column }) => <DataTableColumnHeader column={column} title={getHeader('ip')} />,
        cell: ({ row }) => <TooltipCopy name={row.getValue('ip')} className="font-mono" />,
        enableSorting: false,
      },
      {
        accessorKey: 'nodename',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('nodename')} />
        ),
        cell: ({ row }) => <NodeBadges nodes={[row.getValue('nodename')]} />,
      },
      {
        accessorKey: 'resource',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('resource')} />
        ),
        cell: ({ row }) => (
          <div className="flex flex-row gap-1">
            <ResourceBadges resources={row.getValue('resource')} />
          </div>
        ),
      },
      {
        id: 'actions',
        header: '',
        cell: ({ row }) => {
          const pod = row.original
          return (
            <div className="flex items-center space-x-1.5">
              <TooltipButton
                variant="outline"
                size="icon"
                className="h-8 w-8"
                disabled={pod.phase !== 'Running'}
                onClick={() => {
                  setShowTerminal({
                    namespace: pod.namespace,
                    name: pod.name,
                  })
                }}
                tooltipContent="网页终端"
              >
                <TerminalIcon className="text-primary size-4" />
              </TooltipButton>

              <TooltipButton
                variant="outline"
                size="icon"
                className="h-8 w-8"
                disabled={pod.phase !== 'Running'}
                onClick={() => {
                  setShowIngress({
                    namespace: pod.namespace,
                    name: pod.name,
                  })
                }}
                tooltipContent="外部访问"
              >
                <EthernetPort className="text-highlight-purple size-4" />
              </TooltipButton>

              <TooltipButton
                variant="outline"
                size="icon"
                className="h-8 w-8"
                disabled={pod.phase !== 'Running'}
                onClick={() => {
                  setGrafanaUrl(getPodMonitorUrl(grafanaJob.pod, pod))
                  setShowMonitor(true)
                }}
                tooltipContent="资源监控"
              >
                <GaugeIcon className="text-highlight-green size-4" />
              </TooltipButton>

              <TooltipButton
                variant="outline"
                size="icon"
                className="h-8 w-8"
                onClick={() => {
                  setShowLog({
                    namespace: pod.namespace,
                    name: pod.name,
                  })
                }}
                tooltipContent="容器日志"
              >
                <LogsIcon className="text-highlight-orange size-4" />
              </TooltipButton>
            </div>
          )
        },
      },
    ],
    [grafanaJob.pod]
  )

  const errorMessage = getApiErrorData(query.error)?.msg
  const loadError = query.isError && (
    <div className="text-muted-foreground flex flex-col items-center justify-center gap-3 p-4 text-sm">
      <p role="alert">
        {t('dataList.loadError')}
        {errorMessage && <span className="block">{errorMessage}</span>}
      </p>
      <Button
        type="button"
        variant="outline"
        disabled={query.isFetching}
        onClick={() => void query.refetch()}
      >
        {t('dataList.retry')}
      </Button>
    </div>
  )

  const pods = query.data ?? []
  const logPod =
    showLog && pods.find((pod) => pod.name === showLog.name && pod.namespace === showLog.namespace)

  return (
    <>
      {pods.length === 0 ? (
        query.isLoading ? null : (
          loadError || <Nothing title="暂无作业信息，可查看作业事件" />
        )
      ) : jobType && isSingleJob(jobType) && pods.length === 1 ? (
        <>
          {loadError}
          <PodInfo
            pod={pods[0]}
            setShowTerminal={setShowTerminal}
            setShowIngress={setShowIngress}
            terminal={terminal || isPodFinished(pods[0])}
          />
        </>
      ) : (
        <DataTable
          storageKey="job_pods"
          toolbarConfig={toolbarConfig}
          query={query}
          columns={columns}
        />
      )}
      <LogDialog
        namespacedName={showLog}
        setNamespacedName={setShowLog}
        terminal={terminal || isPodFinished(logPod)}
      />
      <TerminalDialog namespacedName={showTerminal} setNamespacedName={setShowTerminal} />
      <PodIngressDialog
        namespacedName={showIngress}
        setNamespacedName={setShowIngress}
        userName={userName}
        jobType={jobType}
      />
      <Sheet open={showMonitor} onOpenChange={setShowMonitor}>
        <SheetContent className="sm:max-w-4xl">
          <SheetHeader>
            <SheetTitle>资源监控</SheetTitle>
          </SheetHeader>
          <div className="h-[calc(100vh-6rem)] w-full px-4">
            <GrafanaIframe baseSrc={grafanaUrl} />
          </div>
        </SheetContent>
      </Sheet>
    </>
  )
}
