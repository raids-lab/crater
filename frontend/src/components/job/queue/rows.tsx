import type { UseQueryResult } from '@tanstack/react-query'
import {
  type ColumnDef,
  getCoreRowModel,
  getPaginationRowModel,
  useReactTable,
} from '@tanstack/react-table'
import { CircleAlert, UserRound } from 'lucide-react'
import { createContext, useContext, useEffect, useId, useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Card, CardContent, CardFooter, CardHeader } from '@/components/ui/card'

import JobPhaseLabel, { getJobPhaseLabel } from '@/components/badge/job-phase-badge'
import JobTypeLabel, { jobTypes } from '@/components/badge/job-type-badge'
import { JobNameCell } from '@/components/label/job-name-label'
import UserLabel from '@/components/label/user-label'
import { DataTable } from '@/components/query-table'
import { DataTablePagination } from '@/components/query-table/pagination'

import type { QueueJob, QueueSnapshot } from '@/services/api/job-queue'
import { JobDisplayPhase, JobPhase, PodGroupPhase } from '@/services/api/vcjob'

import usePaginationWithStorage from '@/hooks/use-pagination-with-storage'

import { cn } from '@/lib/utils'

export const QueueObservedAt = createContext<number>(0)

const stageColumns: ColumnDef<QueueJob>[] = []

export function useQueueClock() {
  const { i18n, t } = useTranslation()
  const now = useContext(QueueObservedAt)
  const stamp = useMemo(
    () =>
      new Intl.DateTimeFormat(i18n.language, {
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit',
        hour12: false,
      }),
    [i18n.language]
  )
  const units = useMemo(
    () =>
      new Intl.NumberFormat(i18n.language, { style: 'unit', unit: 'minute', unitDisplay: 'short' }),
    [i18n.language]
  )
  const hours = useMemo(
    () =>
      new Intl.NumberFormat(i18n.language, { style: 'unit', unit: 'hour', unitDisplay: 'short' }),
    [i18n.language]
  )
  const days = useMemo(
    () =>
      new Intl.NumberFormat(i18n.language, { style: 'unit', unit: 'day', unitDisplay: 'short' }),
    [i18n.language]
  )
  return {
    submitted: (date: string) => stamp.format(new Date(date)),
    elapsed: (date: string) => {
      const mins = Math.max(0, Math.floor((now - Date.parse(date)) / 60000))
      if (mins < 1) return t('queueBoard.justNow')
      if (mins < 60) return units.format(mins)
      const hrs = Math.floor(mins / 60)
      if (hrs < 24)
        return [hours.format(hrs), mins % 60 ? units.format(mins % 60) : '']
          .filter(Boolean)
          .join(' ')
      return [days.format(Math.floor(hrs / 24)), hrs % 24 ? hours.format(hrs % 24) : '']
        .filter(Boolean)
        .join(' ')
    },
  }
}

/** Why a job has not been admitted yet; admitted jobs have no reason. */
export function QueueReason({ job, className }: { job: QueueJob; className?: string }) {
  const { t } = useTranslation()
  if (job.phase === 'Inqueue') return null
  return (
    <span
      className={cn(
        'inline-flex min-w-0 items-center gap-1 text-xs',
        job.reason ? 'text-highlight-orange' : 'text-muted-foreground',
        className
      )}
    >
      {job.reason && <CircleAlert className="size-3.5 shrink-0" />}
      {t('queueBoard.' + (job.reason || (job.phase === 'Init' ? 'created' : 'checking')))}
    </span>
  )
}

function resourceOrder(key: string) {
  return key === 'cpu' ? 1 : key === 'memory' ? 2 : 0
}

