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
import { ArrowLeft, ChevronDownIcon, ChevronUpIcon, CircleHelpIcon, InfoIcon } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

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
import { Card, CardHeader } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import DatasetTypeLabel, { DatasetType } from '@/components/badge/dataset-tybe-badge'
import { TimeDistance } from '@/components/custom/time-distance'
import SimpleTooltip from '@/components/label/simple-tooltip'
import UserLabel from '@/components/label/user-label'
import { DataTableColumnHeader } from '@/components/query-table/column-header'
import { DataTableShell } from '@/components/query-table/shell'

import { type IUser, apiAdminUserList } from '@/services/api/admin/user'
import {
  type ReclaimBatch,
  type ReclaimBatchHeader,
  ReclaimCandidate,
  ReclaimFilter,
  getReclaimBatch,
  getReclaimBatches,
  getReclaimCandidates,
  queueReclaim,
  retryReclaim,
} from '@/services/api/data-reclaim'
import { type IDataset, apiAdminGetDataset } from '@/services/api/dataset'
import { getApiErrorData } from '@/services/client'

import usePaginationWithStorage from '@/hooks/use-pagination-with-storage'

import { formatBytes } from '@/utils/formatter'
import { getUserPseudonym } from '@/utils/pseudonym'
import { globalHideUsername } from '@/utils/store'

export const Route = createFileRoute('/admin/data/idle')({
  component: IdleDataPage,
  loader: () => ({ crumb: i18n.t('idleData.title') }),
})

const defaultFilter: ReclaimFilter = { days: 30, category: '', createdBefore: '' }
const emptyCandidates: ReclaimCandidate[] = []
const candidateKey = ['admin', 'data-reclaim', 'candidates']
const historyKey = ['admin', 'data-reclaim', 'history']
const historyPageSize = 5
const adminDatasetKey = ['admin', 'datasets']
const selectActiveDatasetsById = ({ data }: { data: IDataset[] | null }) =>
  new Map(data?.map((dataset) => [dataset.id, dataset]))
const selectOperatorsById = ({ data }: { data: IUser[] | null }) =>
  new Map(
    data?.map(({ id, name, attributes }) => [
      id,
      { username: name, nickname: attributes?.nickname ?? '' },
    ])
  )

function ReclaimResourceName({
  name,
  detailDatasetId,
}: {
  name: string
  detailDatasetId?: number
}) {
  if (!detailDatasetId) {
    return (
      <span className="block max-w-72 truncate font-medium" title={name}>
        {name}
      </span>
    )
  }

  return (
    <Link
      to="/admin/data/$id"
      params={{ id: String(detailDatasetId) }}
      className="text-primary block max-w-72 truncate font-medium hover:underline"
      title={name}
    >
      {name}
    </Link>
  )
}

