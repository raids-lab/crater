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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useMutation } from '@tanstack/react-query'
import { Link, linkOptions } from '@tanstack/react-router'
import { ColumnDef } from '@tanstack/react-table'
import { PencilIcon, TrashIcon, UserRoundIcon } from 'lucide-react'
import { PlusCircleIcon } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'

import ResourceBadges from '@/components/badge/resource-badges'
import { DataTableColumnHeader } from '@/components/query-table/column-header'
import { RemoteDataTable } from '@/components/query-table/remote'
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

import { IAccount } from '@/services/api/account'
import { apiAdminAccountList } from '@/services/api/account'
import { apiProjectDelete } from '@/services/api/account'
import { apiAdminGetQueueQuotas } from '@/services/api/queue-quota'
import { handleApiErrorByCode } from '@/services/client'
import { ERROR_DEPENDENCY_CONFLICT, ERROR_RESOURCE_STATUS_ERROR } from '@/services/error_code'
import { adminAccountListKey, invalidateAdminAccountLists } from '@/services/query/pagination-cache'

import useRemoteTableState from '@/hooks/use-remote-table-state'

// Link Options for admin account navigation
const adminAccountDetailLinkOptions = linkOptions({
  to: '/admin/accounts/$id',
  params: { id: '' },
})

const getHeader = (key: string, t: (key: string) => string): string => {
  switch (key) {
    case 'nickname':
      return t('table.headers.nickname')
    case 'deserved':
      return t('table.headers.deserved')
    case 'guaranteed':
      return t('table.headers.guaranteed')
    case 'capability':
      return t('table.headers.capability')
    case 'queueLimit':
      return t('table.headers.queueLimit')
    default:
      return key
  }
}

export const AccountTable = ({
  setIsOpen,
  setCurrentAccount,
}: {
  setIsOpen: (isOpen: boolean) => void
  setCurrentAccount: (account: IAccount | null) => void
}) => {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const tableState = useRemoteTableState('admin_account_management')
  const toolbarConfig = useMemo<DataTableToolbarConfig>(
    () => ({
      globalSearch: {
        enabled: true,
        placeholder: t('table.toolbar.searchPlaceholder'),
      },
      filterOptions: [],
      getHeader: (key: string) => getHeader(key, t),
    }),
    [t]
  )

  const query = useQuery({
    queryKey: [...adminAccountListKey, tableState.params],
    queryFn: ({ signal }) => apiAdminAccountList(tableState.params, signal),
    select: (res) => res.data,
  })
  const defaultQueueQuotaQuery = useQuery({
    queryKey: ['admin', 'queue-quotas'],
    queryFn: () => apiAdminGetQueueQuotas().then((res) => res.data),
    select: (data) => (data.quotas || []).find((quota) => quota.name === 'default')?.quota,
  })

  const { mutate: deleteAccount } = useMutation({
    mutationFn: (account: IAccount) => apiProjectDelete(account.id),
    onSuccess: async (_, account) => {
      await invalidateAdminAccountLists(queryClient)
      toast.success(t('toast.accountDeleted', { name: account.nickname }))
    },
    onError: (error) => {
      handleApiErrorByCode(error, {
        [ERROR_DEPENDENCY_CONFLICT]: (errorResponse) => {
          toast.error(errorResponse.msg || '账户仍有关联资源，不能删除')
        },
        [ERROR_RESOURCE_STATUS_ERROR]: (errorResponse) => {
          toast.error(errorResponse.msg || '账户状态不允许删除')
        },
      })
    },
  })

  const columns = useMemo<ColumnDef<IAccount>[]>(() => {
    const cols: ColumnDef<IAccount>[] = [
      {
        accessorKey: 'nickname',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('table.headers.nickname')} />
        ),
        cell: ({ row }) => {
          return (
            <Link
              to={'/admin/accounts/$id'}
              params={{ id: row.original.id.toString() }}
              preload="intent"
              className="hover:text-primary flex flex-row items-center justify-start gap-2"
            >
              <div className="flex flex-col items-start gap-0.5">{row.getValue('nickname')}</div>
            </Link>
          )
        },
        enableSorting: false,
      },
      {
        accessorKey: 'guaranteed',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('table.headers.guaranteed')} />
        ),
        cell: ({ row }) => {
          return <ResourceBadges resources={row.original.quota.guaranteed} />
        },
        enableSorting: false,
      },
      {
        accessorKey: 'deserved',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('table.headers.deserved')} />
        ),
        cell: ({ row }) => {
          return <ResourceBadges resources={row.original.quota.deserved} />
        },
        enableSorting: false,
      },
      {
        accessorKey: 'capability',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('table.headers.capability')} />
        ),
        cell: ({ row }) => {
          return <ResourceBadges resources={row.original.quota.capability} />
        },
        enableSorting: false,
      },
      {
        accessorKey: 'queueLimit',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('table.headers.queueLimit')} />
        ),
        cell: ({ row }) => {
          if (row.original.name !== 'default') {
            return null
          }
          return <ResourceBadges resources={defaultQueueQuotaQuery.data} />
        },
        enableSorting: false,
      },
      {
        id: 'actions',
        enableHiding: false,
        cell: ({ row }) => {
          return (
            <div className="flex flex-row items-center justify-center gap-1">
              <Link {...adminAccountDetailLinkOptions} params={{ id: row.original.id.toString() }}>
                <Button
                  title={t('table.actions.manageUser')}
                  variant="outline"
                  className="h-8 w-8"
                  size="icon"
                >
                  <UserRoundIcon className="size-4" />
                </Button>
              </Link>
              <Button
                title={t('table.actions.editQuota')}
                variant="outline"
                size="icon"
                className="h-8 w-8"
                onClick={() => {
                  setCurrentAccount(row.original)
                  setIsOpen(true)
                }}
              >
                <PencilIcon className="size-4" />
              </Button>
              <AlertDialog>
                <AlertDialogTrigger asChild>
                  <Button
                    title={t('table.actions.delete')}
                    variant="outline"
                    size="icon"
                    className="h-8 w-8"
                  >
                    <TrashIcon className="size-4" />
                  </Button>
                </AlertDialogTrigger>
                <AlertDialogContent>
                  <AlertDialogHeader>
                    <AlertDialogTitle>{t('table.actions.deleteTitle')}</AlertDialogTitle>
                    <AlertDialogDescription>
                      {t('table.actions.deleteDescription', {
                        name: row.original.nickname,
                      })}
                    </AlertDialogDescription>
                  </AlertDialogHeader>
                  <AlertDialogFooter>
                    <AlertDialogCancel>{t('table.actions.cancel')}</AlertDialogCancel>
                    <AlertDialogAction
                      variant="destructive"
                      onClick={() => deleteAccount(row.original)}
                    >
                      {t('table.actions.delete')}
                    </AlertDialogAction>
                  </AlertDialogFooter>
                </AlertDialogContent>
              </AlertDialog>
            </div>
          )
        },
      },
    ]
    return cols
  }, [defaultQueueQuotaQuery.data, deleteAccount, setCurrentAccount, setIsOpen, t])

  return (
    <RemoteDataTable
      info={{
        title: t('accountManagement.title'),
        description: t('accountManagement.description'),
      }}
      query={query}
      state={tableState}
      columns={columns}
      getRowId={(row) => String(row.id)}
      toolbarConfig={toolbarConfig}
    >
      <Button
        onClick={() => {
          setCurrentAccount(null)
          setIsOpen(true)
        }}
      >
        <PlusCircleIcon className="size-4" />
        {t('accountForm.createButton')}
      </Button>
    </RemoteDataTable>
  )
}
