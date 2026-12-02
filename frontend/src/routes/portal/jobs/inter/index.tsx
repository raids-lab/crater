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
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, createFileRoute } from '@tanstack/react-router'
import { ColumnDef } from '@tanstack/react-table'
import { t } from 'i18next'
import { Trash2Icon } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'

import { AgentActionButton } from '@/components/agent/agent-action-button'
import JobPhaseLabel from '@/components/badge/job-phase-badge'
import JobTypeLabel from '@/components/badge/job-type-badge'
import NodeBadges from '@/components/badge/node-badges'
import ResourceBadges from '@/components/badge/resource-badges'
import DocsButton from '@/components/button/docs-button'
import { BillingPointsBadge } from '@/components/custom/billing-points-badge'
import { TimeDistance } from '@/components/custom/time-distance'
import CodeServerIcon from '@/components/icon/code-server-icon'
import JupyterIcon from '@/components/icon/jupyter-icon'
import { jobClientColumn } from '@/components/job/job-client-column'
import JobResourceSummary from '@/components/job/job-resource-summary'
import ListedNewJobButton from '@/components/job/new-job-button'
import { JobActionsMenu } from '@/components/job/overview/job-actions-menu'
import { QueueShortcut } from '@/components/job/queue/navigation'
import { getHeader, getRemoteJobToolbarConfig } from '@/components/job/statuses'
import { JobNameCell } from '@/components/label/job-name-label'
import SimpleTooltip from '@/components/label/simple-tooltip'
import { DataTableColumnHeader } from '@/components/query-table/column-header'
import { RemoteDataTable } from '@/components/query-table/remote'
import { buildFacetQueryKey } from '@/components/query-table/remote-state'

import { apiGetBillingStatus } from '@/services/api/system-config'
import {
  IJobInfo,
  JobPhase,
  JobType,
  apiJobDelete,
  apiJobInteractiveFacets,
  apiJobInteractiveList,
  getDisplayJobPhase,
  interactiveJobTypes,
} from '@/services/api/vcjob'
import {
  accountListQueryKey,
  accountListQueryOptions,
  assertAccountListScope,
} from '@/services/query/account-list-scope'

import { useAccountListScope } from '@/hooks/use-account-list-scope'
import useJobTableState from '@/hooks/use-job-table-state'

import { isBillingVisibleForUser } from '@/utils/billing-visibility'
import { logger } from '@/utils/loglevel'

import { REFETCH_INTERVAL } from '@/lib/constants'

export const Route = createFileRoute('/portal/jobs/inter/')({
  loader: () => {
    return {
      crumb: t('navigation.interacitveJobs'),
    }
  },
  component: RouteComponent,
})

type JobTableRow = IJobInfo

function RouteComponent() {
  const { scope, isCurrentScope } = useAccountListScope()
  if (!scope) return null

  return <InteractiveJobs key={scope} scope={scope} isCurrentScope={isCurrentScope} />
}

