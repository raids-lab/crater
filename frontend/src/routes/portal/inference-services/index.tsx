import { useQuery } from '@tanstack/react-query'
import { Link, createFileRoute } from '@tanstack/react-router'
import type { ColumnDef } from '@tanstack/react-table'
import { AlertCircleIcon, PlusIcon } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'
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
            to="/portal/inference-services/$id"
            params={{ id: row.original.id }}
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
        header: t('kthena.detail.requestedResources'),
        cell: ({ row }) => {
          const service = row.original
          if (service.phase === 'Stopping') return t('kthena.stop.resourcesReleasing')
          if (service.phase === 'Suspended') return t('kthena.stop.resourcesReleased')
          return <ResourceBadges resources={service.totalResources} />
        },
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
    <div className="space-y-4">
      {feature.isError && (
        <Alert variant="destructive">
          <AlertCircleIcon />
          <AlertDescription>
            {t('kthena.form.statusUnavailable')}
            <Button variant="outline" size="sm" onClick={() => void feature.refetch()}>
              {t('common.refresh')}
            </Button>
          </AlertDescription>
        </Alert>
      )}
      <DataTable
        storageKey="single-node-deployments"
        query={{ ...query, refetch: () => void Promise.all([query.refetch(), feature.refetch()]) }}
        columns={columns}
        withI18n
        info={{
          title: t('navigation.modelDeployments'),
          description: t('kthena.list.description'),
        }}
      >
        {feature.isSuccess && feature.data.enabled && (
          <Button asChild>
            <Link to="/portal/inference-services/actions/new">
              <PlusIcon className="size-4" />
              {t('kthena.form.title')}
            </Link>
          </Button>
        )}
      </DataTable>
    </div>
  )
}
