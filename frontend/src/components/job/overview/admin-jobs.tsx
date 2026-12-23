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
import { LockIcon, Trash2Icon } from 'lucide-react'
import { useCallback, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { DeploymentsUnavailableNotice } from '@/components/job/deployments-unavailable-notice'
import { getWorkloadHeader, jobColumns } from '@/components/job/job-columns'
import { JobActionsMenu } from '@/components/job/overview/job-actions-menu'
import { JobDateRangeSelect } from '@/components/job/overview/job-date-range-select'
import { getRemoteJobToolbarConfig } from '@/components/job/statuses'
import { RemoteDataTable } from '@/components/query-table/remote'
import { buildFacetQueryKey, buildRemoteQueryKey } from '@/components/query-table/remote-state'

import { apiAdminGetBillingStatus } from '@/services/api/system-config'
import {
  IJobInfo,
  JobType,
  apiAdminGetJobFacets,
  apiAdminGetJobList,
  apiJobDeleteForAdmin,
} from '@/services/api/vcjob'

import useJobTableState from '@/hooks/use-job-table-state'
import { useRemoteRowAction } from '@/hooks/use-remote-row-action'

import { isBillingVisibleForAdmin } from '@/utils/billing-visibility'
import { logger } from '@/utils/loglevel'

import { DurationDialog } from '../../../routes/admin/jobs/-components/duration-dialog'

const canSelectJob = (row: IJobInfo) => !row.deployment && row.jobType !== JobType.Inference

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
  const toolbarConfig = {
    ...getRemoteJobToolbarConfig(facetsQuery.data),
    getHeader: getWorkloadHeader,
  }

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

  const vcjobColumns = useMemo<ColumnDef<IJobInfo>[]>(
    () => [
      ...jobColumns({ layout: 'admin', billingVisible, adminLinks: true }),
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
    ],
    [billingVisible, deleteTask, refetchTaskList]
  )

  return (
    <>
      <DeploymentsUnavailableNotice
        unavailable={
          vcjobQuery.data?.deploymentsUnavailable || facetsQuery.data?.deploymentsUnavailable
        }
      />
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
