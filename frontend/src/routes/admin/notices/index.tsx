import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { ColumnDef } from '@tanstack/react-table'
import type { TFunction } from 'i18next'
import { t } from 'i18next'
import { EllipsisVerticalIcon, PencilIcon, PlusIcon, Trash2Icon } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import { TimeDistance } from '@/components/custom/time-distance'
import PageTitle from '@/components/layout/page-title'
import { NoticeDetailDialog } from '@/components/notice/notice-detail-dialog'
import { SEVERITY_META, noticeTitle } from '@/components/notice/notice-utils'
import { LocalDataTable } from '@/components/query-table'
import { DataTableColumnHeader } from '@/components/query-table/column-header'
import { DataTableToolbarConfig } from '@/components/query-table/toolbar'
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui-custom/alert-dialog'

import {
  ICreateNoticeReq,
  INotice,
  NoticeAudience,
  apiAdminCreateNotice,
  apiAdminListNotices,
  apiAdminUpdateNotice,
  apiAdminWithdrawNotice,
} from '@/services/api/notice'
import { getApiErrorData, markApiErrorHandled } from '@/services/client'
import { CONFLICT_ERROR_GROUP } from '@/services/error_code'

import { matchesSelectedValues } from '@/utils/notice-filters'
import { showErrorToast } from '@/utils/toast'

import { NoticeFormDialog } from './-components/notice-form-dialog'

export const Route = createFileRoute('/admin/notices/')({
  component: NoticeAdminPage,
  loader: () => ({ crumb: t('navigation.notices') }),
})

function isNoticeConflict(error: unknown): boolean {
  const code = getApiErrorData(error)?.code
  return typeof code === 'number' && Math.floor(code / 100) === CONFLICT_ERROR_GROUP
}

function severityCell(notice: INotice, translate: TFunction) {
  const meta = SEVERITY_META[notice.severity]
  const Icon = meta.icon
  return (
    <Badge variant="outline" className={meta.badgeClassName}>
      <Icon className="size-3" />
      {translate(meta.labelKey)}
    </Badge>
  )
}

function statusCell(notice: INotice, translate: TFunction) {
  return (
    <Badge variant={notice.active ? 'default' : 'outline'}>
      {notice.active ? translate('notice.status.active') : translate('notice.status.withdrawn')}
    </Badge>
  )
}

function toolbarConfig(
  translate: TFunction,
  kind: 'platform' | 'personal'
): DataTableToolbarConfig {
  return {
    globalSearch: { enabled: true, placeholder: translate('notice.admin.searchPlaceholder') },
    filterOptions: [
      {
        key: 'severity',
        title: translate('notice.form.severityLabel'),
        option: [
          { label: translate('notice.severity.normal'), value: 'normal' },
          { label: translate('notice.severity.important'), value: 'important' },
          { label: translate('notice.severity.urgent'), value: 'urgent' },
        ],
      },
      {
        key: 'active',
        title: translate('notice.admin.statusColumn'),
        option: [
          { label: translate('notice.status.active'), value: 'true' },
          { label: translate('notice.status.withdrawn'), value: 'false' },
        ],
      },
      ...(kind === 'personal'
        ? [
            {
              key: 'source',
              title: translate('notice.admin.sourceColumn'),
              option: [
                { label: translate('notice.source.admin'), value: 'admin' },
                { label: translate('notice.source.system'), value: 'system' },
              ],
            },
          ]
        : []),
    ],
    getHeader: (key) =>
      ({
        title: translate('notice.admin.titleColumn'),
        category: translate('notice.form.categoryLabel'),
        severity: translate('notice.form.severityLabel'),
        active: translate('notice.admin.statusColumn'),
        source: translate('notice.admin.sourceColumn'),
        userName: translate('notice.admin.recipientColumn'),
        createdAt: translate('notice.admin.createdAt'),
      })[key] ?? key,
  }
}