/** Requested resources as one line, accelerators first and emphasized. */
export function QueueResources({
  resources = {},
  className,
}: {
  resources?: Record<string, string>
  className?: string
}) {
  const entries = Object.entries(resources).sort(
    ([a], [b]) => resourceOrder(a) - resourceOrder(b) || a.localeCompare(b)
  )
  if (!entries.length) return null
  return (
    <span
      className={cn(
        'text-muted-foreground inline-flex min-w-0 flex-wrap items-baseline gap-x-2 font-mono text-xs',
        className
      )}
    >
      {entries.map(([key, value]) => {
        const order = resourceOrder(key)
        return (
          <span key={key} className={cn(order === 0 && 'text-foreground font-medium')}>
            {order === 1
              ? `${value}c`
              : order === 2
                ? value
                : `${key.split('/').pop()?.toUpperCase()}×${value}`}
          </span>
        )
      })}
    </span>
  )
}

function JobTitle({ job, linkable }: { job: QueueJob; linkable: boolean }) {
  const knownType = jobTypes.some(({ value }) => value === job.jobType)
  return (
    <div className="flex min-w-0 items-center gap-2">
      <div className="min-w-0 font-medium">
        <JobNameCell
          jobInfo={{ name: job.name || job.jobName, jobName: job.jobName }}
          linkable={linkable}
          nameClassName="max-w-full"
        />
      </div>
      {job.jobType &&
        (knownType ? (
          <JobTypeLabel jobType={job.jobType} />
        ) : (
          <Badge variant="secondary">{job.jobType}</Badge>
        ))}
    </div>
  )
}

function Owner({ job, mine }: { job: QueueJob; mine: boolean }) {
  const { t } = useTranslation()
  if (!mine) return <UserLabel info={job.userInfo} className="text-xs" />
  return (
    <Badge variant="secondary" className="h-5 gap-1 px-1.5 text-xs">
      <UserRound className="size-3" />
      {t('queueBoard.me')}
    </Badge>
  )
}

function StageRow({ job, mine }: { job: QueueJob; mine: boolean }) {
  const { t } = useTranslation()
  const time = useQueueClock()
  return (
    <li className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-1 py-2.5">
      <JobTitle job={job} linkable={mine} />
      <span className="text-right text-sm font-medium tabular-nums">
        <span className="sr-only">{t('queueBoard.wait')} </span>
        {time.elapsed(job.createdAt)}
      </span>
      <QueueResources resources={job.resources} className="col-span-2 @md/lane:col-span-1" />
      <span className="text-muted-foreground col-span-2 flex min-w-0 items-center gap-1.5 text-xs whitespace-nowrap @md/lane:col-span-1 @md/lane:justify-end">
        <Owner job={job} mine={mine} />
        <span aria-hidden>·</span>
        <time dateTime={job.createdAt} className="tabular-nums">
          {time.submitted(job.createdAt)}
        </time>
      </span>
      <QueueReason job={job} className="col-span-2" />
    </li>
  )
}

