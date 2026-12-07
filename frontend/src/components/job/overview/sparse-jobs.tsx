/**
 * Copyright 2026 The Crater Project Team, RAIDS-Lab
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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ColumnDef } from '@tanstack/react-table'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Badge } from '@/components/ui/badge'

import JobPhaseLabel from '@/components/badge/job-phase-badge'
import NodeBadges from '@/components/badge/node-badges'
import ResourceBadges from '@/components/badge/resource-badges'
import { TimeDistance } from '@/components/custom/time-distance'
import { jobClientColumn } from '@/components/job/job-client-column'
import { JobActionsMenu } from '@/components/job/overview/job-actions-menu'
import { getHeader } from '@/components/job/statuses'
import { JobNameCell } from '@/components/label/job-name-label'
import { DataTable } from '@/components/query-table'
import { DataTableColumnHeader } from '@/components/query-table/column-header'

import { IJobInfo, apiJobDelete, apiSparseJobList } from '@/services/api/vcjob'

import { REFETCH_INTERVAL } from '@/lib/constants'

import ListedNewJobButton from '../new-job-button'

const SparseOverview = () => {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  const query = useQuery({
    queryKey: ['job', 'sparse'],
    queryFn: apiSparseJobList,
    select: (res) => res.data,
    refetchInterval: REFETCH_INTERVAL,
  })

  const { mutate: deleteJob } = useMutation({
    mutationFn: apiJobDelete,
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ['job', 'sparse'] })
      await query.refetch()
      toast.success(t('jobs.successMessage'))
    },
  })

  const columns = useMemo<ColumnDef<IJobInfo>[]>(
    () => [
      {
        accessorKey: 'jobType',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('jobType')} />
        ),
        cell: () => (
          <Badge variant="outline" className="font-normal">
            SEACS
          </Badge>
        ),
      },
      jobClientColumn(),
      {
        accessorKey: 'name',
        header: ({ column }) => <DataTableColumnHeader column={column} title={getHeader('name')} />,
        cell: ({ row }) => <JobNameCell jobInfo={row.original} />,
      },
      {
        accessorKey: 'owner',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('owner')} />
        ),
        cell: ({ row }) => <div>{row.getValue('owner')}</div>,
      },
      {
        accessorKey: 'status',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('status')} />
        ),
        cell: ({ row }) => <JobPhaseLabel jobPhase={row.original.status} />,
      },
      {
        accessorKey: 'nodes',
        enableSorting: false,
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('nodes')} />
        ),
        cell: ({ row }) => <NodeBadges nodes={row.original.nodes ?? []} />,
      },
      {
        accessorKey: 'resources',
        enableSorting: false,
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('resources')} />
        ),
        cell: ({ row }) => (
          <ResourceBadges
            resources={(row.original.resources ?? undefined) as Record<string, string> | undefined}
          />
        ),
      },
      {
        accessorKey: 'createdAt',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('createdAt')} />
        ),
        cell: ({ row }) => <TimeDistance date={row.getValue('createdAt')} />,
        sortingFn: 'datetime',
      },
      {
        id: 'actions',
        enableSorting: false,
        cell: ({ row }) => (
          <JobActionsMenu
            jobInfo={row.original}
            onDelete={deleteJob}
            hideClone
            hideTensorBoard
            hideLock
          />
        ),
      },
    ],
    [deleteJob]
  )

  return (
    <DataTable
      info={{
        title: t('jobs.customJobs.title'),
        description: t('jobs.customJobs.description'),
      }}
      storageKey="portal_sparse_jobs"
      query={query}
      columns={columns}
      toolbarConfig={{
        filterInput: {
          placeholder: t('jobs.toolbar.searchName'),
          key: 'name',
        },
        filterOptions: [],
        getHeader: getHeader,
      }}
    >
      <ListedNewJobButton mode="sparse" />
    </DataTable>
  )
}

export default SparseOverview
