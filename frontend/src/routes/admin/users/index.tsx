import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { ColumnDef } from '@tanstack/react-table'
import type { TFunction } from 'i18next'
import { useAtomValue } from 'jotai'
import { EllipsisVerticalIcon as DotsHorizontalIcon } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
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
import { UserPointsTooltip } from '@/components/custom/user-points-tooltip'
import UserLabel from '@/components/label/user-label'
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

import { ProjectStatus } from '@/services/api/account'
import {
  apiAdminUserDelete,
  apiAdminUserList,
  apiAdminUserUpdateRole,
} from '@/services/api/admin/user'
import { Role } from '@/services/api/auth'
import { apiAdminGetUserBillingSummary } from '@/services/api/billing'
import { apiAdminGetBillingStatus } from '@/services/api/system-config'
import { USER_BAN_STATUS_REFETCH_INTERVAL } from '@/services/api/user-ban'

import useRemoteTableState from '@/hooks/use-remote-table-state'

import { atomUserInfo } from '@/utils/store'
import { showErrorToast } from '@/utils/toast'

import { AdminUserRow } from './-components/types'
import { UserAdjustBalanceDialog } from './-components/user-adjust-balance-dialog'
import { UserBanDialog, UserBanDialogMode } from './-components/user-ban-dialog'
import { UserEditDialog } from './-components/user-edit-dialog'

export const Route = createFileRoute('/admin/users/')({
  component: UserList,
})

const roles = [
  { label: '管理员', value: Role.Admin.toString() },
  { label: '普通用户', value: Role.User.toString() },
]

const createToolbarConfig = (t: TFunction): DataTableToolbarConfig => ({
  globalSearch: { enabled: true, placeholder: t('accountDetail.table.filter.searchUser') },
  filterOptions: [
    { key: 'role', title: '权限', option: roles, remoteFacets: true },
    {
      key: 'status',
      title: '状态',
      remoteFacets: true,
      option: [
        { label: '已激活', value: ProjectStatus.Active.toString() },
        { label: '已禁用', value: ProjectStatus.Inactive.toString() },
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
  getHeader: (key) => {
    const headers: Record<string, string> = {
      name: '用户',
      group: '组别',
      teacher: '导师',
      role: '权限',
      status: '状态',
      banned: t('userBan.status.header'),
    }
    return headers[key] ?? key
  },
})

function UserList() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const userInfo = useAtomValue(atomUserInfo)
  const tableState = useRemoteTableState('admin_user')
  const [editUser, setEditUser] = useState<AdminUserRow | null>(null)
  const [editDialogOpen, setEditDialogOpen] = useState(false)
  const [adjustUser, setAdjustUser] = useState<AdminUserRow | null>(null)
  const [adjustDialogOpen, setAdjustDialogOpen] = useState(false)
  const [banUser, setBanUser] = useState<AdminUserRow | null>(null)
  const [banDialogOpen, setBanDialogOpen] = useState(false)
  const [banDialogMode, setBanDialogMode] = useState<UserBanDialogMode>('ban')
  const toolbarConfig = useMemo(() => createToolbarConfig(t), [t])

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
  })

  const { mutate: deleteUser } = useMutation({
    mutationFn: apiAdminUserDelete,
    onSuccess: async (_, userName) => {
      await queryClient.invalidateQueries({ queryKey: ['remote-list', 'admin-users'] })
      toast.success(t('userTable.deleteSuccess', { name: userName }))
    },
  })

  const { mutate: updateRole } = useMutation({
    mutationFn: ({ userName, role }: { userName: string; role: Role }) =>
      apiAdminUserUpdateRole(userName, role),
    onSuccess: async (_, variables) => {
      await queryClient.invalidateQueries({ queryKey: ['remote-list', 'admin-users'] })
      toast.success(t('userTable.roleUpdateSuccess', { name: variables.userName }))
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
      {
        accessorKey: 'group',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('userTable.headers.group')} />
        ),
        cell: ({ row }) => <div>{row.original.attributes.group}</div>,
        enableSorting: false,
      },
      {
        accessorKey: 'teacher',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('userTable.headers.teacher')} />
        ),
        cell: ({ row }) => <div>{row.original.attributes.teacher}</div>,
        enableSorting: false,
      },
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
      id: 'actions',
      enableHiding: false,
      cell: ({ row }) => {
        const user = row.original
        const isSelf = user.name === userInfo?.name
        return (
          <AlertDialog>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="ghost" className="h-8 w-8 p-0" title={t('common.moreOptions')}>
                  <DotsHorizontalIcon className="size-4" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <DropdownMenuLabel className="text-muted-foreground text-xs">
                  {t('common.actions')}
                </DropdownMenuLabel>
                <DropdownMenuItem
                  onClick={() => {
                    setEditUser(user)
                    setEditDialogOpen(true)
                  }}
                >
                  {t('userTable.editInfo')}
                </DropdownMenuItem>
                {billingEnabled && (
                  <DropdownMenuItem
                    onClick={() => {
                      setAdjustUser(user)
                      setAdjustDialogOpen(true)
                    }}
                  >
                    {t('userTable.adjustBalance.action', { defaultValue: '调整额外点数' })}
                  </DropdownMenuItem>
                )}
                <DropdownMenuSub>
                  <DropdownMenuSubTrigger>{t('userTable.roleLabel')}</DropdownMenuSubTrigger>
                  <DropdownMenuSubContent>
                    <DropdownMenuRadioGroup value={user.role}>
                      {roles.map((role) => (
                        <DropdownMenuRadioItem
                          key={role.value}
                          value={role.value}
                          onClick={() =>
                            updateRole({ userName: user.name, role: Number(role.value) as Role })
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
                        setBanUser(user)
                        setBanDialogMode('unban')
                        setBanDialogOpen(true)
                      }}
                    >
                      {t('userBan.actions.unban')}
                    </DropdownMenuItem>
                    {!user.permanentBanned && (
                      <DropdownMenuItem
                        onClick={() => {
                          setBanUser(user)
                          setBanDialogMode('extend')
                          setBanDialogOpen(true)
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
                      setBanUser(user)
                      setBanDialogMode('ban')
                      setBanDialogOpen(true)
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
                    else deleteUser(user.name)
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
  }, [billingEnabled, billingSummaryQuery.isPending, deleteUser, t, updateRole, userInfo?.name])

  return (
    <>
      <RemoteDataTable
        info={{ title: t('userTable.title'), description: t('userTable.description') }}
        query={userQuery}
        state={tableState}
        columns={columns}
        getRowId={(row) => String(row.id)}
        toolbarConfig={toolbarConfig}
      />
      <UserEditDialog open={editDialogOpen} onOpenChange={setEditDialogOpen} user={editUser} />
      <UserAdjustBalanceDialog
        open={adjustDialogOpen}
        onOpenChange={setAdjustDialogOpen}
        user={adjustUser}
      />
      <UserBanDialog
        open={banDialogOpen}
        onOpenChange={setBanDialogOpen}
        user={banUser}
        mode={banDialogMode}
      />
    </>
  )
}