function InteractiveJobs({
  scope,
  isCurrentScope,
}: {
  scope: string
  isCurrentScope: () => boolean
}) {
  const { t: translate } = useTranslation()
  const queryClient = useQueryClient()
  const { data: billingStatus } = useQuery({
    queryKey: ['system-config', 'billing-status'],
    queryFn: () => apiGetBillingStatus().then((res) => res.data),
  })
  const billingVisible = isBillingVisibleForUser(billingStatus)
  const tableState = useJobTableState(`portal_job_interactive-${scope}`, {
    sorting: [{ id: 'createdAt', desc: true }],
  })

  const listKey = accountListQueryKey(['remote-list', 'jobs-interactive'], scope)
  const [facetNamespace, facetResource, facetFilters] = buildFacetQueryKey(
    'jobs-interactive',
    tableState.params
  )
  const facetKey = accountListQueryKey([facetNamespace, facetResource], scope)
  const interactiveQuery = useQuery({
    ...accountListQueryOptions(
      [...listKey, tableState.params],
      isCurrentScope,
      async (signal) => (await apiJobInteractiveList(tableState.params, signal)).data
    ),
    placeholderData: keepPreviousData,
    refetchInterval: REFETCH_INTERVAL,
  })
  const facetsQuery = useQuery({
    ...accountListQueryOptions(
      [...facetKey, facetFilters],
      isCurrentScope,
      async (signal) => (await apiJobInteractiveFacets(tableState.params, signal)).data
    ),
  })
  const toolbarConfig = getRemoteJobToolbarConfig(facetsQuery.data, interactiveJobTypes)

  const refetchTaskList = async () => {
    try {
      // 隔 200ms 并行发送所有异步请求
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: listKey }),
        queryClient.invalidateQueries({ queryKey: facetKey }),
        new Promise((resolve) => setTimeout(resolve, 200)).then(() =>
          queryClient.invalidateQueries({ queryKey: ['job'] })
        ),
        new Promise((resolve) => setTimeout(resolve, 200)).then(() =>
          queryClient.invalidateQueries({ queryKey: ['job', 'billing'] })
        ),
        new Promise((resolve) => setTimeout(resolve, 200)).then(() =>
          queryClient.invalidateQueries({ queryKey: ['context', 'job-resource-summary'] })
        ),
      ])
    } catch (error) {
      logger.error('更新查询失败', error)
    }
  }

  const { mutate: deleteTask } = useMutation({
    mutationFn: (jobName: string) => {
      assertAccountListScope(isCurrentScope)
      return apiJobDelete(jobName)
    },
    onSuccess: async () => {
      await refetchTaskList()
      toast.success(translate('jobs.successMessage'))
    },
  })

  const interColumns = useMemo<ColumnDef<JobTableRow>[]>(
    () => [
      {
        accessorKey: 'jobType',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('jobType')} />
        ),
        cell: ({ row }) => <JobTypeLabel jobType={row.getValue<JobType>('jobType')} />,
      },
      jobClientColumn(),
      {
        accessorKey: 'name',
        header: ({ column }) => <DataTableColumnHeader column={column} title={getHeader('name')} />,
        cell: ({ row }) => <JobNameCell jobInfo={row.original} />,
      },
      {
        accessorFn: (row) => getDisplayJobPhase(row.status),
        id: 'status',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('status')} />
        ),
        cell: ({ row }) => {
          return (
            <JobPhaseLabel
              jobPhase={row.getValue<JobPhase>('status')}
              podGroupPhase={row.original.podGroupPhase}
            />
          )
        },
        filterFn: (row, id, value) => {
          return (value as string[]).includes(row.getValue(id))
        },
      },
      {
        accessorKey: 'nodes',
        enableSorting: false,
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('nodes')} />
        ),
        cell: ({ row }) => {
          const nodes = row.getValue<string[]>('nodes')
          return <NodeBadges nodes={nodes} />
        },
      },
      {
        accessorKey: 'resources',
        enableSorting: false,
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('resources')} />
        ),
        cell: ({ row }) => {
          const resources = row.getValue<Record<string, string> | undefined>('resources')
          return <ResourceBadges resources={resources} />
        },
      },
      ...(billingVisible
        ? [
            {
              accessorKey: 'billedPointsTotal',
              header: ({ column }) => <DataTableColumnHeader column={column} title="累计点数" />,
              cell: ({ row }) => <BillingPointsBadge value={row.original.billedPointsTotal ?? 0} />,
            } as ColumnDef<JobTableRow>,
          ]
        : []),
      {
        accessorKey: 'createdAt',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('createdAt')} />
        ),
        cell: ({ row }) => {
          return <TimeDistance date={row.getValue('createdAt')}></TimeDistance>
        },
        sortingFn: 'datetime',
      },
      {
        accessorKey: 'startedAt',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('startedAt')} />
        ),
        cell: ({ row }) => {
          return <TimeDistance date={row.getValue('startedAt')}></TimeDistance>
        },
        sortingFn: 'datetime',
      },
      {
        accessorKey: 'completedAt',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('completedAt')} />
        ),
        cell: ({ row }) => {
          return <TimeDistance date={row.getValue('completedAt')}></TimeDistance>
        },
        sortingFn: 'datetime',
      },
      {
        id: 'actions',
        enableHiding: false,
        cell: ({ row }) => {
          const jobInfo = row.original
          const shouldDisable = jobInfo.status !== 'Running'
          return (
            <div className="flex flex-row space-x-1">
              {shouldDisable ? (
                <div className="h-8 w-8" />
              ) : jobInfo.jobType === JobType.Jupyter ? (
                <SimpleTooltip tooltip="打开 Jupyter Lab">
                  <Button
                    variant="ghost"
                    size="icon"
                    disabled={shouldDisable}
                    className="text-primary hover:bg-primary/10 hover:text-primary/90 h-8 w-8"
                    asChild
                  >
                    <Link
                      to="/ingress/jupyter/$name"
                      params={{ name: jobInfo.jobName }}
                      target="_blank"
                    >
                      <JupyterIcon className="size-4" />
                    </Link>
                  </Button>
                </SimpleTooltip>
              ) : (
                <SimpleTooltip tooltip="打开 Code Server">
                  <Button
                    variant="ghost"
                    size="icon"
                    disabled={shouldDisable}
                    className="text-primary hover:bg-primary/10 hover:text-primary/90 h-8 w-8"
                    asChild
                  >
                    <Link
                      to="/ingress/webide/$name"
                      params={{ name: jobInfo.jobName }}
                      target="_blank"
                    >
                      <CodeServerIcon className="size-4" />
                    </Link>
                  </Button>
                </SimpleTooltip>
              )}
              <JobActionsMenu jobInfo={jobInfo} onDelete={deleteTask} />
            </div>
          )
        },
      },
    ],
    [billingVisible, deleteTask]
  )

  return (
    <RemoteDataTable
      info={{
        title: t('navigation.interacitveJobs'),
        description: '提供开箱即用的 Jupyter Lab， 可用于测试、调试等',
      }}
      query={interactiveQuery}
      state={tableState}
      columns={interColumns}
      getRowId={(row) => row.jobName}
      toolbarConfig={toolbarConfig}
      briefChildren={<JobResourceSummary />}
      multipleHandlers={[
        {
          title: (rows) => translate('jobs.handlers.stopOrDeleteTitle', { count: rows.length }),
          description: (rows) => (
            <>
              {translate('jobs.handlers.stopOrDeleteDescription', {
                jobs: rows.map((row) => row.original.name).join(', '),
              })}
            </>
          ),
          icon: <Trash2Icon className="text-destructive" />,
          handleSubmit: (rows) => {
            rows.forEach((row) => {
              deleteTask(row.original.jobName)
            })
          },
          isDanger: true,
        },
      ]}
    >
      <div className="flex flex-row gap-3">
        <QueueShortcut />
        <AgentActionButton
          context={{
            action: 'choose-job-type',
            title: '选择交互式作业',
            prompt: '说明开发或调试目标，Agent 将推荐 Jupyter 或 Web IDE 并提供页面跳转。',
            route: '/portal/jobs/inter',
          }}
          label="AI 帮我选择"
        />
        <DocsButton title="查看文档" url="quick-start/interactive" />
        <ListedNewJobButton mode="inter" />
      </div>
    </RemoteDataTable>
  )
}
