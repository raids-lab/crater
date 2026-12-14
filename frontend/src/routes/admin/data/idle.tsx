import i18n from '@/i18n'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, createFileRoute } from '@tanstack/react-router'
import {
  type ColumnDef,
  type ColumnFiltersState,
  type RowSelectionState,
  type SortingState,
  type VisibilityState,
  getCoreRowModel,
  getFilteredRowModel,
  getPaginationRowModel,
  getSortedRowModel,
  useReactTable,
} from '@tanstack/react-table'
import { useAtomValue } from 'jotai'
import { ArrowLeft, CircleHelpIcon, InfoIcon, RotateCcwIcon } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import DatasetTypeLabel, { DatasetType } from '@/components/badge/dataset-tybe-badge'
import { TimeDistance } from '@/components/custom/time-distance'
import SimpleTooltip from '@/components/label/simple-tooltip'
import UserLabel from '@/components/label/user-label'
import { DataTableColumnHeader } from '@/components/query-table/column-header'
import { DataTableShell } from '@/components/query-table/shell'

import {
  ReclaimCandidate,
  ReclaimFilter,
  getReclaimCandidates,
  queueReclaim,
  retryReclaim,
} from '@/services/api/data-reclaim'
import { getApiErrorData, handleApiErrorByCode } from '@/services/client'
import { ERROR_NO_ELIGIBLE_RECLAIM_RESOURCES } from '@/services/error_code'

import { formatBytes } from '@/utils/formatter'
import { getUserPseudonym } from '@/utils/pseudonym'
import { globalHideUsername } from '@/utils/store'

export const Route = createFileRoute('/admin/data/idle')({
  component: IdleDataPage,
  loader: () => ({ crumb: i18n.t('idleData.title') }),
})

const defaultFilter: ReclaimFilter = { days: 0, category: '' }
const initialPagination = { pageIndex: 0, pageSize: 10 }
const emptyCandidates: ReclaimCandidate[] = []
const candidateKey = ['admin', 'data-reclaim', 'candidates']
const adminDatasetKey = ['admin', 'datasets']

function ReclaimResourceName({
  name,
  detailDatasetId,
}: {
  name: string
  detailDatasetId?: number | null
}) {
  const nameClass = 'block max-w-72 font-medium wrap-anywhere whitespace-normal'

  if (!detailDatasetId) {
    return (
      <span className={nameClass} title={name}>
        {name}
      </span>
    )
  }

  return (
    <Link
      to="/admin/data/$id"
      params={{ id: String(detailDatasetId) }}
      className={`text-primary hover:underline ${nameClass}`}
      title={name}
    >
      {name}
    </Link>
  )
}

