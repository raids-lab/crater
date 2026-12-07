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
// i18n-processed-v1.1.0
// Modified code
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ColumnDef } from '@tanstack/react-table'
import { t } from 'i18next'
import { LockIcon, Trash2Icon } from 'lucide-react'
import { useCallback, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import JobPhaseLabel from '@/components/badge/job-phase-badge'
import JobTypeLabel from '@/components/badge/job-type-badge'
import KthenaStatusBadge from '@/components/badge/kthena-status-badge'
import NodeBadges from '@/components/badge/node-badges'
import ResourceBadges from '@/components/badge/resource-badges'
import { BillingPointsBadge } from '@/components/custom/billing-points-badge'
import { TimeDistance } from '@/components/custom/time-distance'
import {
  DeploymentNameLink,
  DeploymentResourceSummary,
} from '@/components/inference/deployment-summary'
import { jobClientColumn } from '@/components/job/job-client-column'
import { JobActionsMenu } from '@/components/job/overview/job-actions-menu'
import { JobDateRangeSelect } from '@/components/job/overview/job-date-range-select'
import { getRemoteJobToolbarConfig } from '@/components/job/statuses'
import { JobNameCell } from '@/components/label/job-name-label'
import UserLabel from '@/components/label/user-label'
import { DataTableColumnHeader } from '@/components/query-table/column-header'
import { RemoteDataTable } from '@/components/query-table/remote'
import { buildFacetQueryKey, buildRemoteQueryKey } from '@/components/query-table/remote-state'

import { apiAdminGetBillingStatus } from '@/services/api/system-config'
import {
  IJobInfo,
  JobPhase,
  JobType,
  apiAdminGetJobFacets,
  apiAdminGetJobList,
  apiJobDeleteForAdmin,
  getDisplayJobPhase,
} from '@/services/api/vcjob'

import useJobTableState from '@/hooks/use-job-table-state'
import { useRemoteRowAction } from '@/hooks/use-remote-row-action'

import { isBillingVisibleForAdmin } from '@/utils/billing-visibility'
import { logger } from '@/utils/loglevel'

import { DurationDialog } from '../../../routes/admin/jobs/-components/duration-dialog'

type JobTableRow = IJobInfo

const canSelectJob = (row: JobTableRow) => !row.deployment && row.jobType !== JobType.Inference

export const getHeader = (key: string): string => {
  switch (key) {
    case 'jobName':
      return t('jobs.headers.jobName')
    case 'jobType':
      return t('jobs.headers.jobType')
    case 'clientInfo':
      return t('jobs.clientType')
    case 'queue':
      return t('jobs.headers.queue')
    case 'owner':
      return t('jobs.headers.owner')
    case 'status':
      return t('jobs.headers.status')
    case 'createdAt':
      return t('jobs.headers.createdAt')
    case 'startedAt':
      return t('jobs.headers.startedAt')
    case 'completedAt':
      return t('jobs.headers.completedAt')
    case 'nodes':
      return t('jobs.headers.nodes')
    case 'resources':
      return t('jobs.headers.resources')
    default:
      return key
  }
}

const AdminJobOverview = ({ hideHeading = false }: { hideHeading?: boolean } = {}) => {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { data: billingStatus } = useQuery({
    queryKey: ['admin', 'system-config', 'billing-status'],
    queryFn: () => apiAdminGetBillingStatus().then((res) => res.data),
  })
  const billingVisible = isBillingVisibleForAdmin(billingStatus)
  const tableState = useJobTableState('admin_job_overview', {
    sorting: [{ id: 'createdAt', desc: true }],
    columnFilters: [{ id: 'days', value: ['7'] }],
  })
  const days = Number(
    (
      tableState.columnFilters.find(({ id }) => id === 'days')?.value as string[] | undefined
    )?.[0] ?? 7
  )

  const params = {
    ...tableState.params,
    filters: { ...tableState.params.filters, include_deployments: ['true'] },
  }
  const vcjobQuery = useQuery({
    queryKey: buildRemoteQueryKey('admin-jobs', params),
    queryFn: async ({ signal }) => (await apiAdminGetJobList(params, signal)).data,
    placeholderData: keepPreviousData,
  })
  const [selectedJobs, setSelectedJobs, checkLockTargets] = useRemoteRowAction(
    JSON.stringify(tableState.params),
    vcjobQuery,
    (items, jobs: IJobInfo[]) => {
      const names = new Set(items.filter(canSelectJob).map((row) => row.jobName))
      return jobs.length > 0 && jobs.every((job) => names.has(job.jobName))
    }
  )
  const facetsQuery = useQuery({
    queryKey: buildFacetQueryKey('admin-jobs', params),
    queryFn: async ({ signal }) => (await apiAdminGetJobFacets(params, signal)).data,
  })
  const toolbarConfig = { ...getRemoteJobToolbarConfig(facetsQuery.data), getHeader }

  const refetchTaskList = useCallback(async () => {
    try {
      await Promise.all([
        new Promise((resolve) => setTimeout(resolve, 200)).then(() =>
          queryClient.invalidateQueries({ queryKey: ['remote-list', 'admin-jobs'] })
        ),
        queryClient.invalidateQueries({ queryKey: ['remote-list-facets', 'admin-jobs'] }),
      ])
    } catch (error) {
      logger.error('更新查询失败', error)
    }
  }, [queryClient])

  const { mutate: deleteTask } = useMutation({
    mutationFn: apiJobDeleteForAdmin,
    onSuccess: async () => {
      await refetchTaskList()
      toast.success(t('jobs.successMessage'))
    },
  })

  const vcjobColumns = useMemo<ColumnDef<JobTableRow>[]>(() => {
    const getHeader = (key: string): string => {
      switch (key) {
        case 'jobName':
          return t('jobs.headers.jobName')
        case 'jobType':
          return t('jobs.headers.jobType')
        case 'clientInfo':
          return t('jobs.clientType')
        case 'queue':
          return t('jobs.headers.queue')
        case 'owner':
          return t('jobs.headers.owner')
        case 'status':
          return t('jobs.headers.status')
        case 'createdAt':
          return t('jobs.headers.createdAt')
        case 'startedAt':
          return t('jobs.headers.startedAt')
        case 'completedAt':
          return t('jobs.headers.completedAt')
        case 'nodes':
          return t('jobs.headers.nodes')
        case 'resources':
          return t('jobs.headers.resources')
        default:
          return key
      }
    }
    return [
      {
        accessorKey: 'jobType',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('jobType')} />
        ),
        cell: ({ row }) => <JobTypeLabel jobType={row.getValue<JobType>('jobType')} />,
      },
      jobClientColumn(),
      {
        accessorKey: 'jobName',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('jobName')} />
        ),
        cell: ({ row }) =>
          row.original.deployment ? (
            <DeploymentNameLink id={row.original.deployment.id} name={row.original.name} admin />
          ) : (
            <JobNameCell jobInfo={row.original} />
          ),
      },
      {
        accessorKey: 'owner',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('owner')} />
        ),
        cell: ({ row }) => <UserLabel info={row.original.userInfo} />,
      },
      {
        accessorKey: 'queue',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('queue')} />
        ),
        cell: ({ row }) => <div>{row.getValue('queue')}</div>,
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
          return row.original.deployment ? (
            <DeploymentResourceSummary requested={resources} {...row.original.deployment} />
          ) : (
            <ResourceBadges resources={resources} />
          )
        },
      },
      ...(billingVisible
        ? [
            {
              accessorKey: 'billedPointsTotal',
              header: ({ column }) => <DataTableColumnHeader column={column} title="累计点数" />,
              cell: ({ row }) =>
                row.original.deployment ? (
                  '—'
                ) : (
                  <BillingPointsBadge value={row.original.billedPointsTotal ?? 0} />
                ),
            } as ColumnDef<JobTableRow>,
          ]
        : []),
      {
        accessorFn: (row) => getDisplayJobPhase(row.status),
        id: 'status',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('status')} />
        ),
        cell: ({ row }) => {
          if (row.original.deployment)
            return <KthenaStatusBadge service={row.original.deployment} />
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
        accessorKey: 'createdAt',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('createdAt')} />
        ),
        cell: ({ row }) => {
          return <TimeDistance date={row.getValue('createdAt')} />
        },
        sortingFn: 'datetime',
      },
      {
        accessorKey: 'startedAt',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('startedAt')} />
        ),
        cell: ({ row }) => {
          return <TimeDistance date={row.getValue('startedAt')} />
        },
        sortingFn: 'datetime',
      },
      {
        accessorKey: 'completedAt',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('completedAt')} />
        ),
        cell: ({ row }) => {
          return <TimeDistance date={row.getValue('completedAt')} />
        },
        sortingFn: 'datetime',
      },
      {
        id: 'actions',
        enableHiding: false,
        cell: ({ row }) => {
          const jobInfo = row.original
          if (jobInfo.deployment) return null
          return (
            <JobActionsMenu
              jobInfo={jobInfo}
              onDelete={deleteTask}
              isAdminView={true}
              onLockSuccess={refetchTaskList}
            />
          )
        },
      },
    ]
  }, [billingVisible, deleteTask, refetchTaskList, t])

  return (
    <>
      <RemoteDataTable
        info={
          hideHeading
            ? undefined
            : {
                title: t('adminJobOverview.title'),
                description: t('adminJobOverview.description'),
              }
        }
        query={vcjobQuery}
        state={tableState}
        columns={vcjobColumns}
        getRowId={(row) => (row.deployment ? `deployment:${row.deployment.id}` : row.jobName)}
        canSelectRow={canSelectJob}
        toolbarConfig={toolbarConfig}
        multipleHandlers={[
          {
            title: (rows) =>
              t('jobs.handlers.stopOrDeleteTitle', {
                count: rows.length,
              }),
            description: (rows) => (
              <>
                {t('jobs.handlers.stopOrDeleteDescription', {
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
          {
            title: (rows) =>
              t('adminJobOverview.handlers.lockOrUnlockTitle', {
                count: rows.length,
              }),
            description: (rows) => (
              <>
                {t('adminJobOverview.handlers.lockOrUnlockDescription', {
                  jobs: rows.map((row) => row.original.name).join(', '),
                })}
              </>
            ),
            icon: <LockIcon className="text-highlight-purple" />,
            handleSubmit: (rows) => {
              const jobInfos = rows.map((row) => row.original)
              setSelectedJobs(jobInfos)
            },
            isDanger: false,
          },
        ]}
      >
        <JobDateRangeSelect
          days={days}
          allowAll
          onChange={(value) => {
            tableState.setColumnFilters((current) => [
              ...current.filter(({ id }) => id !== 'days'),
              { id: 'days', value: [String(value)] },
            ])
          }}
        />
      </RemoteDataTable>

      {selectedJobs && (
        <DurationDialog
          jobs={selectedJobs}
          open
          setOpen={(open) => !open && setSelectedJobs(null)}
          onSuccess={refetchTaskList}
          checkTarget={checkLockTargets}
        />
      )}
    </>
  )
}

export default AdminJobOverview