function IdleDataPage() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [draft, setDraft] = useState(defaultFilter)
  const [filter, setFilter] = useState(defaultFilter)
  const [selection, setSelection] = useState<RowSelectionState>({})
  const [sorting, setSorting] = useState<SortingState>([{ id: 'idleSince', desc: true }])
  const [columnFilters, setColumnFilters] = useState<ColumnFiltersState>([])
  const [columnVisibility, setColumnVisibility] = useState<VisibilityState>({})
  const [pagination, setPagination] = usePaginationWithStorage('admin-idle-data')
  const [tab, setTab] = useState('candidates')
  const [confirmation, setConfirmation] = useState<{
    phase: 'review' | 'confirm'
    items: ReclaimCandidate[]
  }>()
  const candidates = useQuery({
    queryKey: [...candidateKey, filter],
    queryFn: async () => (await getReclaimCandidates(filter)).data,
    staleTime: 30_000,
  })
  const queue = useMutation({
    mutationFn: (items: ReclaimCandidate[]) =>
      queueReclaim(
        filter,
        items.map((item) => item.datasetId)
      ),
    onError: () => queryClient.invalidateQueries({ queryKey: candidateKey }),
    onSuccess: async (result) => {
      setConfirmation(undefined)
      setSelection({})
      if (result.data.skippedCount) {
        toast.info(t('idleData.skippedOnSubmit', { count: result.data.skippedCount }))
      }
      setTab('history')
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: candidateKey }),
        queryClient.invalidateQueries({ queryKey: historyKey }),
        queryClient.invalidateQueries({ queryKey: adminDatasetKey }),
      ])
    },
  })
  const items = candidates.data?.items ?? emptyCandidates
  // Older backends omit the details ID even for entries that still exist.
  const activeDatasets = useQuery({
    queryKey: adminDatasetKey,
    queryFn: apiAdminGetDataset,
    select: selectActiveDatasetsById,
    enabled: tab === 'candidates' && items.some((item) => item.detailDatasetId === undefined),
  }).data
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
          disabled={
            !table.getFilteredRowModel().rows.length ||
            table.getFilteredRowModel().rows.length > batchLimit
          }
          onCheckedChange={(checked) => table.toggleAllRowsSelected(checked === true)}
        />
      ),
      cell: ({ row }) => (
        <Checkbox
          aria-label={t('idleData.selectItem', { name: row.original.name })}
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
        const { name, datasetIds, detailDatasetId } = row.original
        const id =
          detailDatasetId === undefined
            ? datasetIds.find((datasetId) => activeDatasets?.has(datasetId))
            : (detailDatasetId ?? undefined)
        const entryDeleted = detailDatasetId === null || (activeDatasets !== undefined && !id)
        return (
          <div className="flex items-center gap-2">
            <ReclaimResourceName name={name} detailDatasetId={id} />
            {entryDeleted && (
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
      cell: ({ row }) => <TimeDistance date={row.original.idleSince} addSuffix={false} />,
      sortingFn: 'datetime',
      invertSorting: true,
    },
  ]
  const table = useReactTable({
    data: items,
    columns,
    getRowId: (item) => String(item.datasetId),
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
    enableRowSelection: true,
    autoResetPageIndex: false,
    getCoreRowModel: getCoreRowModel(),
    getFilteredRowModel: getFilteredRowModel(),
    getSortedRowModel: getSortedRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
  })
  const filteredCount = table.getFilteredRowModel().rows.length
  const selected = table.getFilteredSelectedRowModel().rows.map((row) => row.original)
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
  }

  return (
    <section className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="space-y-1">
          <h1 className="text-xl font-semibold">{t('idleData.title')}</h1>
          <p className="text-muted-foreground text-sm">{t('idleData.description')}</p>
        </div>
        <Button asChild variant="outline">
          <Link to="/admin/data">
            <ArrowLeft />
            {t('adminDatasetTable.info.title')}
          </Link>
        </Button>
      </div>
      <Tabs value={tab} onValueChange={setTab}>
        <TabsList>
          <TabsTrigger value="candidates">{t('idleData.candidates')}</TabsTrigger>
          <TabsTrigger value="history">{t('idleData.history')}</TabsTrigger>
        </TabsList>
        <TabsContent value="candidates" className="space-y-4">
          <form
            className="bg-muted/20 flex flex-wrap items-end gap-4 rounded-lg border p-4"
            onSubmit={(event) => {
              event.preventDefault()
              setFilter(draft)
              setPagination((previous) => ({ ...previous, pageIndex: 0 }))
              setSelection({})
            }}
          >
            <div className="grid gap-1.5">
              <label htmlFor="reclaim-type" className="text-muted-foreground text-xs font-medium">
                {t('adminDatasetTable.column.type')}
              </label>
              <Select
                value={draft.category || 'all'}
                onValueChange={(value) =>
                  setDraft({
                    ...draft,
                    category: value === 'all' ? '' : (value as ReclaimFilter['category']),
                  })
                }
              >
                <SelectTrigger id="reclaim-type" className="bg-background w-36">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="all">{t('idleData.allTypes')}</SelectItem>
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
                value={String(draft.days)}
                onValueChange={(value) => setDraft({ ...draft, days: Number(value) })}
              >
                <SelectTrigger id="reclaim-days" className="bg-background w-36">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="0">{t('idleData.allIdleDurations')}</SelectItem>
                  {[7, 15, 30, 90, 365].map((days) => (
                    <SelectItem key={days} value={String(days)}>
                      {t('idleData.days', { days })}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="grid gap-1.5">
              <label
                htmlFor="reclaim-created-before"
                className="text-muted-foreground text-xs font-medium"
              >
                {t('idleData.createdBefore')}
              </label>
              <Input
                id="reclaim-created-before"
                type="date"
                className="bg-background h-9 w-44"
                value={draft.createdBefore}
                onChange={(event) => setDraft({ ...draft, createdBefore: event.target.value })}
              />
            </div>
            <Button
              variant="outline"
              type="submit"
              className="h-9"
              disabled={candidates.isFetching}
            >
              {t('idleData.apply')}
            </Button>
            {candidates.data?.enabled && !candidates.isError && (
              <span
                role="status"
                aria-live="polite"
                className="text-muted-foreground flex h-9 items-center text-sm tabular-nums"
              >
                {t('dataTablePagination.totalItems', { count: filteredCount })}
              </span>
            )}
          </form>
          {candidates.data?.enabled === false ? (
            <p className="text-muted-foreground rounded-md border p-4 text-sm">
              {t('idleData.disabled')}
            </p>
          ) : (
            <>
              {candidates.data?.enabled && filteredCount > batchLimit && (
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
                      {t('idleData.reclaimSelection', { count: selected.length })}
                    </Button>
                  ) : undefined,
                  filterInput: {
                    key: 'name',
                    placeholder: t('adminDatasetTable.toolbar.filter.placeholder'),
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
        </TabsContent>
        <TabsContent value="history">
          <ReclaimHistory />
        </TabsContent>
      </Tabs>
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
          <li key={item.datasetId}>
            <p className="font-medium">
              {item.name} · {formatBytes(item.sizeBytes)}
            </p>
            <p className="text-muted-foreground">{label}</p>
          </li>
        )
      })}
    </ul>
  )
}

function ReclaimHistoryDetails({
  item,
  batchID,
}: {
  item: ReclaimBatch['items'][number]
  batchID: string
}) {
  const { t, i18n } = useTranslation()
  const [open, setOpen] = useState(false)

  return (
    <Collapsible open={open} onOpenChange={setOpen} className="group space-y-1">
      <CollapsibleTrigger asChild>
        <Button type="button" variant="ghost" size="sm" className="-ml-2 h-7 px-2">
          <ChevronUpIcon className="size-3.5 transition-transform group-data-[state=open]:rotate-180" />
          {t(open ? 'idleData.collapseDetails' : 'idleData.expandDetails')}
        </Button>
      </CollapsibleTrigger>
      {item.reason && (
        <p className="text-muted-foreground text-xs break-words group-data-[state=closed]:line-clamp-1">
          {item.reason}
        </p>
      )}
      <CollapsibleContent>
        <dl className="bg-muted/40 grid grid-cols-2 gap-3 rounded-md border p-3 text-xs">
          <div className="col-span-2">
            <dt className="text-muted-foreground">{t('modelDownload.list.path')}</dt>
            <dd className="mt-0.5 font-mono break-all">{item.path}</dd>
          </div>
          <div className="col-span-2">
            <dt className="text-muted-foreground">{t('idleData.batchId')}</dt>
            <dd className="mt-0.5 font-mono break-all">{batchID}</dd>
          </div>
          <div>
            <dt className="text-muted-foreground">{t('idleData.datasetId')}</dt>
            <dd className="mt-0.5 tabular-nums">{item.id}</dd>
          </div>
          {item.attempts !== undefined && (
            <div>
              <dt className="text-muted-foreground">{t('idleData.attempts')}</dt>
              <dd className="mt-0.5 tabular-nums">{item.attempts}</dd>
            </div>
          )}
          {item.reason && item.nextAttemptAt && (
            <div className="col-span-2">
              <dt className="text-muted-foreground">{t('idleData.nextAttemptAt')}</dt>
              <dd className="mt-0.5">
                {new Date(item.nextAttemptAt).toLocaleString(i18n.language)}
              </dd>
            </div>
          )}
        </dl>
      </CollapsibleContent>
    </Collapsible>
  )
}

function ReclaimHistory() {
  const { t } = useTranslation()
  const [pages, setPages] = useState([''])
  const before = pages[pages.length - 1]
  const batches = useQuery({
    queryKey: [...historyKey, before],
    queryFn: async () => (await getReclaimBatches(before)).data,
  })
  const page = batches.data?.slice(0, historyPageSize) ?? []
  const nextCursor =
    batches.data && batches.data.length > historyPageSize ? page.at(-1)?.id : undefined
  // Older batch summaries only include the operator ID.
  const { data: operatorsById } = useQuery({
    queryKey: ['admin', 'userlist'],
    queryFn: apiAdminUserList,
    select: selectOperatorsById,
    enabled: page.some((entry) => entry.operator === undefined && entry.userId > 0),
  })

  return (
    <div className="space-y-4">
      {batches.isError && <p role="alert">{t('idleData.loadFailed')}</p>}
      {batches.isPending && <p role="status">{t('idleData.loading')}</p>}
      {batches.isSuccess && !page.length && <p>{t('idleData.noHistory')}</p>}
      {page.map((entry) => (
        <ReclaimHistoryBatch
          key={entry.id}
          entry={{ ...entry, operator: entry.operator ?? operatorsById?.get(entry.userId) }}
        />
      ))}
      {(pages.length > 1 || nextCursor) && (
        <div className="flex justify-end gap-2">
          {pages.length > 1 && (
            <Button variant="outline" size="sm" onClick={() => setPages(pages.slice(0, -1))}>
              {t('mountSelection.previous')}
            </Button>
          )}
          {nextCursor && (
            <Button variant="outline" size="sm" onClick={() => setPages([...pages, nextCursor])}>
              {t('mountSelection.next')}
            </Button>
          )}
        </div>
      )}
    </div>
  )
}

function ReclaimHistoryBatch({ entry }: { entry: ReclaimBatchHeader }) {
  const { t, i18n } = useTranslation()
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const batchKey = [...historyKey, 'detail', entry.id]
  const batch = useQuery({
    queryKey: batchKey,
    enabled: open,
    queryFn: async () => (await getReclaimBatch(entry.id)).data,
    refetchInterval: (query) =>
      query.state.data?.items.some((item) => item.state === 'Queued' || item.state === 'Deleting')
        ? 3000
        : false,
  })
  const retry = useMutation({
    mutationFn: (itemID: number) => retryReclaim(entry.id, itemID),
    onSuccess: async () => queryClient.invalidateQueries({ queryKey: batchKey }),
  })
  const batchData = batch.data
  // Older detail responses can only be supplemented while the dataset entry still exists.
  const { data: legacyDatasets } = useQuery({
    queryKey: adminDatasetKey,
    queryFn: apiAdminGetDataset,
    select: selectActiveDatasetsById,
    staleTime: 30_000,
    enabled:
      open &&
      !!batchData?.items.some(
        (item) =>
          item.state !== 'Deleted' && (item.owner === undefined || item.sizeBytes === undefined)
      ),
  })
  const operator = entry.operator ?? batchData?.operator
  const operationTime = new Date(entry.createdAt).toLocaleString(i18n.language)

  return (
    <Card className="gap-0 overflow-hidden rounded-md py-0 shadow-xs">
      <Collapsible open={open} onOpenChange={setOpen}>
        <CardHeader className="bg-muted/40 flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 py-2">
          <CollapsibleTrigger asChild>
            <Button type="button" variant="ghost" size="sm" className="group -ml-2 px-2">
              <ChevronDownIcon className="size-4 transition-transform group-data-[state=open]:rotate-180" />
              {t('idleData.batch')}
              <span className="text-muted-foreground font-mono" title={entry.id}>
                #{entry.id.slice(-8)}
              </span>
            </Button>
          </CollapsibleTrigger>
          <dl className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
            <div className="flex items-center gap-1.5">
              <dt className="text-muted-foreground">{t('idleData.operator')}</dt>
              <dd>{operator ? <UserLabel info={operator} /> : <span>#{entry.userId}</span>}</dd>
            </div>
            <div className="flex items-center gap-1.5">
              <dt className="text-muted-foreground">{t('idleData.operationTime')}</dt>
              <dd className="tabular-nums">
                <time dateTime={entry.createdAt}>{operationTime}</time>
              </dd>
            </div>
          </dl>
        </CardHeader>
        <CollapsibleContent className="border-t">
          {batch.isError && (
            <p className="text-destructive px-4 py-3 text-sm" role="alert">
              {t('idleData.loadFailed')}
            </p>
          )}
          {batch.isPending && (
            <p className="text-muted-foreground px-4 py-3 text-sm" role="status">
              {t('idleData.loading')}
            </p>
          )}
          {retry.isError && (
            <p className="text-destructive px-4 py-3 text-sm" role="alert">
              {t('idleData.submitFailed')}
            </p>
          )}
          {batchData && (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="text-muted-foreground px-4">
                    {t('adminDatasetTable.column.name')}
                  </TableHead>
                  <TableHead className="text-muted-foreground px-4">
                    {t('sharedResource.size')}
                  </TableHead>
                  <TableHead className="text-muted-foreground px-4">
                    {t('idleData.owner')}
                  </TableHead>
                  <TableHead className="text-muted-foreground px-4">
                    {t('idleData.status')}
                  </TableHead>
                  <TableHead className="text-muted-foreground px-4">
                    {t('idleData.reason')}
                  </TableHead>
                  <TableHead className="text-muted-foreground px-4">
                    {t('adminDatasetTable.column.actions')}
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {batchData.items.map((item) => {
                  const legacyDataset = legacyDatasets?.get(item.id)
                  const owner = item.owner ?? legacyDataset?.userInfo
                  const sizeBytes = item.sizeBytes ?? legacyDataset?.sizeBytes
                  return (
                    <TableRow key={item.id}>
                      <TableCell className="px-4 py-3 align-top">
                        <ReclaimResourceName
                          name={item.name || `#${item.id}`}
                          detailDatasetId={item.detailDatasetId}
                        />
                      </TableCell>
                      <TableCell className="px-4 py-3 align-top tabular-nums">
                        {sizeBytes && sizeBytes > 0 ? formatBytes(sizeBytes) : '—'}
                      </TableCell>
                      <TableCell className="px-4 py-3 align-top">
                        {owner?.username ? (
                          <UserLabel info={owner} />
                        ) : (
                          <span className="text-muted-foreground tabular-nums">
                            {item.ownerId ? '#' + item.ownerId : '—'}
                          </span>
                        )}
                      </TableCell>
                      <TableCell className="px-4 py-3 align-top">
                        <Badge
                          variant={item.state === 'CleanupFailed' ? 'destructive' : 'secondary'}
                        >
                          {t(`idleData.state.${item.state}`)}
                        </Badge>
                      </TableCell>
                      <TableCell className="max-w-lg px-4 py-3 align-top whitespace-normal">
                        <ReclaimHistoryDetails item={item} batchID={batchData.id} />
                      </TableCell>
                      <TableCell className="px-4 py-3 align-top">
                        {item.state === 'CleanupFailed' && (
                          <Button
                            size="sm"
                            variant="outline"
                            disabled={retry.isPending}
                            onClick={() => retry.mutate(item.id)}
                          >
                            {t('idleData.retry')}
                          </Button>
                        )}
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          )}
        </CollapsibleContent>
      </Collapsible>
    </Card>
  )
}