function IdleDataPage() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [filter, setFilter] = useState(defaultFilter)
  const [selection, setSelection] = useState<RowSelectionState>({})
  const [sorting, setSorting] = useState<SortingState>([{ id: 'idleSince', desc: true }])
  const [columnFilters, setColumnFilters] = useState<ColumnFiltersState>([])
  const [columnVisibility, setColumnVisibility] = useState<VisibilityState>({})
  const [pagination, setPagination] = useState(initialPagination)
  const [submitted, setSubmitted] = useState(false)
  const [skippedItems, setSkippedItems] = useState<ReclaimCandidate[]>([])
  const [confirmation, setConfirmation] = useState<{
    phase: 'review' | 'confirm'
    items: ReclaimCandidate[]
  }>()
  const updateFilter = (changes: Partial<ReclaimFilter>) => {
    setFilter((previous) => ({ ...previous, ...changes }))
    setPagination((previous) => ({ ...previous, pageIndex: 0 }))
    setSelection({})
  }
  const candidates = useQuery({
    queryKey: [...candidateKey, filter],
    queryFn: async () => (await getReclaimCandidates(filter)).data,
    refetchInterval: (query) =>
      query.state.data?.items.some((item) => item.state === 'Queued' || item.state === 'Deleting')
        ? 5000
        : 30000,
  })
  const retry = useMutation({
    mutationFn: ({ batchId, datasetId }: { batchId: string; datasetId: number }) =>
      retryReclaim(batchId, datasetId),
    onSettled: () => queryClient.invalidateQueries({ queryKey: candidateKey }),
  })
  const queue = useMutation({
    mutationFn: (items: ReclaimCandidate[]) =>
      queueReclaim(
        filter,
        items.map(({ datasetId, downloadId, identity, path, version }) => ({
          datasetId,
          downloadId,
          identity,
          path,
          version,
        }))
      ),
    onMutate: () => setSkippedItems([]),
    onError: (error, requested) => {
      handleApiErrorByCode(error, {
        [ERROR_NO_ELIGIBLE_RECLAIM_RESOURCES]: () => {
          setConfirmation(undefined)
          setSelection({})
          setSkippedItems(requested)
        },
      })
      return queryClient.invalidateQueries({ queryKey: candidateKey })
    },
    onSuccess: async (result, requested) => {
      setSubmitted(true)
      setConfirmation(undefined)
      setSelection({})
      const queuedPaths = new Set(result.data.items.map((item) => item.path))
      setSkippedItems(requested.filter((item) => !queuedPaths.has(item.path)))
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: candidateKey }),
        queryClient.invalidateQueries({ queryKey: adminDatasetKey }),
      ])
    },
  })
  const items = candidates.data?.items ?? emptyCandidates
  const candidateError = getApiErrorData(candidates.error)
  const batchLimit = candidates.data?.batchLimit ?? 0
  const begin = (resources: ReclaimCandidate[]) => {
    queue.reset()
    setConfirmation({ phase: 'review', items: resources })
  }
  const columns: ColumnDef<ReclaimCandidate>[] = [
    {
      id: 'select',
      header: ({ table }) => (
        <Checkbox
          aria-label={t('idleData.select')}
          checked={
            table.getIsAllRowsSelected() ||
            (table.getFilteredSelectedRowModel().rows.length > 0 && 'indeterminate')
          }
          disabled={!selectableCount || selectableCount > batchLimit}
          onCheckedChange={(checked) => table.toggleAllRowsSelected(checked === true)}
        />
      ),
      cell: ({ row }) => (
        <Checkbox
          aria-label={t('idleData.selectItem', { name: row.original.name })}
          disabled={!row.getCanSelect()}
          checked={row.getIsSelected()}
          onCheckedChange={(checked) => row.toggleSelected(checked === true)}
        />
      ),
      enableSorting: false,
      enableHiding: false,
    },
    {
      accessorKey: 'name',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('adminDatasetTable.column.name')} />
      ),
      cell: ({ row }) => {
        const { name, detailDatasetId } = row.original
        return (
          <div className="flex items-center gap-2">
            <ReclaimResourceName name={name} detailDatasetId={detailDatasetId} />
            {detailDatasetId === null && !row.original.downloadId && (
              <SimpleTooltip
                tooltip={t('idleData.entryDeleted')}
                ariaLabel={t('idleData.entryDeleted')}
              >
                <CircleHelpIcon className="text-muted-foreground size-3.5 cursor-help" />
              </SimpleTooltip>
            )}
          </div>
        )
      },
    },
    {
      accessorKey: 'category',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('adminDatasetTable.column.type')} />
      ),
      cell: ({ row }) => <DatasetTypeLabel datasetType={row.original.category as DatasetType} />,
    },
    {
      id: 'creator',
      accessorFn: (item) => item.userInfo?.nickname || item.userInfo?.username || '',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('adminDatasetTable.column.creator')} />
      ),
      cell: ({ row }) =>
        row.original.userInfo?.username ? <UserLabel info={row.original.userInfo} /> : '—',
    },
    {
      accessorKey: 'sizeBytes',
      header: ({ column }) => <DataTableColumnHeader column={column} title={t('idleData.size')} />,
      cell: ({ row }) => (
        <span className="tabular-nums">{formatBytes(row.original.sizeBytes)}</span>
      ),
    },
    {
      accessorKey: 'createdAt',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('adminDatasetTable.column.createdAt')} />
      ),
      cell: ({ row }) => <TimeDistance date={row.original.createdAt} />,
      sortingFn: 'datetime',
    },
    {
      id: 'idleSince',
      accessorFn: (item) => new Date(item.idleSince),
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('idleData.idleDuration')} />
      ),
      cell: ({ row }) =>
        row.original.idleSince.startsWith('0001-') ? (
          '—'
        ) : (
          <TimeDistance date={row.original.idleSince} addSuffix={false} />
        ),
      sortingFn: 'datetime',
      invertSorting: true,
    },
    {
      id: 'state',
      accessorFn: (item) => item.state ?? 'Idle',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('idleData.status')} />
      ),
      cell: ({ row }) => {
        const { state, reason, batchId, datasetId } = row.original
        return (
          <div className="flex max-w-72 flex-wrap items-center gap-2">
            <Badge
              variant="outline"
              className={
                state === 'CleanupFailed' || state === 'DownloadFailed'
                  ? 'bg-highlight-red/10 text-highlight-red'
                  : state
                    ? 'bg-highlight-blue/10 text-highlight-blue'
                    : 'bg-highlight-green/10 text-highlight-green'
              }
            >
              {t(`idleData.state.${state ?? 'Idle'}`)}
            </Badge>
            {state === 'CleanupFailed' && batchId && (
              <Button
                variant="outline"
                size="sm"
                disabled={retry.isPending}
                onClick={() => retry.mutate({ batchId, datasetId })}
              >
                <RotateCcwIcon />
                {t('idleData.retry')}
              </Button>
            )}
            {reason && (
              <p className="text-muted-foreground w-full text-xs wrap-anywhere whitespace-normal">
                {reason}
              </p>
            )}
          </div>
        )
      },
    },
  ]
  const table = useReactTable({
    data: items,
    columns,
    getRowId: (item) => JSON.stringify([item.path, item.version, item.identity]),
    enableRowSelection: (row) => !row.original.batchId,
    state: { rowSelection: selection, sorting, columnFilters, columnVisibility, pagination },
    onRowSelectionChange: setSelection,
    onSortingChange: (updater) => {
      setSorting(updater)
      setPagination((previous) => ({ ...previous, pageIndex: 0 }))
    },
    onColumnFiltersChange: (updater) => {
      setColumnFilters(updater)
      setPagination((previous) => ({ ...previous, pageIndex: 0 }))
    },
    onColumnVisibilityChange: setColumnVisibility,
    onPaginationChange: setPagination,
    autoResetPageIndex: false,
    getCoreRowModel: getCoreRowModel(),
    getFilteredRowModel: getFilteredRowModel(),
    getSortedRowModel: getSortedRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
  })
  const filteredCount = table.getFilteredRowModel().rows.length
  const selectableCount = table
    .getFilteredRowModel()
    .rows.filter((row) => row.getCanSelect()).length
  const selected = table
    .getFilteredSelectedRowModel()
    .rows.map((row) => row.original)
    .filter((item) => !item.batchId)
  const pageCount = table.getPageCount()
  useEffect(() => {
    const lastPage = Math.max(pageCount - 1, 0)
    if (pagination.pageIndex > lastPage) {
      setPagination((previous) => ({ ...previous, pageIndex: lastPage }))
    }
  }, [pageCount, pagination.pageIndex, setPagination])
  const columnLabels: Record<string, string> = {
    name: t('adminDatasetTable.column.name'),
    category: t('adminDatasetTable.column.type'),
    creator: t('adminDatasetTable.column.creator'),
    sizeBytes: t('idleData.size'),
    createdAt: t('adminDatasetTable.column.createdAt'),
    idleSince: t('idleData.idleDuration'),
    state: t('idleData.status'),
  }

  return (
    <section className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="space-y-1">
          <h1 className="text-xl font-semibold">{t('idleData.title')}</h1>
          <p className="text-muted-foreground text-sm">{t('idleData.description')}</p>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button asChild variant="outline">
            <Link to="/admin/operation-logs">{t('operationLog.title')}</Link>
          </Button>
          <Button asChild variant="outline">
            <Link to="/admin/data">
              <ArrowLeft />
              {t('adminDatasetTable.info.title')}
            </Link>
          </Button>
        </div>
      </div>
      <div className="space-y-4">
        {submitted && (
          <p role="status" className="text-muted-foreground text-sm">
            {t('idleData.submitted')}
          </p>
        )}
        {candidates.data?.storageUnavailable && (
          <p role="alert" className="text-highlight-yellow text-sm">
            {t('idleData.storageUnavailable')}
          </p>
        )}
        {retry.isError && (
          <p role="alert">{getApiErrorData(retry.error)?.msg || t('idleData.submitFailed')}</p>
        )}
        <div className="grid min-w-0 grid-cols-2 items-end gap-2 sm:flex sm:flex-wrap">
          <div className="grid gap-1.5">
            <label htmlFor="reclaim-type" className="text-muted-foreground text-xs font-medium">
              {t('adminDatasetTable.column.type')}
            </label>
            <Select
              value={filter.category || 'all'}
              onValueChange={(value) =>
                updateFilter({
                  category: value === 'all' ? '' : (value as ReclaimFilter['category']),
                })
              }
            >
              <SelectTrigger
                id="reclaim-type"
                className="bg-background h-9 w-full min-w-0 sm:w-[150px]"
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t('idleData.all')}</SelectItem>
                <SelectItem value="model">
                  {t('adminDatasetTable.toolbar.filter.type.model')}
                </SelectItem>
                <SelectItem value="dataset">
                  {t('adminDatasetTable.toolbar.filter.type.dataset')}
                </SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div className="grid gap-1.5">
            <div className="text-muted-foreground flex items-center gap-1.5 text-xs font-medium">
              <label htmlFor="reclaim-days">{t('idleData.idleDays')}</label>
              <SimpleTooltip tooltip={t('idleData.idleDaysHint')}>
                <span tabIndex={0} aria-label={t('idleData.idleDaysHint')}>
                  <InfoIcon className="size-3.5" />
                </span>
              </SimpleTooltip>
            </div>
            <Select
              value={String(filter.days)}
              onValueChange={(value) => updateFilter({ days: Number(value) })}
            >
              <SelectTrigger
                id="reclaim-days"
                className="bg-background h-9 w-full min-w-0 sm:w-[150px]"
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="0">{t('idleData.all')}</SelectItem>
                {[7, 15, 30, 90, 365].map((days) => (
                  <SelectItem key={days} value={String(days)}>
                    {t('idleData.days', { days })}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          {candidates.data?.enabled && !candidates.isError && (
            <span
              role="status"
              aria-live="polite"
              className="text-muted-foreground col-span-2 flex h-9 items-center text-sm tabular-nums"
            >
              {t('dataTablePagination.totalItems', { count: filteredCount })}
            </span>
          )}
        </div>
        {candidates.data?.enabled === false ? (
          <p className="text-muted-foreground rounded-md border p-4 text-sm">
            {t('idleData.disabled')}
          </p>
        ) : (
          <>
            {candidates.data?.enabled && selectableCount > batchLimit && (
              <p className="text-muted-foreground text-sm">
                {t('idleData.batchLimit', { count: batchLimit })}
              </p>
            )}
            <DataTableShell
              table={table}
              withI18n
              toolbarConfig={{
                actions: candidates.data?.enabled ? (
                  <Button
                    size="sm"
                    variant="destructive"
                    disabled={!selected.length || selected.length > batchLimit}
                    onClick={() => begin(selected)}
                  >
                    {t('idleData.reclaimSelection')}
                  </Button>
                ) : undefined,
                filterInput: {
                  key: 'name',
                  placeholder: t('resources.filter.placeholder'),
                },
                filterOptions: [],
                getHeader: (key) => columnLabels[key] ?? key,
              }}
              isLoading={candidates.isPending}
              isError={candidates.isError}
              errorMessage={candidateError?.msg || t('idleData.loadFailed')}
              refetch={() => {
                void candidates.refetch()
              }}
              dataUpdatedAt={candidates.dataUpdatedAt}
            />
          </>
        )}
      </div>
      {confirmation && (
        <AlertDialog
          open
          onOpenChange={(open) => {
            if (!open && !queue.isPending) setConfirmation(undefined)
          }}
        >
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>
                {t(
                  confirmation.phase === 'review' ? 'idleData.reviewTitle' : 'idleData.confirmTitle'
                )}
              </AlertDialogTitle>
              <AlertDialogDescription>
                {t(
                  confirmation.phase === 'review'
                    ? 'idleData.reviewDescription'
                    : 'idleData.confirmDescription',
                  {
                    count: confirmation.items.length,
                    bytes: formatBytes(
                      confirmation.items.reduce((total, item) => total + item.sizeBytes, 0)
                    ),
                  }
                )}
              </AlertDialogDescription>
            </AlertDialogHeader>
            {confirmation.phase === 'review' && <ReclaimReviewList items={confirmation.items} />}
            {queue.isError && (
              <p role="alert">{getApiErrorData(queue.error)?.msg || t('idleData.submitFailed')}</p>
            )}
            <AlertDialogFooter>
              <AlertDialogCancel disabled={queue.isPending}>
                {t('adminDatasetTable.dialog.cancel')}
              </AlertDialogCancel>
              {confirmation.phase === 'review' ? (
                <Button onClick={() => setConfirmation({ ...confirmation, phase: 'confirm' })}>
                  {t('idleData.reviewContinue')}
                </Button>
              ) : (
                <Button
                  variant="destructive"
                  disabled={queue.isPending}
                  onClick={() => queue.mutate(confirmation.items)}
                >
                  {t(queue.isPending ? 'idleData.loading' : 'idleData.delete')}
                </Button>
              )}
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      )}
      {skippedItems.length > 0 && (
        <Dialog
          open
          onOpenChange={(open) => {
            if (!open) setSkippedItems([])
          }}
        >
          <DialogContent showCloseButton={false}>
            <DialogHeader>
              <DialogTitle>
                {t('idleData.skippedOnSubmit', { count: skippedItems.length })}
              </DialogTitle>
              <DialogDescription>{t('idleData.confirmSkippedAgain')}</DialogDescription>
            </DialogHeader>
            <ul className="max-h-[50vh] space-y-2 overflow-y-auto text-sm">
              {skippedItems.map((item) => (
                <li key={item.path} className="break-words">
                  <p className="font-medium">{item.name}</p>
                  <p className="text-muted-foreground text-xs">{item.path}</p>
                </li>
              ))}
            </ul>
            <DialogFooter>
              <DialogClose asChild>
                <Button>{t('common.close')}</Button>
              </DialogClose>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </section>
  )
}

function ReclaimReviewList({ items }: { items: ReclaimCandidate[] }) {
  const { t } = useTranslation()
  const hideUsername = useAtomValue(globalHideUsername)
  const separator = t('idleData.userNameSeparator')

  return (
    <ul className="max-h-52 space-y-2 overflow-y-auto text-sm">
      {items.map((item) => {
        const users = item.associatedUsers?.map((user) =>
          hideUsername ? getUserPseudonym(user.username) : user.nickname || user.username
        )
        let label = t('idleData.affectedUsersUnavailable')
        if (users) {
          const names = users.join(separator)
          const count = item.associatedUserCount ?? users.length
          label = users.length
            ? t(count > users.length ? 'idleData.affectedUsersMore' : 'idleData.affectedUsers', {
                names,
                count,
              })
            : t('idleData.noAffectedUsers')
        }
        return (
          <li key={item.path}>
            <p className="font-medium">
              {item.name} · {formatBytes(item.sizeBytes)}
            </p>
            <p className="text-muted-foreground wrap-anywhere">{item.path}</p>
            <p className="text-muted-foreground">{label}</p>
          </li>
        )
      })}
    </ul>
  )
}
