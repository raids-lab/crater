import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import type { ColumnDef } from '@tanstack/react-table'
import { ChevronRightIcon, PlusIcon } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useMediaQuery } from 'usehooks-ts'

import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'

import KthenaStatusBadge from '@/components/badge/kthena-status-badge'
import { TimeDistance } from '@/components/custom/time-distance'
import PageTitle from '@/components/layout/page-title'
import { DataTable } from '@/components/query-table'
import { DataTableColumnHeader } from '@/components/query-table/column-header'

import {
  type CallableDeployment,
  type KthenaService,
  apiListKthenaServices,
  apiListSharedKthenaServices,
} from '@/services/api/inference'

import { useInferenceKeys, useInferenceStatus } from '@/hooks/inference/use-inference-keys'

import { REFETCH_INTERVAL } from '@/lib/constants'

import { DeploymentInvocation } from './deployment-invocation'
import {
  DeploymentCreationNotice,
  DeploymentNameLink,
  DeploymentOwner,
  DeploymentResourceSummary,
} from './deployment-summary'

type DeploymentListRow = KthenaService | CallableDeployment

function CompactDeployment({ row, admin }: { row: DeploymentListRow; admin: boolean }) {
  const { t } = useTranslation()
  const managed = 'owner' in row
  return (
    <div className="min-w-0 space-y-2 py-1 pr-2 whitespace-normal">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <DeploymentNameLink id={row.id} name={row.name} admin={admin} linkable={managed} />
        <KthenaStatusBadge service={row} />
      </div>
      <p className="text-muted-foreground text-xs wrap-anywhere">{row.servedModel || '—'}</p>
      {managed && (
        <>
          <div className="text-muted-foreground flex flex-wrap items-center gap-x-3 text-xs">
            <DeploymentOwner service={row} />
            <TimeDistance date={row.createdAt} />
          </div>
          <details className="group">
            <summary className="text-primary flex w-fit cursor-pointer items-center gap-1 text-xs font-medium">
              <ChevronRightIcon className="size-3.5 group-open:rotate-90" />
              {t('jobs.headers.resources')}
            </summary>
            <div className="bg-muted/40 mt-2 rounded-md p-2">
              <DeploymentResourceSummary requested={row.totalResources} {...row} />
            </div>
          </details>
        </>
      )}
    </div>
  )
}

export function DeploymentList({ admin = false }: { admin?: boolean }) {
  const { t } = useTranslation()
  const keys = useInferenceKeys(admin)
  const feature = useInferenceStatus(!admin)
  const [tab, setTab] = useState('managed')
  const shared = !admin && tab === 'shared'
  const compact = useMediaQuery('(max-width: 1023px)')
  const [selected, setSelected] = useState<string>()
  const query = useQuery({
    queryKey: keys.list(shared),
    queryFn: async ({ queryKey: [, admin, , , shared] }): Promise<DeploymentListRow[]> =>
      (await (shared ? apiListSharedKthenaServices() : apiListKthenaServices(admin))).data,
    refetchInterval: REFETCH_INTERVAL,
  })
  const selectedService = query.data?.find(
    (row): row is CallableDeployment => row.id === selected && 'endpoint' in row
  )
  const columns = useMemo<ColumnDef<DeploymentListRow>[]>(() => {
    const name: ColumnDef<DeploymentListRow> = {
      accessorKey: 'name',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('kthena.table.name')} />
      ),
      meta: { className: 'whitespace-normal wrap-anywhere' },
      cell: ({ row: { original: row } }) =>
        compact ? (
          <CompactDeployment row={row} admin={admin} />
        ) : (
          <DeploymentNameLink id={row.id} name={row.name} admin={admin} linkable={!shared} />
        ),
    }
    const cols: ColumnDef<DeploymentListRow>[] = [name]
    if (!compact)
      cols.push(
        {
          accessorKey: 'servedModel',
          meta: { className: 'whitespace-normal wrap-anywhere' },
          cell: ({ row }) => row.original.servedModel || '—',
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
        }
      )
    if (shared)
      cols.push({
        id: 'access',
        header: t('kthena.detail.tabs.invoke'),
        cell: ({ row: { original: row } }) => (
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={!('endpoint' in row) || !row.endpoint}
            onClick={() => setSelected(row.id)}
          >
            {t('kthena.detail.tabs.invoke')}
          </Button>
        ),
      })
    else if (!compact)
      cols.push(
        {
          accessorKey: 'owner',
          header: t('kthena.detail.owner'),
          cell: ({ row: { original: row } }) => 'owner' in row && <DeploymentOwner service={row} />,
        },
        {
          id: 'resources',
          header: t('jobs.headers.resources'),
          cell: ({ row: { original: row } }) =>
            'totalResources' in row && (
              <DeploymentResourceSummary requested={row.totalResources} {...row} />
            ),
        },
        {
          accessorKey: 'createdAt',
          header: ({ column }) => (
            <DataTableColumnHeader column={column} title={t('kthena.table.createdAt')} />
          ),
          cell: ({ row: { original: row } }) =>
            'createdAt' in row && <TimeDistance date={row.createdAt} />,
        }
      )
    return cols
  }, [admin, compact, shared, t])
  return (
    <div className="min-w-0 space-y-4">
      <PageTitle
        title={t('navigation.modelDeployments')}
        className="flex-row flex-wrap items-center justify-between [&>div:last-child]:w-auto"
      >
        {!admin && !shared && feature.isSuccess && feature.data.canCreate && (
          <Button asChild>
            <Link to="/portal/inference-services/actions/new">
              <PlusIcon className="size-4" />
              {t('kthena.form.title')}
            </Link>
          </Button>
        )}
      </PageTitle>
      {!admin && !shared && <DeploymentCreationNotice status={feature} />}
      {!admin && (
        <Tabs value={tab} onValueChange={setTab}>
          <TabsList>
            <TabsTrigger value="managed">{t('kthena.list.myDeployments')}</TabsTrigger>
            <TabsTrigger value="shared">{t('kthena.list.sharedDeployments')}</TabsTrigger>
          </TabsList>
        </Tabs>
      )}
      <DataTable
        key={tab}
        storageKey={
          admin ? 'admin-deployments' : shared ? 'shared-deployments' : 'single-node-deployments'
        }
        query={{
          data: query.data,
          dataUpdatedAt: query.dataUpdatedAt,
          error: query.error,
          isError: query.isError,
          isLoading: query.isLoading,
          refetch: () =>
            void Promise.all([query.refetch(), ...(!admin && !shared ? [feature.refetch()] : [])]),
        }}
        columns={columns}
        withI18n
      />
      <Dialog
        open={!!selectedService}
        onOpenChange={(open) => {
          if (!open) setSelected(undefined)
        }}
      >
        <DialogContent
          aria-describedby={undefined}
          className="max-h-[calc(100dvh-2rem)] overflow-y-auto sm:max-w-3xl"
        >
          <DialogHeader>
            <DialogTitle className="wrap-anywhere">{selectedService?.name}</DialogTitle>
          </DialogHeader>
          {selectedService && (
            <DeploymentInvocation
              service={{
                phase: selectedService.phase,
                access: { proxyBaseURL: selectedService.endpoint, modelName: selectedService.name },
              }}
            />
          )}
        </DialogContent>
      </Dialog>
    </div>
  )
}
