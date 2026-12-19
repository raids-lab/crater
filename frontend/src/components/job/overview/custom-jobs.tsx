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
import { ColumnDef } from '@tanstack/react-table'
import { Trash2Icon } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { AgentActionButton } from '@/components/agent/agent-action-button'
import DocsButton from '@/components/button/docs-button'
import { jobColumns } from '@/components/job/job-columns'
import JobResourceSummary from '@/components/job/job-resource-summary'
import { JobActionsMenu } from '@/components/job/overview/job-actions-menu'
import { QueueShortcut } from '@/components/job/queue/navigation'
import { getHeader, getRemoteJobToolbarConfig } from '@/components/job/statuses'
import { RemoteDataTable } from '@/components/query-table/remote'
import { buildFacetQueryKey, buildRemoteQueryKey } from '@/components/query-table/remote-state'

import { apiGetBillingStatus } from '@/services/api/system-config'
import {
  IJobInfo,
  apiJobBatchFacets,
  apiJobBatchList,
  apiJobDelete,
  batchJobTypes,
} from '@/services/api/vcjob'

import useJobTableState from '@/hooks/use-job-table-state'

import { isBillingVisibleForUser } from '@/utils/billing-visibility'
import { logger } from '@/utils/loglevel'

import { REFETCH_INTERVAL } from '@/lib/constants'

import ListedNewJobButton from '../new-job-button'

const VolcanoOverview = () => {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { data: billingStatus } = useQuery({
    queryKey: ['system-config', 'billing-status'],
    queryFn: () => apiGetBillingStatus().then((res) => res.data),
  })
  const billingVisible = isBillingVisibleForUser(billingStatus)
  const tableState = useJobTableState('portal_batch_job_overview', {
    sorting: [{ id: 'createdAt', desc: true }],
  })

  const batchQuery = useQuery({
    queryKey: buildRemoteQueryKey('jobs-batch', tableState.params),
    queryFn: async ({ signal }) => (await apiJobBatchList(tableState.params, signal)).data,
    placeholderData: keepPreviousData,
    refetchInterval: REFETCH_INTERVAL,
  })
  const facetsQuery = useQuery({
    queryKey: buildFacetQueryKey('jobs-batch', tableState.params),
    queryFn: async ({ signal }) => (await apiJobBatchFacets(tableState.params, signal)).data,
  })
  const toolbarConfig = getRemoteJobToolbarConfig(facetsQuery.data, batchJobTypes)

  const refetchTaskList = async () => {
    try {
      // 并行发送所有异步请求
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['remote-list', 'jobs-batch'] }),
        queryClient.invalidateQueries({ queryKey: ['remote-list-facets', 'jobs-batch'] }),
        queryClient.invalidateQueries({ queryKey: ['job'] }),
        queryClient.invalidateQueries({ queryKey: ['job', 'billing'] }),
        queryClient.invalidateQueries({ queryKey: ['aitask', 'quota'] }),
        queryClient.invalidateQueries({ queryKey: ['aitask', 'stats'] }),
        queryClient.invalidateQueries({ queryKey: ['context', 'job-resource-summary'] }),
      ])
    } catch (error) {
      logger.error('更新查询失败', error)
    }
  }

  const { mutate: deleteTask } = useMutation({
    mutationFn: apiJobDelete,
    onSuccess: async () => {
      await refetchTaskList()
      toast.success(t('jobs.successMessage'))
    },
  })

  const batchColumns = useMemo<ColumnDef<IJobInfo>[]>(
    () => [
      ...jobColumns({ layout: 'account', billingVisible, header: getHeader }),
      {
        id: 'actions',
        enableHiding: false,
        cell: ({ row }) => {
          const jobInfo = row.original
          return <JobActionsMenu jobInfo={jobInfo} onDelete={deleteTask} />
        },
      },
    ],
    [billingVisible, deleteTask]
  )

  return (
    <RemoteDataTable
      info={{
        title: '自定义作业',
        description: '使用自定义作业进行训练、推理等任务',
      }}
      query={batchQuery}
      state={tableState}
      columns={batchColumns}
      getRowId={(row) => row.jobName}
      toolbarConfig={toolbarConfig}
      briefChildren={<JobResourceSummary />}
      multipleHandlers={[
        {
          title: (rows) => t('jobs.handlers.stopOrDeleteTitle', { count: rows.length }),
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
      ]}
    >
      <div className="flex flex-row gap-3">
        <QueueShortcut />
        <AgentActionButton
          context={{
            action: 'choose-job-type',
            title: '选择自定义作业',
            prompt: '说明训练或批处理目标，Agent 将推荐单机或分布式作业并提供页面跳转。',
            route: '/portal/jobs/custom',
          }}
          label="AI 帮我选择"
        />
        <DocsButton title="查看文档" url="quick-start/batchprocess" />
        <ListedNewJobButton mode="custom" />
      </div>
    </RemoteDataTable>
  )
}

export default VolcanoOverview
