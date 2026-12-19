import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import type { ColumnDef } from '@tanstack/react-table'
import { AlertCircleIcon, PlusIcon } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'

import KthenaStatusBadge from '@/components/badge/kthena-status-badge'
import { TimeDistance } from '@/components/custom/time-distance'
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
import { DeploymentNameLink, DeploymentResourceSummary } from './deployment-summary'

type DeploymentListRow = KthenaService | CallableDeployment

export function DeploymentList({ admin = false }: { admin?: boolean }) {
  const { t } = useTranslation()
  const keys = useInferenceKeys(admin)
  const feature = useInferenceStatus(!admin)
  const [tab, setTab] = useState('managed')
  const shared = !admin && tab === 'shared'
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
  const columns = useMemo<ColumnDef<DeploymentListRow>[]>(
    () => [
      {
        accessorKey: 'name',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('kthena.table.name')} />
        ),
        cell: ({ row: { original: row } }) => (
          <DeploymentNameLink id={row.id} name={row.name} admin={admin} linkable={!shared} />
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
      ...(shared
        ? [
            {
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
            } satisfies ColumnDef<DeploymentListRow>,
          ]
        : ([
            {
              accessorKey: 'owner',
              header: t('kthena.detail.owner'),
            },
            {
              id: 'resources',
              header: t('jobs.headers.resources'),
              cell: ({ row: { original: row } }) =>
                'totalResources' in row && (
                  <DeploymentResourceSummary
                    requested={row.totalResources}
                    quotaResources={row.quotaResources}
                    allocatedResources={row.allocatedResources}
                  />
                ),
            },
            {
              accessorKey: 'createdAt',
              header: ({ column }) => (
                <DataTableColumnHeader column={column} title={t('kthena.table.createdAt')} />
              ),
              cell: ({ row: { original: row } }) =>
                'createdAt' in row && <TimeDistance date={row.createdAt} />,
            },
          ] satisfies ColumnDef<DeploymentListRow>[])),
    ],
    [admin, shared, t]
  )
  const hint = feature.isError
    ? 'kthena.form.statusUnavailable'
    : feature.isSuccess && !feature.data.enabled
      ? 'kthena.singleNode.creationDisabled'
      : feature.isSuccess && !feature.data.canCreate
        ? 'kthena.form.creationNotGranted'
        : undefined
  return (
    <div className="min-w-0 space-y-4">
      {!admin && !shared && hint && (
        <Alert variant={feature.isError ? 'destructive' : 'default'}>
          <AlertCircleIcon />
          <AlertDescription className="wrap-anywhere">
            {t(hint)}
            {feature.isError && (
              <Button variant="outline" size="sm" onClick={() => void feature.refetch()}>
                {t('common.refresh')}
              </Button>
            )}
          </AlertDescription>
        </Alert>
      )}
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
        info={{ title: t('navigation.modelDeployments'), description: '' }}
      >
        {!admin && !shared && feature.data?.canCreate && (
          <Button asChild>
            <Link to="/portal/inference-services/actions/new">
              <PlusIcon className="size-4" />
              {t('kthena.form.title')}
            </Link>
          </Button>
        )}
      </DataTable>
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
