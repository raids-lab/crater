import { useQuery } from '@tanstack/react-query'
import { Link, createFileRoute } from '@tanstack/react-router'
import type { ColumnDef } from '@tanstack/react-table'
import { t } from 'i18next'
import { PlusIcon } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import KthenaStatusBadge from '@/components/badge/kthena-status-badge'
import ResourceBadges from '@/components/badge/resource-badges'
import { TimeDistance } from '@/components/custom/time-distance'
import { DataTable } from '@/components/query-table'
import { DataTableColumnHeader } from '@/components/query-table/column-header'

import { type KthenaService, apiListKthenaServices } from '@/services/api/inference'

import { useInferenceKeys, useInferenceStatus } from '@/hooks/inference/use-inference-keys'

import { REFETCH_INTERVAL } from '@/lib/constants'

export const Route = createFileRoute('/portal/inference-services/')({
  component: DeploymentsPage,
  loader: () => ({ crumb: t('navigation.modelDeployments') }),
})

function DeploymentsPage() {
  const { t } = useTranslation()
  const keys = useInferenceKeys()
  const feature = useInferenceStatus()
  const query = useQuery({
    queryKey: keys.scope,
    queryFn: async () => (await apiListKthenaServices()).data,
    refetchInterval: REFETCH_INTERVAL,
  })
  const columns = useMemo<ColumnDef<KthenaService>[]>(
    () => [
      {
        accessorKey: 'name',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('kthena.table.name')} />
        ),
        cell: ({ row }) => (
          <Link
            className="font-medium hover:underline"
            to="/portal/inference-services/$name"
            params={{ name: row.original.name }}
          >
            {row.original.name}
          </Link>
        ),
      },
      {
        accessorKey: 'servedModel',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('kthena.table.model')} />
        ),
      },
      {
        accessorKey: 'phase',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('kthena.table.status')} />
        ),
        cell: ({ row }) => <KthenaStatusBadge service={row.original} />,
      },
      {
        id: 'resources',
        header: t('kthena.detail.runtimeResources'),
        cell: ({ row }) => <ResourceBadges resources={row.original.totalResources} />,
      },
      {
        accessorKey: 'createdAt',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('kthena.table.createdAt')} />
        ),
        cell: ({ row }) => <TimeDistance date={row.original.createdAt} />,
      },
    ],
    [t]
  )
  return (
    <DataTable
      storageKey="single-node-deployments"
      query={query}
      columns={columns}
      withI18n
      info={{ title: t('navigation.modelDeployments'), description: t('kthena.list.description') }}
    >
      {feature.data?.enabled && (
        <Button asChild>
          <Link to="/portal/inference-services/actions/new">
            <PlusIcon className="size-4" />
            {t('kthena.form.title')}
          </Link>
        </Button>
      )}
    </DataTable>
  )
}
