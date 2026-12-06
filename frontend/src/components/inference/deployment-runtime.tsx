import type { ColumnDef } from '@tanstack/react-table'
import { LogsIcon } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'

import { getKthenaDisplayState, getKthenaStatusLabel } from '@/components/badge/kthena-status-badge'
import NodeBadges from '@/components/badge/node-badges'
import PodPhaseLabel from '@/components/badge/pod-phase-badge'
import ResourceBadges from '@/components/badge/resource-badges'
import DetailPageLog from '@/components/codeblock/detail-page-log'
import { TimeDistance } from '@/components/custom/time-distance'
import { podDetailColumns } from '@/components/job/detail/pod-detail-columns'
import TooltipCopy from '@/components/label/tooltop-copy'
import { NothingCore } from '@/components/placeholder/nothing'
import { DataTable } from '@/components/query-table'

import { type KthenaPod, type KthenaService, kthenaPodPath } from '@/services/api/inference'

import { useInferenceKeys } from '@/hooks/inference/use-inference-keys'

import { DeploymentHistory } from './deployment-history'

function PodStatus({ pod, showReason = true }: { pod: KthenaPod; showReason?: boolean }) {
  const { t } = useTranslation()
  return (
    <div className="space-y-1">
      <p>{t(`kthena.runtime.stage.${pod.stage}`, { defaultValue: pod.stage })}</p>
      {showReason && pod.reason && (
        <p className="text-muted-foreground text-xs wrap-anywhere">{pod.reason}</p>
      )}
    </div>
  )
}

export function DeploymentRuntime({
  service,
  updatedAt,
  refresh,
}: {
  service: KthenaService
  updatedAt: number
  refresh: () => void
}) {
  const { t } = useTranslation()
  const keys = useInferenceKeys()
  const [selectedUID, setSelectedUID] = useState('')
  const pods = service.pods ?? []
  const current = pods.find((pod) => pod.uid === selectedUID) ?? pods[0]
  const rows = pods.map((pod) => ({ ...pod, nodename: pod.nodeName, resource: pod.resources }))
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
        <Alert key={message.reason} variant={message.level === 'error' ? 'destructive' : 'default'}>
          <AlertTitle className="col-start-1">{message.reason}</AlertTitle>
          <AlertDescription className="col-start-1 wrap-anywhere">
            {message.reason === 'RoutingResourcesMissing'
              ? t('kthena.singleNode.routingPending')
              : message.message}
          </AlertDescription>
        </Alert>
      ))}
      {!current ? (
        state === 'suspended' || state === 'failed' ? (
          <DeploymentHistory service={service} />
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
              path: kthenaPodPath(service.id, current.name),
              uid: current.uid,
              containers: current.containers.map((container) => ({
                ...container,
                node: current.nodeName ?? '',
              })),
              queryScope: keys.detail(service.id),
            }}
          >
            <fieldset className="border-input min-w-0 space-y-3 rounded-lg border p-4 shadow-xs">
              <legend className="-ml-1 px-2 text-sm font-medium">
                {t('kthena.runtime.podInfo')}
              </legend>
              <p className="font-mono text-sm font-medium wrap-anywhere">{current.name}</p>
              <div className="flex flex-wrap items-center gap-x-3 gap-y-2 text-sm">
                <PodPhaseLabel podPhase={current.phase} nodeName={current.nodeName} />
                <PodStatus pod={current} showReason={false} />
              </div>
              <dl className="grid grid-cols-2 gap-3 text-sm">
                {[
                  [t('kthena.runtime.namespace'), current.namespace],
                  [
                    t('kthena.runtime.column.nodename'),
                    current.nodeName ? <NodeBadges nodes={[current.nodeName]} /> : '—',
                  ],
                  [
                    t('kthena.runtime.column.ip'),
                    current.ip ? <TooltipCopy name={current.ip} className="font-mono" /> : '—',
                  ],
                  [t('kthena.table.createdAt'), <TimeDistance date={current.createdAt} />],
                  [
                    t('kthena.runtime.instance'),
                    [current.role, current.instance].filter(Boolean).join(' · ') || '—',
                  ],
                  [
                    t('kthena.runtime.readyContainers'),
                    `${current.containers.filter((container) => !container.isInitContainer && container.ready).length}/${current.containers.filter((container) => !container.isInitContainer).length}`,
                  ],
                ].map(([label, value]) => (
                  <div key={String(label)} className="min-w-0 space-y-1">
                    <dt className="text-muted-foreground">{label}</dt>
                    <dd className="wrap-anywhere">{value}</dd>
                  </div>
                ))}
                <div className="col-span-full space-y-1">
                  <dt className="text-muted-foreground">{t('kthena.detail.requestedResources')}</dt>
                  <dd>
                    <ResourceBadges resources={current.resources} />
                  </dd>
                </div>
              </dl>
              {current.stage !== 'blocked' && (current.reason || current.message) && (
                <p role="status" className="text-muted-foreground text-sm wrap-anywhere">
                  {[current.reason, current.message].filter(Boolean).join(' · ')}
                </p>
              )}
            </fieldset>
          </DetailPageLog>
        </>
      )}
    </div>
  )
}
