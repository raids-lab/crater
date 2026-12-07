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
import type { UseQueryResult } from '@tanstack/react-query'
import { ColumnDef } from '@tanstack/react-table'
import { useAtomValue } from 'jotai'
import { EthernetPort, GaugeIcon, LogsIcon, TerminalIcon } from 'lucide-react'
import { useCallback, useMemo, useState } from 'react'

import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Sheet, SheetContent, SheetHeader, SheetTitle } from '@/components/ui/sheet'

import { podPhases } from '@/components/badge/pod-phase-badge'
import TooltipButton from '@/components/button/tooltip-button'
import DetailPageLog from '@/components/codeblock/detail-page-log'
import { NamespacedName } from '@/components/codeblock/pod-container-dialog'
import TerminalDialog from '@/components/codeblock/terminal-dialog'
import GrafanaIframe from '@/components/layout/embed/grafana-iframe'
import Nothing from '@/components/placeholder/nothing'
import { DataTable } from '@/components/query-table'
import { DataTableColumnHeader } from '@/components/query-table/column-header'
import { DataTableToolbarConfig } from '@/components/query-table/toolbar'

import type { PodDetail } from '@/services/api/vcjob'

import { configGrafanaJobAtom } from '@/utils/store/config'

import PodIngressDialog from './ingress'
import { podDetailColumns } from './pod-detail-columns'

interface PodTableProps {
  query: UseQueryResult<PodDetail[]>
  userName: string
  jobType?: string
}

const headers: Record<string, string> = {
  name: 'Pod 名称',
  nodename: '节点',
  ip: '内网 IP',
  resource: '申请资源',
  phase: '状态',
}
const getHeader = (key: string) => headers[key] ?? key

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

const PodInfo = ({ pod, actions }: { pod: PodDetail; actions: React.ReactNode }) => (
  <DetailPageLog
    namespacedName={pod}
    allowResourceEdit
    pod={{
      ...pod,
      nodeName: pod.nodename,
      resources: pod.resource,
    }}
  >
    <div className="grid grid-cols-2 gap-2">{actions}</div>
  </DetailPageLog>
)

export const PodTable = ({ query, userName, jobType }: PodTableProps) => {
  const [showLog, setShowLog] = useState<string>()
  const [showTerminal, setShowTerminal] = useState<NamespacedName>()
  const [showIngress, setShowIngress] = useState<NamespacedName>()
  const grafanaJob = useAtomValue(configGrafanaJobAtom)
  const [grafanaUrl, setGrafanaUrl] = useState('')
  const openMonitor = useCallback(
    (pod: PodDetail) => setGrafanaUrl(getPodMonitorUrl(grafanaJob.pod, pod)),
    [grafanaJob.pod]
  )

  const actions = useCallback(
    (pod: PodDetail, inline = false) => {
      const canConnect = pod.phase === 'Running' && !pod.terminating
      const access = [
        {
          name: '网页终端',
          icon: TerminalIcon,
          color: 'text-primary',
          run: () => setShowTerminal(pod),
          disabled: !canConnect,
        },
        {
          name: '外部访问',
          icon: EthernetPort,
          color: 'text-highlight-purple',
          run: () => setShowIngress(pod),
          disabled: !canConnect,
        },
      ]
      const items = inline
        ? access
        : [
            ...access,
            {
              name: '资源监控',
              icon: GaugeIcon,
              color: 'text-highlight-green',
              run: () => openMonitor(pod),
              disabled: pod.phase !== 'Running',
            },
            {
              name: '容器日志',
              icon: LogsIcon,
              color: 'text-highlight-orange',
              run: () => setShowLog(pod.name),
              disabled: false,
            },
          ]
      return items.map(({ name, icon: Icon, color, run, disabled }) => (
        <TooltipButton
          key={name}
          variant="outline"
          size={inline ? 'sm' : 'icon'}
          className={inline ? 'min-w-0' : 'h-8 w-8'}
          disabled={disabled}
          onClick={run}
          aria-label={name}
          tooltipContent={name}
        >
          <Icon className={`size-4 ${color}`} />
          {inline && name}
        </TooltipButton>
      ))
    },
    [openMonitor]
  )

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
              onClick={() => openMonitor(pod)}
            >
              {pod.name}
            </TooltipButton>
          ) : (
            '---'
          )
        },
      },
      ...podDetailColumns<PodDetail>(getHeader),
      {
        id: 'actions',
        header: '',
        cell: ({ row }) => <div className="flex items-center gap-1.5">{actions(row.original)}</div>,
      },
    ],
    [openMonitor, actions]
  )

  if (query.isLoading) {
    return <></>
  }

  if (!query.data || query.data.length === 0) {
    return <Nothing title="暂无作业信息，可查看作业事件" />
  }

  const logPod = query.data.find((pod) => pod.name === showLog)
  const terminalPod = query.data.find((pod) => pod.name === showTerminal?.name)
  return (
    <>
      {query.data.length === 1 ? (
        <PodInfo pod={query.data[0]} actions={actions(query.data[0], true)} />
      ) : (
        <DataTable
          storageKey="job_pods"
          toolbarConfig={toolbarConfig}
          query={query}
          columns={columns}
        />
      )}
      <Dialog
        open={!!logPod}
        onOpenChange={(open) => {
          if (!open) setShowLog(undefined)
        }}
      >
        <DialogContent className="max-h-[calc(100dvh-2rem)] max-w-[calc(100vw-2rem)] overflow-auto sm:max-w-[calc(100vw-6rem)]">
          <DialogHeader>
            <DialogTitle className="font-mono wrap-anywhere">{logPod?.name}</DialogTitle>
          </DialogHeader>
          {logPod && <PodInfo key={logPod.name} pod={logPod} actions={actions(logPod, true)} />}
        </DialogContent>
      </Dialog>
      <TerminalDialog
        namespacedName={showTerminal}
        setNamespacedName={setShowTerminal}
        allowResourceEdit={!!terminalPod && !terminalPod.terminating}
      />
      <PodIngressDialog
        namespacedName={showIngress}
        setNamespacedName={setShowIngress}
        userName={userName}
        jobType={jobType}
      />
      <Sheet
        open={!!grafanaUrl}
        onOpenChange={(open) => {
          if (!open) setGrafanaUrl('')
        }}
      >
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
