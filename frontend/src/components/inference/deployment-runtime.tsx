import type { ColumnDef } from '@tanstack/react-table'
import { AlertCircleIcon, LogsIcon } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'

import { getKthenaDisplayState, getKthenaStatusLabel } from '@/components/badge/kthena-status-badge'
import DetailPageLog from '@/components/codeblock/detail-page-log'
import { podDetailColumns } from '@/components/job/detail/pod-detail-columns'
import { NothingCore } from '@/components/placeholder/nothing'
import { DataTable } from '@/components/query-table'

import { type KthenaPod, type KthenaService, kthenaPodPath } from '@/services/api/inference'

import { useInferenceKeys } from '@/hooks/inference/use-inference-keys'

import { DeploymentHistory } from './deployment-history'

function PodStatus({ pod }: { pod: KthenaPod }) {
  const { t } = useTranslation()
  return (
    <div className="space-y-1">
      <Badge variant="secondary">
        {t(`kthena.runtime.stage.${pod.stage}`, { defaultValue: pod.stage })}
      </Badge>
      {pod.reason && <p className="text-muted-foreground text-xs wrap-anywhere">{pod.reason}</p>}
    </div>
  )
}

export function DeploymentRuntime({
  service,
  admin = false,
  updatedAt,
  refresh,
}: {
  service: KthenaService
  admin?: boolean
  updatedAt: number
  refresh: () => void
}) {
  const { t } = useTranslation()
  const keys = useInferenceKeys(admin)
  const [selectedUID, setSelectedUID] = useState('')
  const pods = service.pods ?? []
  const current = pods.find((pod) => pod.uid === selectedUID) ?? pods[0]
  const regularContainers =
    current?.containers.filter((container) => !container.isInitContainer) ?? []
  const rows = pods.map((pod) => ({
    ...pod,
    nodename: pod.nodeName,
    resource: pod.resources,
    terminating: pod.stage === 'terminating',
  }))
  const columns: ColumnDef<(typeof rows)[number]>[] = [
    {
      accessorKey: 'name',
      header: t('podLogs.name'),
      cell: ({ row }) => <span className="font-mono">{row.original.name}</span>,
    },
    ...podDetailColumns<(typeof rows)[number]>((column) => t(`kthena.runtime.column.${column}`)),
    {
      id: 'readiness',
      header: t('kthena.runtime.readiness'),
      cell: ({ row }) => <PodStatus pod={row.original} />,
    },
    {
      id: 'actions',
      cell: ({ row }) => (
        <Button
          type="button"
          size="sm"
          variant="outline"
          aria-pressed={row.original.uid === current?.uid}
          onClick={() => setSelectedUID(row.original.uid)}
        >
          <LogsIcon /> {t('kthena.runtime.logs')}
        </Button>
      ),
    },
  ]
  const state = getKthenaDisplayState(service)
  const groups = service.runtimeGroups ?? []

  return (
    <div className="space-y-4 pb-4">
      {service.diagnostics?.map((message) => (
        <Alert
          key={JSON.stringify(message)}
          variant={message.level === 'error' ? 'destructive' : 'default'}
        >
          <AlertCircleIcon />
          <AlertTitle className="line-clamp-none wrap-anywhere">{message.reason}</AlertTitle>
          <AlertDescription className="wrap-anywhere">
            {message.reason === 'RoutingResourcesMissing'
              ? t('kthena.singleNode.routingPending')
              : message.message}
          </AlertDescription>
        </Alert>
      ))}
      {!current ? (
        state === 'suspended' || state === 'failed' ? (
          <DeploymentHistory service={service} admin={admin} />
        ) : (
          <NothingCore
            className="min-h-48 text-center"
            title={getKthenaStatusLabel(state).description ?? t('kthena.runtime.noPods')}
          />
        )
      ) : (
        <>
          {groups.length > 1 && (
            <div className="flex flex-wrap gap-4 text-sm">
              {groups.map((group) => (
                <div key={group.name} className="space-y-1">
                  <p className="font-mono wrap-anywhere">{group.name}</p>
                  {group.roles.map((role) => (
                    <p key={role.name} className="text-muted-foreground">
                      {role.name} · {role.readyInstances}/{role.desiredInstances}{' '}
                      {t('kthena.singleNode.readyReplicas')}
                    </p>
                  ))}
                </div>
              ))}
            </div>
          )}
          {pods.length > 1 && (
            <DataTable
              storageKey="inference-deployment-pods"
              query={{
                data: rows,
                isLoading: false,
                isError: false,
                error: null,
                dataUpdatedAt: updatedAt,
                refetch: refresh,
              }}
              columns={columns}
              withI18n
            />
          )}
          <DetailPageLog
            key={current.uid}
            namespacedName={current}
            source={{
              path: kthenaPodPath(service.id, current.name, admin),
              uid: current.uid,
              containers: current.containers,
              queryScope: keys.detail(service.id),
            }}
            pod={{
              ...current,
              terminating: current.stage === 'terminating',
              stage:
                current.stage === 'ready' || current.stage === 'terminating'
                  ? undefined
                  : current.stage,
            }}
            instanceFields={[
              [
                t('kthena.runtime.instance'),
                [current.role, current.instance].filter(Boolean).join(' · ') || '—',
              ],
              regularContainers.length > 1 && [
                t('kthena.runtime.readyContainers'),
                `${regularContainers.filter((container) => container.ready).length}/${regularContainers.length}`,
              ],
            ]}
          />
        </>
      )}
    </div>
  )
}
