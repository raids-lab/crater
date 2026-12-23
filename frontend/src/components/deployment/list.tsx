// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate } from '@tanstack/react-router'
import type { ColumnDef, HeaderContext } from '@tanstack/react-table'
import { Plus } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import { DataTable } from '@/components/query-table'
import { DataTableColumnHeader } from '@/components/query-table/column-header'

import type { Deployment } from '@/services/api/deployment'

import { ActionBar, useActions } from './actions'
import { Billing, Health, Notice, Progress, Status } from './common'
import { address, deploymentLink, statusOf } from './model'
import { useCapabilities, useDeployments } from './queries'

const statuses = ['running', 'progressing', 'paused', 'stopped', 'degraded'] as const

function Endpoints({ d }: { d: Deployment }) {
  const { t } = useTranslation()
  if (!d.endpoints?.length)
    return t(d.network.ports?.length ? 'deployments.pending' : 'deployments.none')

  return d.endpoints.map((e) => {
    const label = `${t('deployments.' + e.exposure)} · ${e.name}:${e.port}`
    return (
      <div key={e.name} className="truncate" title={[label, address(e)].filter(Boolean).join('\n')}>
        {label}
      </div>
    )
  })
}

export function DeploymentList() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { admin, scope, listOptions, invalidate } = useDeployments()
  const list = useQuery({ ...listOptions, enabled: !!scope, refetchInterval: 15000 })
  const caps = useCapabilities()
  const canCreate = !!caps.data?.canCreate && !caps.isError
  const actions = useActions()
  const getHeader = (key: string) => t('deployments.' + key)
  const header = ({ column }: HeaderContext<Deployment, unknown>) => (
    <DataTableColumnHeader column={column} title={getHeader(column.id)} />
  )

  const columns: ColumnDef<Deployment>[] = [
    {
      accessorKey: 'name',
      header,
      meta: { className: 'w-[18%] min-w-24 max-w-px' },
      filterFn: ({ original: d }, _id, search: string) =>
        [d.name, d.image, d.queue, ...(admin ? [d.userID, d.accountID] : [])]
          .join(' ')
          .toLowerCase()
          .includes(search.trim().toLowerCase()),
      cell: ({ row: { original: d } }) => (
        <Link
          className="text-primary block truncate font-medium hover:underline"
          title={d.name}
          {...deploymentLink(d.name, admin)}
        >
          {d.name}
        </Link>
      ),
    },
    {
      id: 'status',
      accessorFn: statusOf,
      header,
      filterFn: (row, id, selected: string[]) => selected.includes(row.getValue(id)),
      cell: ({ row }) => <Status d={row.original} />,
    },
    {
      accessorKey: 'replicas',
      header,
      meta: { className: 'whitespace-normal text-xs' },
      cell: ({ row }) => <Progress d={row.original} />,
    },
    {
      id: 'health',
      accessorKey: 'reconcileHealth',
      header,
      enableSorting: false,
      meta: { className: 'whitespace-normal' },
      cell: ({ row }) => <Health d={row.original} />,
    },
    {
      accessorKey: 'image',
      header,
      meta: { className: 'w-[15%] min-w-20 max-w-px' },
      cell: ({ row }) => (
        <div className="truncate" title={row.original.image}>
          {row.original.image}
        </div>
      ),
    },
    {
      accessorKey: 'endpoints',
      header,
      enableSorting: false,
      meta: {
        className: 'w-[14%] min-w-20 max-w-px text-xs text-balance wrap-anywhere whitespace-normal',
      },
      cell: ({ row }) => <Endpoints d={row.original} />,
    },
    {
      accessorKey: 'queue',
      header,
      meta: { className: 'w-[12%] min-w-24 max-w-px' },
      cell: ({ row }) => (
        <div className="truncate" title={row.original.queue}>
          {row.original.queue}
        </div>
      ),
    },
  ]
  if (admin) {
    columns.push(
      { id: 'user', accessorKey: 'userID', header },
      { id: 'account', accessorKey: 'accountID', header }
    )
  }
  columns.push({
    id: 'actions',
    header,
    enableHiding: false,
    cell: ({ row }) => <ActionBar menu d={row.original} actions={actions} canCreate={canCreate} />,
  })

  const storageKey = `deployments-${admin ? 'admin' : 'portal'}-${scope}`
  return (
    <>
      <DataTable
        key={storageKey}
        storageKey={storageKey}
        withI18n
        className="min-w-0 [&_td]:px-2 [&_th]:px-2"
        info={{
          title: t('navigation.onlineServices'),
          description: t('deployments.listDescription'),
        }}
        briefChildren={
          <>
            <Billing caps={caps.data} />
            {caps.isError && <Notice warn>{t('deployments.failed')}</Notice>}
          </>
        }
        query={{
          data: list.data,
          isLoading: list.isPending,
          isError: list.isError,
          error: list.error,
          dataUpdatedAt: list.dataUpdatedAt,
          refetch: invalidate,
        }}
        columns={columns}
        getRowId={(d) => d.uid}
        pageSizeOptions={[10, 20, 50, 100]}
        toolbarConfig={{
          getHeader,
          filterInput: {
            key: 'name',
            placeholder: t(admin ? 'deployments.searchAdmin' : 'deployments.search'),
          },
          filterOptions: [
            {
              key: 'status',
              title: getHeader('status'),
              option: statuses.map((value) => ({ value, label: getHeader(value) })),
              showZeroCountOptions: true,
            },
          ],
        }}
      >
        {!admin && (
          <Button
            size="sm"
            disabled={!canCreate}
            onClick={() => navigate({ to: '/portal/deployments/new' })}
          >
            <Plus />
            {t('deployments.create')}
          </Button>
        )}
      </DataTable>
      {actions.dialog}
    </>
  )
}
