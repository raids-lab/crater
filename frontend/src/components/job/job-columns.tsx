import type { ColumnDef } from '@tanstack/react-table'
import { t } from 'i18next'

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
import { JobNameCell } from '@/components/label/job-name-label'
import UserLabel from '@/components/label/user-label'
import { DataTableColumnHeader } from '@/components/query-table/column-header'

import { type IJobInfo, getDisplayJobPhase } from '@/services/api/vcjob'

type Column = ColumnDef<IJobInfo>

const workloadHeaders = [
  'jobName',
  'jobType',
  'queue',
  'owner',
  'status',
  'createdAt',
  'startedAt',
  'completedAt',
  'nodes',
  'resources',
]
export const getWorkloadHeader = (key: string) => {
  if (key === 'clientInfo') return t('jobs.clientType')
  return workloadHeaders.includes(key) ? t(`jobs.headers.${key}`) : key
}

export function jobColumns({
  layout,
  billingVisible,
  header = getWorkloadHeader,
  adminLinks = false,
  canOpenJob,
  showName = true,
}: {
  layout: 'account' | 'cluster' | 'admin' | 'user'
  billingVisible: boolean
  header?: (key: string) => string
  adminLinks?: boolean
  canOpenJob?: (job: IJobInfo) => boolean
  showName?: boolean
}): Column[] {
  const heading =
    (key: string): Column['header'] =>
    ({ column }) => <DataTableColumnHeader column={column} title={header(key)} />
  const status: Column = {
    id: 'status',
    accessorFn: (job) => getDisplayJobPhase(job.status),
    header: heading('status'),
    filterFn: (row, id, values: string[]) => values.includes(row.getValue(id)),
    cell: ({ row: { original: job } }) =>
      job.deployment ? (
        <KthenaStatusBadge service={job.deployment} />
      ) : (
        <JobPhaseLabel jobPhase={job.status} podGroupPhase={job.podGroupPhase} />
      ),
  }
  const owner: Column = {
    accessorKey: 'owner',
    header: heading('owner'),
    cell: ({ row }) => <UserLabel info={row.original.userInfo} />,
  }
  const queue: Column = { accessorKey: 'queue', header: heading('queue') }
  const costs: Column = {
    accessorKey: 'billedPointsTotal',
    header: ({ column }) => <DataTableColumnHeader column={column} title="累计点数" />,
    cell: ({ row: { original: job } }) =>
      job.deployment ? '—' : <BillingPointsBadge value={job.billedPointsTotal ?? 0} />,
  }

  return [
    {
      accessorKey: 'jobType',
      header: heading('jobType'),
      cell: ({ row }) => <JobTypeLabel jobType={row.original.jobType} />,
    },
    ...(layout === 'cluster' ? [] : [jobClientColumn()]),
    ...(showName
      ? ([
          {
            accessorKey: layout === 'admin' ? 'jobName' : 'name',
            header: heading(layout === 'account' ? 'name' : 'jobName'),
            cell: ({ row: { original: job } }) =>
              job.deployment ? (
                <DeploymentNameLink
                  id={job.deployment.id}
                  name={job.name}
                  admin={adminLinks}
                  linkable={job.deployment.canManage}
                />
              ) : (
                <JobNameCell jobInfo={job} linkable={canOpenJob?.(job)} />
              ),
          },
        ] satisfies Column[])
      : []),
    ...(layout === 'cluster'
      ? [queue, owner]
      : layout === 'admin'
        ? [owner, queue]
        : layout === 'user'
          ? [queue]
          : [status]),
    {
      accessorKey: 'nodes',
      header: heading('nodes'),
      enableSorting: false,
      cell: ({ row }) => <NodeBadges nodes={row.original.nodes} />,
    },
    {
      accessorKey: 'resources',
      header: heading('resources'),
      enableSorting: false,
      cell: ({ row: { original: job } }) =>
        job.deployment ? (
          <DeploymentResourceSummary requested={job.resources} {...job.deployment} />
        ) : (
          <ResourceBadges resources={job.resources} />
        ),
    },
    ...(billingVisible ? [costs] : []),
    ...(layout === 'account' ? [] : [status]),
    ...(['createdAt', 'startedAt', 'completedAt'] as const).map(
      (key): Column => ({
        accessorKey: key,
        header: heading(key),
        cell: ({ row }) => <TimeDistance date={row.original[key]} />,
        sortingFn: 'datetime',
      })
    ),
  ]
}
