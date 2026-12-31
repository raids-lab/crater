import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { ColumnDef } from '@tanstack/react-table'
import type { TFunction } from 'i18next'
import { useAtomValue } from 'jotai'
import { EllipsisVerticalIcon as DotsHorizontalIcon } from 'lucide-react'
import { useLayoutEffect, useMemo, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'

import { UserBanStatusBadge } from '@/components/badge/user-ban-status-badge'
import UserRoleBadge from '@/components/badge/user-role-badge'
import UserStatusBadge from '@/components/badge/user-status-badge'
import { TimeDistance } from '@/components/custom/time-distance'
import { UserPointsTooltip } from '@/components/custom/user-points-tooltip'
import UserLabel from '@/components/label/user-label'
import { StatisticsQueryStatus } from '@/components/metrics/statistics-query-status'
import { DataTableColumnHeader } from '@/components/query-table/column-header'
import { RemoteDataTable } from '@/components/query-table/remote'
import { buildRemoteQueryKey } from '@/components/query-table/remote-state'
import { DataTableToolbarConfig } from '@/components/query-table/toolbar'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from '@/components/ui-custom/alert-dialog'
import { UserImageQuota } from '@/components/user/user-image-quota'

import { ProjectStatus } from '@/services/api/account'
import {
  apiAdminUserApprove,
  apiAdminUserDelete,
  apiAdminUserList,
  apiAdminUserUpdateRole,
} from '@/services/api/admin/user'
import { Role } from '@/services/api/auth'
import { apiAdminGetUserBillingSummary } from '@/services/api/billing'
import { apiAdminGetBillingStatus } from '@/services/api/system-config'
import { USER_BAN_STATUS_REFETCH_INTERVAL } from '@/services/api/user-ban'
import { userFieldKeys, visibleUserFields } from '@/services/user-fields'

import { useRemoteRowAction } from '@/hooks/use-remote-row-action'
import useRemoteTableState from '@/hooks/use-remote-table-state'
import { useUserFields } from '@/hooks/use-user-fields'

import { atomUserInfo, globalHideUsername } from '@/utils/store'
import { showErrorToast } from '@/utils/toast'

import { AdminUserRow } from './-components/types'
import { UserAdjustBalanceDialog } from './-components/user-adjust-balance-dialog'
import { UserBanDialog, UserBanDialogMode } from './-components/user-ban-dialog'
import { UserEditDialog } from './-components/user-edit-dialog'
import { UserImageQuotaCell } from './-components/user-image-quota-cell'

export const Route = createFileRoute('/admin/users/')({
  component: UserList,
})

const roles = [Role.Admin, Role.User].map((role) => ({ value: role.toString() }))

const createToolbarConfig = (
  t: TFunction,
  labels: Record<string, string>
): DataTableToolbarConfig => ({
  globalSearch: { enabled: true, placeholder: t('accountDetail.table.filter.searchUser') },
  filterOptions: [
    {
      key: 'role',
      title: t('userTable.headers.role'),
      option: roles.map((role) => ({ ...role, label: t(`userTable.roles.${role.value}`) })),
      remoteFacets: true,
    },
    {
      key: 'status',
      title: t('userTable.headers.status'),
      remoteFacets: true,
      option: [
        { label: t('userApproval.pending'), value: ProjectStatus.Pending.toString() },
        { label: t('userFields.status.active'), value: ProjectStatus.Active.toString() },
        { label: t('userFields.status.inactive'), value: ProjectStatus.Inactive.toString() },
      ],
    },
    {
      key: 'banned',
      title: t('userBan.status.header'),
      remoteFacets: true,
      option: [
        { label: t('userBan.status.banned'), value: 'true' },
        { label: t('userBan.status.normal'), value: 'false' },
      ],
    },
  ],
  getHeader: (key) =>
    labels[key] ??
    {
      name: t('userTable.headers.name'),
      role: t('userTable.headers.role'),
      status: t('userTable.headers.status'),
      banned: t('userBan.status.header'),
      totalAvailable: t('userTable.headers.totalPoints'),
      imageQuota: t('userDetail.imageQuota.title'),
    }[key] ??
    key,
})

function UserList() {
  const { t } = useTranslation()
  const fieldQuery = useUserFields()
  const { fields, label: fieldLabel } = fieldQuery
  const fieldLabels = Object.fromEntries(userFieldKeys.map((key) => [key, fieldLabel(key)]))
  const queryClient = useQueryClient()
  const userInfo = useAtomValue(atomUserInfo)
  const hideUsername = useAtomValue(globalHideUsername)
  const tableState = useRemoteTableState('admin_user')
  const toolbarConfig = createToolbarConfig(t, fieldLabels)

  const { data: billingStatus } = useQuery({
    queryKey: ['admin', 'system-config', 'billing-status'],
    queryFn: () => apiAdminGetBillingStatus().then((res) => res.data),
  })
  const billingEnabled = billingStatus?.featureEnabled ?? false

  const billingSummaryQuery = useQuery({
    queryKey: ['admin', 'users', 'billing-summary'],
    queryFn: () => apiAdminGetUserBillingSummary().then((res) => res.data),
    enabled: billingEnabled,
  })

  const summariesByUser = useMemo(
    () => new Map(billingSummaryQuery.data?.map((entry) => [entry.userId, entry])),
    [billingSummaryQuery.data]
  )

  const userQuery = useQuery({
    queryKey: buildRemoteQueryKey('admin-users', tableState.params),
    queryFn: ({ signal }) => apiAdminUserList(tableState.params, signal),
    refetchInterval: USER_BAN_STATUS_REFETCH_INTERVAL,
    select: (res) => ({
      ...res.data,
      items: res.data.items.map((item): AdminUserRow => {
        const summary = summariesByUser.get(item.id)
        return {
          ...item,
          role: item.role.toString(),
          status: item.status.toString(),
          extraBalance: summary?.extraBalance ?? item.extraBalance,
          periodFreeTotal: summary?.periodFreeTotal,
          totalIssueAmount: summary?.totalIssueAmount,
          totalAvailable: summary?.totalAvailable,
        }
      }),
    }),
    placeholderData: keepPreviousData,
    enabled: !fieldQuery.isPending && !fieldQuery.isError,
  })

  const page = JSON.stringify(tableState.params)
  const rows =
    userQuery.isSuccess && !userQuery.isPlaceholderData ? userQuery.data.items : undefined
  const [dialog, setDialog, checkDialogTarget] = useRemoteRowAction(
    page,
    userQuery,
    (
      items,
      action: { kind: 'edit' | 'adjust' | 'imageQuota' | UserBanDialogMode; user: AdminUserRow }
    ) => items.some((row) => row.id === action.user.id && row.name === action.user.name)
  )
  const currentRows = useRef<{ page: string; users: AdminUserRow[] } | undefined>(undefined)
  useLayoutEffect(() => {
    currentRows.current = rows && { page, users: rows }
    return () => {
      currentRows.current = undefined
    }
  }, [page, rows])

  const isPresent = (user: AdminUserRow, users?: AdminUserRow[]) =>
    users?.some((row) => row.id === user.id && row.name === user.name)
  const requireTarget = (owner: string, user: AdminUserRow) => {
    const current = currentRows.current
    if (current?.page !== owner || !isPresent(user, current.users)) {
      throw new DOMException('User list changed', 'AbortError')
    }
  }
  const { mutate: deleteUser } = useMutation({
    mutationFn: ({ owner, user }: { owner: string; user: AdminUserRow }) => {
      requireTarget(owner, user)
      return apiAdminUserDelete(user.name)
    },
    onSuccess: async (_, { user }) => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['remote-list', 'admin-users'] }),
        queryClient.invalidateQueries({ queryKey: ['admin', 'userlist'] }),
        queryClient.invalidateQueries({ queryKey: ['usersOutOfProject'] }),
      ])
      toast.success(t('userTable.deleteSuccess', { name: user.name }))
    },
  })

  const { mutate: updateRole } = useMutation({
    mutationFn: ({ owner, user, role }: { owner: string; user: AdminUserRow; role: Role }) => {
      requireTarget(owner, user)
      return apiAdminUserUpdateRole(user.name, role)
    },
    onSuccess: async (_, variables) => {
      await queryClient.invalidateQueries({ queryKey: ['remote-list', 'admin-users'] })
      toast.success(t('userTable.roleUpdateSuccess', { name: variables.user.name }))
    },
  })

  const rowsActive = Boolean(rows)
  const { mutate: approveUser, isPending: isApproving } = useMutation({
    mutationFn: ({ owner, user }: { owner: string; user: AdminUserRow }) => {
      requireTarget(owner, user)
      return apiAdminUserApprove(user.id)
    },
    onSuccess: async (_, { user }) => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['remote-list', 'admin-users'] }),
        queryClient.invalidateQueries({ queryKey: ['admin', 'userlist'] }),
      ])
      toast.success(t('userApproval.approveSuccess', { name: user.name }))
    },
  })

  const columns = useMemo<ColumnDef<AdminUserRow>[]>(() => {
    const baseColumns: ColumnDef<AdminUserRow>[] = [
      {
        accessorKey: 'name',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('userTable.headers.name')} />
        ),
        cell: ({ row }) => (
          <UserLabel
            info={{ username: row.original.name, nickname: row.original.attributes.nickname }}
          />
        ),
      },
      ...visibleUserFields(fields).map(
        (key): ColumnDef<AdminUserRow> => ({
          id: key,
          enableSorting: key === 'createdAt',
          accessorFn: (row) =>
            key === 'createdAt' || key === 'lastLoginAt' ? row[key] : row.attributes[key],
          header: ({ column }) => <DataTableColumnHeader column={column} title={fieldLabel(key)} />,
          cell: ({ getValue }) => {
            const value = getValue<string | undefined>()
            if (!value) return <span className="text-muted-foreground">—</span>
            if (key === 'createdAt' || key === 'lastLoginAt' || key === 'expiredAt') {
              return Number.isFinite(Date.parse(value)) ? (
                <TimeDistance date={value} />
              ) : (
                <span className="text-muted-foreground">—</span>
              )
            }
            return <div>{value}</div>
          },
        })
      ),
      {
        accessorKey: 'role',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('userTable.headers.role')} />
        ),
        cell: ({ row }) => <UserRoleBadge role={row.getValue('role')} />,
        filterFn: (row, id, value) => (value as string[]).includes(row.getValue(id)),
      },
      {
        accessorKey: 'status',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('userTable.headers.status')} />
        ),
        cell: ({ row }) => <UserStatusBadge status={row.getValue('status')} />,
        filterFn: (row, id, value) => (value as string[]).includes(row.getValue(id)),
      },
      {
        accessorKey: 'banned',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('userBan.status.header')} />
        ),
        cell: ({ row }) => (
          <UserBanStatusBadge
            banned={row.original.banned}
            permanentBanned={row.original.permanentBanned}
            bannedTimestamp={row.original.bannedTimestamp}
            banRestrictions={row.original.banRestrictions}
            adminUserName={row.original.name}
          />
        ),
        filterFn: (row, id, value) => (value as string[]).includes(String(row.getValue(id))),
        enableSorting: false,
      },
    ]

    if (billingEnabled) {
      baseColumns.push({
        accessorKey: 'totalAvailable',
        meta: { className: 'min-w-32' },
        header: ({ column }) => (
          <DataTableColumnHeader
            column={column}
            title={t('userTable.headers.totalPoints', { defaultValue: '点数' })}
          />
        ),
        cell: ({ row }) =>
          row.original.totalAvailable === undefined ? (
            <span className="text-muted-foreground">
              {t(
                billingSummaryQuery.isPending
                  ? 'common.loading'
                  : 'accountDetail.table.billing.unavailable'
              )}
            </span>
          ) : (
            <UserPointsTooltip
              userName={row.original.name}
              totalPoints={row.original.totalAvailable}
              extraPoints={row.original.extraBalance}
              periodFreePoints={row.original.periodFreeTotal}
              effectiveIssueAmount={row.original.totalIssueAmount}
              showInlineBreakdown
              inlineVariant="minimal"
              fetchDetail
            />
          ),
        enableSorting: false,
      })
    }

    baseColumns.push({
      id: 'imageQuota',
      accessorFn: (user) => user.name,
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('userDetail.imageQuota.title')} />
      ),
      cell: ({ getValue }) => <UserImageQuotaCell username={getValue<string>()} />,
      enableSorting: false,
    })

    baseColumns.push({
      id: 'actions',
      meta: { className: 'w-16 min-w-16 px-4 text-center' },
      enableHiding: false,
      cell: ({ row }) => {
        const user = row.original
        const isSelf = user.name === userInfo?.name
        return (
          <AlertDialog key={JSON.stringify([page, rowsActive])}>
            <DropdownMenu modal={false}>
              <DropdownMenuTrigger asChild>
                <Button
                  variant="ghost"
                  className="h-8 w-8 p-0"
                  disabled={!rowsActive}
                  title={t('common.moreOptions')}
                >
                  <DotsHorizontalIcon className="size-4" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <DropdownMenuLabel className="text-muted-foreground text-xs">
                  {t('common.actions')}
                </DropdownMenuLabel>
                <DropdownMenuItem
                  onClick={() => {
                    setDialog({ kind: 'edit', user })
                  }}
                >
                  {t('userTable.editInfo')}
                </DropdownMenuItem>
                {user.status === ProjectStatus.Pending.toString() && (
                  <DropdownMenuItem
                    disabled={isApproving}
                    onClick={() => approveUser({ owner: page, user })}
                  >
                    {t('userApproval.approveAction')}
                  </DropdownMenuItem>
                )}
                {billingEnabled && (
                  <DropdownMenuItem
                    onClick={() => {
                      setDialog({ kind: 'adjust', user })
                    }}
                  >
                    {t('userTable.adjustBalance.action')}
                  </DropdownMenuItem>
                )}
                <DropdownMenuItem onClick={() => setDialog({ kind: 'imageQuota', user })}>
                  {t('userTable.imageQuota.edit')}
                </DropdownMenuItem>
                <DropdownMenuSub>
                  <DropdownMenuSubTrigger>{t('userTable.roleLabel')}</DropdownMenuSubTrigger>
                  <DropdownMenuSubContent>
                    <DropdownMenuRadioGroup value={user.role}>
                      {roles.map((role) => (
                        <DropdownMenuRadioItem
                          key={role.value}
                          value={role.value}
                          onClick={() =>
                            updateRole({ owner: page, user, role: Number(role.value) as Role })
                          }
                        >
                          {t(`userTable.roles.${role.value}`)}
                        </DropdownMenuRadioItem>
                      ))}
                    </DropdownMenuRadioGroup>
                  </DropdownMenuSubContent>
                </DropdownMenuSub>
                {user.banned ? (
                  <>
                    <DropdownMenuItem
                      onClick={() => {
                        setDialog({ kind: 'unban', user })
                      }}
                    >
                      {t('userBan.actions.unban')}
                    </DropdownMenuItem>
                    {!user.permanentBanned && (
                      <DropdownMenuItem
                        onClick={() => {
                          setDialog({ kind: 'extend', user })
                        }}
                      >
                        {t('userBan.actions.extend')}
                      </DropdownMenuItem>
                    )}
                  </>
                ) : (
                  <DropdownMenuItem
                    disabled={isSelf}
                    onClick={() => {
                      setDialog({ kind: 'ban', user })
                    }}
                  >
                    {t('userBan.actions.ban')}
                  </DropdownMenuItem>
                )}
                <DropdownMenuSeparator />
                <AlertDialogTrigger asChild>
                  <DropdownMenuItem className="focus:bg-destructive focus:text-destructive-foreground">
                    {t('userTable.delete')}
                  </DropdownMenuItem>
                </AlertDialogTrigger>
              </DropdownMenuContent>
            </DropdownMenu>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>{t('userTable.deleteTitle')}</AlertDialogTitle>
                <AlertDialogDescription>
                  {t('userTable.deleteDescription', { name: user.name })}
                </AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
                <AlertDialogAction
                  variant="destructive"
                  onClick={() => {
                    if (isSelf) showErrorToast(t('userTable.selfDeleteError'))
                    else deleteUser({ owner: page, user })
                  }}
                >
                  {t('common.delete')}
                </AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        )
      },
    })
    return baseColumns
  }, [
    approveUser,
    isApproving,
    billingEnabled,
    fields,
    fieldLabel,
    billingSummaryQuery.isPending,
    deleteUser,
    page,
    rowsActive,
    setDialog,
    t,
    updateRole,
    userInfo?.name,
  ])

  if (fieldQuery.isError) {
    return (
      <div role="alert" className="space-y-2 p-6">
        <p>{t('userFields.loadError')}</p>
        <Button onClick={() => void fieldQuery.refetch()}>{t('userFields.retry')}</Button>
      </div>
    )
  }

  return (
    <>
      <RemoteDataTable
        className="min-w-0 [&_[data-slot=table]]:min-w-max"
        briefChildren={billingEnabled && <StatisticsQueryStatus query={billingSummaryQuery} />}
        info={{ title: t('userTable.title'), description: t('userTable.description') }}
        query={userQuery}
        state={tableState}
        columns={columns}
        getRowId={(row) => String(row.id)}
        toolbarConfig={toolbarConfig}
      />
      {dialog?.kind === 'edit' && (
        <UserEditDialog
          open
          onOpenChange={() => setDialog(null)}
          user={dialog.user}
          checkTarget={checkDialogTarget}
        />
      )}
      {dialog?.kind === 'adjust' && billingEnabled && (
        <UserAdjustBalanceDialog
          open
          onOpenChange={() => setDialog(null)}
          user={dialog.user}
          checkTarget={checkDialogTarget}
        />
      )}
      {dialog?.kind === 'imageQuota' && (
        <Dialog open onOpenChange={() => setDialog(null)}>
          <DialogContent
            className="max-h-[90dvh] overflow-y-auto sm:max-w-xl"
            aria-describedby={undefined}
          >
            <DialogHeader>
              <DialogTitle>{t('userTable.imageQuota.edit')}</DialogTitle>
            </DialogHeader>
            <UserImageQuota
              key={dialog.user.id}
              username={dialog.user.name}
              hideUsername={hideUsername}
              dialog={{ checkTarget: checkDialogTarget, onClose: () => setDialog(null) }}
            />
          </DialogContent>
        </Dialog>
      )}
      {(dialog?.kind === 'ban' || dialog?.kind === 'extend' || dialog?.kind === 'unban') && (
        <UserBanDialog
          open
          onOpenChange={() => setDialog(null)}
          user={dialog.user}
          mode={dialog.kind}
          checkTarget={checkDialogTarget}
        />
      )}
    </>
  )
}