export function StageLane({
  rows,
  query,
  storageKey,
  admitted,
  username,
}: {
  rows: QueueJob[]
  query: UseQueryResult<QueueSnapshot>
  storageKey: string
  admitted: boolean
  username?: string
}) {
  const { t } = useTranslation()
  const time = useQueueClock()
  const headingId = useId()
  const { icon, color } = getJobPhaseLabel(admitted ? JobDisplayPhase.Inqueue : JobPhase.Pending)
  const [pagination, setPagination] = usePaginationWithStorage(storageKey)
  const table = useReactTable({
    data: rows,
    columns: stageColumns,
    getRowId: (job) => job.jobName,
    state: { pagination },
    onPaginationChange: setPagination,
    autoResetPageIndex: false,
    getCoreRowModel: getCoreRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
  })
  const lastPageIndex = Math.max(0, table.getPageCount() - 1)
  useEffect(() => {
    if (pagination.pageIndex > lastPageIndex) {
      setPagination((state) => ({ ...state, pageIndex: lastPageIndex }))
    }
  }, [lastPageIndex, pagination.pageIndex, setPagination])

  return (
    <Card
      role="region"
      aria-labelledby={headingId}
      className="@container/lane min-w-0 gap-0 overflow-hidden rounded-md py-0 shadow-xs"
    >
      <CardHeader className="bg-muted/40 flex flex-wrap items-center justify-between gap-x-3 gap-y-1 px-4 py-3">
        <h2 id={headingId} className="flex items-center gap-2 text-sm font-semibold">
          <span
            className={cn(
              'flex size-6 items-center justify-center rounded-md [&_svg]:size-3.5',
              color
            )}
            aria-hidden
          >
            {icon}
          </span>
          {t(admitted ? 'queueBoard.admitted' : 'queueBoard.pending')}
          <span className="text-muted-foreground font-normal tabular-nums">{rows.length}</span>
        </h2>
        {rows.length > 0 && (
          <span className="text-muted-foreground text-xs">
            {t('queueBoard.longest')}{' '}
            <span className="text-foreground font-medium tabular-nums">
              {time.elapsed(rows[0].createdAt)}
            </span>
          </span>
        )}
      </CardHeader>
      <CardContent className="border-t px-4">
        {rows.length > 0 ? (
          <ul className="divide-y">
            {table.getRowModel().rows.map(({ id, original: job }) => (
              <StageRow key={id} job={job} mine={job.userInfo.username === username} />
            ))}
          </ul>
        ) : (
          <div className="text-muted-foreground py-12 text-center text-sm">
            {t(admitted ? 'queueBoard.noAdmitted' : 'queueBoard.noPending')}
          </div>
        )}
      </CardContent>
      <CardFooter className="border-t px-4 py-3 [.border-t]:pt-3">
        <DataTablePagination
          table={table}
          refetch={() => void query.refetch()}
          updatedAt={query.dataUpdatedAt}
          className="sm:flex-wrap"
        />
      </CardFooter>
    </Card>
  )
}

export function JobTable({
  rows,
  query,
  storageKey,
  admin,
  username,
}: {
  rows: QueueJob[]
  query: UseQueryResult<QueueSnapshot>
  storageKey: string
  admin?: boolean
  username?: string
}) {
  const { t } = useTranslation()
  const time = useQueueClock()
  const columns: ColumnDef<QueueJob>[] = [
    {
      id: 'job',
      header: t('queueBoard.job'),
      cell: ({ row: { original: job } }) => (
        <div className="max-w-96 min-w-40 space-y-1 whitespace-normal">
          <JobTitle job={job} linkable={!!admin || job.userInfo.username === username} />
          <QueueResources resources={job.resources} />
        </div>
      ),
    },
    {
      accessorKey: 'account',
      header: t('queueBoard.account'),
    },
    {
      id: 'owner',
      header: t('queueBoard.owner'),
      cell: ({ row }) => <UserLabel info={row.original.userInfo} />,
    },
    {
      id: 'phase',
      header: t('jobs.headers.status'),
      cell: ({ row: { original: job } }) => (
        <div className="flex max-w-56 flex-col items-start gap-1 whitespace-normal">
          <JobPhaseLabel
            jobPhase={job.phase === 'Init' ? JobPhase.Init : JobPhase.Pending}
            podGroupPhase={job.phase === 'Inqueue' ? PodGroupPhase.Inqueue : undefined}
          />
          {job.reason && <QueueReason job={job} />}
        </div>
      ),
    },
    {
      id: 'submitted',
      header: t('queueBoard.submitted'),
      cell: ({ row }) => (
        <time className="text-muted-foreground tabular-nums" dateTime={row.original.createdAt}>
          {time.submitted(row.original.createdAt)}
        </time>
      ),
    },
    {
      id: 'wait',
      header: () => <div className="text-right">{t('queueBoard.wait')}</div>,
      cell: ({ row }) => (
        <div className="pr-2 text-right font-medium tabular-nums">
          {time.elapsed(row.original.createdAt)}
        </div>
      ),
    },
  ]

  const { error, isError, isLoading, dataUpdatedAt, refetch } = query
  return (
    <DataTable
      storageKey={storageKey}
      query={{ data: rows, error, isError, isLoading, dataUpdatedAt, refetch }}
      columns={columns}
      initialColumnVisibility={{ account: !!admin }}
      withI18n
    />
  )
}