function NoticeAdminPage() {
  const { t: translate } = useTranslation()
  const queryClient = useQueryClient()
  const [tab, setTab] = useState<NoticeAudience>('platform')
  const [formOpen, setFormOpen] = useState(false)
  const [editingNotice, setEditingNotice] = useState<INotice | null>(null)
  const [withdrawTarget, setWithdrawTarget] = useState<INotice | null>(null)
  const [detail, setDetail] = useState<INotice | null>(null)
  const [detailOpen, setDetailOpen] = useState(false)

  const noticesQuery = useQuery({
    queryKey: ['admin', 'notices'],
    queryFn: () => apiAdminListNotices().then((response) => response.data),
  })
  const notices = useMemo(() => noticesQuery.data ?? [], [noticesQuery.data])
  const platformNotices = useMemo(
    () => notices.filter((notice) => notice.audience === 'platform'),
    [notices]
  )
  const personalNotices = useMemo(
    () => notices.filter((notice) => notice.audience === 'user'),
    [notices]
  )
  const {
    error: noticesError,
    isError: noticesIsError,
    isLoading: noticesIsLoading,
    dataUpdatedAt: noticesUpdatedAt,
    refetch: refetchNotices,
  } = noticesQuery
  const platformQuery = {
    data: platformNotices,
    error: noticesError,
    isError: noticesIsError,
    isLoading: noticesIsLoading,
    dataUpdatedAt: noticesUpdatedAt,
    refetch: refetchNotices,
  }
  const personalQuery = {
    data: personalNotices,
    error: noticesError,
    isError: noticesIsError,
    isLoading: noticesIsLoading,
    dataUpdatedAt: noticesUpdatedAt,
    refetch: refetchNotices,
  }

  const invalidateNotices = () => {
    void queryClient.invalidateQueries({ queryKey: ['admin', 'notices'] })
    void queryClient.invalidateQueries({ queryKey: ['notices'] })
  }

  const handleConflict = (error: unknown, close: () => void) => {
    if (!isNoticeConflict(error)) return false
    markApiErrorHandled(error)
    close()
    invalidateNotices()
    toast.error(translate('notice.errors.conflict'))
    return true
  }

  const saveMutation = useMutation({
    mutationFn: async (values: ICreateNoticeReq) => {
      if (editingNotice) {
        return apiAdminUpdateNotice(editingNotice.id, {
          title: values.title,
          content: values.content,
          category: values.category,
          severity: values.severity,
          updatedAt: editingNotice.updatedAt,
        })
      }
      return apiAdminCreateNotice(values)
    },
    onSuccess: (response) => {
      toast.success(
        editingNotice ? translate('notice.toast.updated') : translate('notice.toast.published')
      )
      setFormOpen(false)
      setEditingNotice(null)
      setTab(response.data.audience)
      invalidateNotices()
    },
    onError: (error) => {
      if (
        !handleConflict(error, () => {
          setFormOpen(false)
          setEditingNotice(null)
        })
      ) {
        showErrorToast(error)
      }
    },
  })

  const withdrawMutation = useMutation({
    mutationFn: (id: number) => apiAdminWithdrawNotice(id),
    onSuccess: () => {
      toast.success(translate('notice.toast.withdrawn'))
      setWithdrawTarget(null)
      invalidateNotices()
    },
    onError: (error) => {
      if (!handleConflict(error, () => setWithdrawTarget(null))) {
        showErrorToast(error)
      }
    },
  })

  const openDetail = (notice: INotice) => {
    setDetail(notice)
    setDetailOpen(true)
  }

  const rowActions = (notice: INotice) => {
    if (!notice.active) return null
    const editable = notice.audience === 'platform' && notice.source === 'admin' && notice.active
    return (
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            variant="ghost"
            size="icon"
            className="size-8"
            aria-label={translate('notice.admin.actions')}
          >
            <EllipsisVerticalIcon className="size-4" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          {editable ? (
            <DropdownMenuItem
              onClick={() => {
                setEditingNotice(notice)
                setFormOpen(true)
              }}
            >
              <PencilIcon />
              {translate('notice.admin.edit')}
            </DropdownMenuItem>
          ) : null}
          {editable ? <DropdownMenuSeparator /> : null}
          <DropdownMenuItem
            className="text-destructive focus:text-destructive"
            onClick={() => setWithdrawTarget(notice)}
          >
            <Trash2Icon />
            {translate('notice.admin.withdraw')}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    )
  }

  const titleColumn = (notice: INotice) => (
    <Button
      variant="link"
      className="h-auto max-w-full justify-start px-0 py-0 text-left font-medium"
      onClick={() => openDetail(notice)}
    >
      <span className="line-clamp-2 whitespace-normal">{noticeTitle(notice, translate)}</span>
    </Button>
  )

  const platformColumns: ColumnDef<INotice>[] = [
    {
      id: 'title',
      accessorFn: (notice) => noticeTitle(notice, translate),
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={translate('notice.admin.titleColumn')} />
      ),
      cell: ({ row }) => titleColumn(row.original),
    },
    {
      accessorKey: 'category',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={translate('notice.form.categoryLabel')} />
      ),
      cell: ({ row }) => (
        <span className="text-muted-foreground">{row.original.category || '-'}</span>
      ),
    },
    {
      accessorKey: 'severity',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={translate('notice.form.severityLabel')} />
      ),
      cell: ({ row }) => severityCell(row.original, translate),
      filterFn: (row, id, value) => matchesSelectedValues(row.getValue(id), value),
    },
    {
      id: 'active',
      accessorFn: (notice) => String(notice.active),
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={translate('notice.admin.statusColumn')} />
      ),
      cell: ({ row }) => statusCell(row.original, translate),
      filterFn: (row, id, value) => matchesSelectedValues(row.getValue(id), value),
    },
    {
      accessorKey: 'createdBy',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={translate('notice.admin.operatorColumn')} />
      ),
    },
    {
      accessorKey: 'createdAt',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={translate('notice.admin.createdAt')} />
      ),
      cell: ({ row }) => <TimeDistance date={row.original.createdAt} />,
    },
    {
      id: 'actions',
      header: () => <span className="sr-only">{translate('notice.admin.actions')}</span>,
      cell: ({ row }) => rowActions(row.original),
      enableSorting: false,
    },
  ]

  const personalColumns: ColumnDef<INotice>[] = [
    {
      id: 'title',
      accessorFn: (notice) => noticeTitle(notice, translate),
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={translate('notice.admin.titleColumn')} />
      ),
      cell: ({ row }) => titleColumn(row.original),
    },
    {
      id: 'userName',
      accessorFn: (notice) => notice.userNickname || notice.userName || '-',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={translate('notice.admin.recipientColumn')} />
      ),
      cell: ({ row }) => (
        <span className="text-muted-foreground">
          {row.original.userNickname || row.original.userName || '-'}
        </span>
      ),
    },
    {
      accessorKey: 'source',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={translate('notice.admin.sourceColumn')} />
      ),
      cell: ({ row }) => (
        <Badge variant="outline">{translate(`notice.source.${row.original.source}`)}</Badge>
      ),
      filterFn: (row, id, value) => matchesSelectedValues(row.getValue(id), value),
    },
    {
      accessorKey: 'severity',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={translate('notice.form.severityLabel')} />
      ),
      cell: ({ row }) => severityCell(row.original, translate),
      filterFn: (row, id, value) => matchesSelectedValues(row.getValue(id), value),
    },
    {
      id: 'active',
      accessorFn: (notice) => String(notice.active),
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={translate('notice.admin.statusColumn')} />
      ),
      cell: ({ row }) => statusCell(row.original, translate),
      filterFn: (row, id, value) => matchesSelectedValues(row.getValue(id), value),
    },
    {
      accessorKey: 'createdAt',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={translate('notice.admin.createdAt')} />
      ),
      cell: ({ row }) => <TimeDistance date={row.original.createdAt} />,
    },
    {
      id: 'actions',
      header: () => <span className="sr-only">{translate('notice.admin.actions')}</span>,
      cell: ({ row }) => rowActions(row.original),
      enableSorting: false,
    },
  ]

  const activePlatform = platformNotices.filter((notice) => notice.active).length
  const activePersonal = personalNotices.filter((notice) => notice.active).length
  const withdrawn = notices.filter((notice) => !notice.active).length

  return (
    <div className="mx-auto flex w-full max-w-[1400px] flex-col gap-5">
      <PageTitle
        title={translate('notice.admin.title')}
        description={translate('notice.admin.description')}
      >
        <Button
          onClick={() => {
            setEditingNotice(null)
            setFormOpen(true)
          }}
        >
          <PlusIcon />
          {translate('notice.admin.publish')}
        </Button>
      </PageTitle>

      <div className="text-muted-foreground flex flex-wrap items-center gap-2 text-sm">
        <Badge variant="outline">
          {translate('notice.admin.stats.platform', { count: activePlatform })}
        </Badge>
        <Badge variant="outline">
          {translate('notice.admin.stats.personal', { count: activePersonal })}
        </Badge>
        <Badge variant="outline">
          {translate('notice.admin.stats.withdrawn', { count: withdrawn })}
        </Badge>
      </div>

      <Tabs value={tab} onValueChange={(value) => setTab(value as NoticeAudience)}>
        <TabsList>
          <TabsTrigger value="platform">{translate('notice.admin.tabs.platform')}</TabsTrigger>
          <TabsTrigger value="user">{translate('notice.admin.tabs.personal')}</TabsTrigger>
        </TabsList>
        <TabsContent value="platform">
          <LocalDataTable
            storageKey="admin_notices_platform"
            query={platformQuery}
            columns={platformColumns}
            toolbarConfig={toolbarConfig(translate, 'platform')}
          />
        </TabsContent>
        <TabsContent value="user">
          <LocalDataTable
            storageKey="admin_notices_personal"
            query={personalQuery}
            columns={personalColumns}
            toolbarConfig={toolbarConfig(translate, 'personal')}
          />
        </TabsContent>
      </Tabs>

      <NoticeFormDialog
        open={formOpen}
        onOpenChange={(open) => {
          setFormOpen(open)
          if (!open) setEditingNotice(null)
        }}
        notice={editingNotice}
        defaultAudience={tab}
        isPending={saveMutation.isPending}
        onSubmit={async (values) => {
          try {
            await saveMutation.mutateAsync(values)
          } catch {
            // onError shows the message; keep the dialog open for retry.
          }
        }}
      />

      <NoticeDetailDialog notice={detail} open={detailOpen} onOpenChange={setDetailOpen} />

      <AlertDialog
        open={withdrawTarget !== null}
        onOpenChange={(open) => {
          if (!open && !withdrawMutation.isPending) setWithdrawTarget(null)
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{translate('notice.admin.withdrawTitle')}</AlertDialogTitle>
            <AlertDialogDescription>
              {translate('notice.admin.withdrawDescription', {
                title: withdrawTarget ? noticeTitle(withdrawTarget, translate) : '',
              })}
              {withdrawTarget ? (
                <span className="mt-2 flex flex-wrap items-center gap-2 text-xs">
                  <Badge variant="outline">
                    {translate(`notice.audience.${withdrawTarget.audience}`)}
                  </Badge>
                  <Badge variant="outline">
                    {translate(`notice.source.${withdrawTarget.source}`)}
                  </Badge>
                  {withdrawTarget.audience === 'user' ? (
                    <span>
                      {translate('notice.admin.recipientColumn')}:{' '}
                      {withdrawTarget.userNickname || withdrawTarget.userName || '-'}
                    </span>
                  ) : null}
                  <TimeDistance date={withdrawTarget.createdAt} />
                </span>
              ) : null}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={withdrawMutation.isPending}>
              {translate('common.cancel')}
            </AlertDialogCancel>
            <Button
              type="button"
              variant="destructive"
              disabled={withdrawMutation.isPending}
              onClick={() => {
                if (withdrawTarget) withdrawMutation.mutate(withdrawTarget.id)
              }}
            >
              {withdrawMutation.isPending
                ? translate('common.saving')
                : translate('notice.admin.withdrawConfirm')}
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
