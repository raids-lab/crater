import { Zap } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'

import type { IClusterNodeGPU } from '@/services/api/cluster'
import { type DeviceNode, useDeviceView } from '@/services/api/devices'

import { cn } from '@/lib/utils'

import { DeviceHardwareCard } from './device-hardware-card'
import { DeviceLayers } from './device-layers'
import { type DeviceDisplayGroup, deviceDisplayGroups } from './device-layout'
import { DeviceSourceStatus } from './device-source-status'

const pill = 'h-5 px-2 text-[10px] font-medium tabular-nums'

function DeviceGroupCard({
  group,
  node,
  loading,
  refreshError,
}: {
  group: DeviceDisplayGroup
  node?: DeviceNode
  loading: boolean
  refreshError: boolean
}) {
  const { t } = useTranslation()
  const { devices } = group
  const count = (state: string) => devices.filter((d) => d.occupancy === state).length
  const unknown = count('unknown')

  return (
    <Card className="min-w-0">
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
          <CardTitle className="flex min-w-0 items-center gap-2 text-base">
            <Zap className="size-4 shrink-0" aria-hidden="true" />
            <span className="min-w-0 [overflow-wrap:anywhere]">
              {t('nodeDetail.gpu.allocationStatus')}
            </span>
            <DeviceSourceStatus node={node} refreshError={refreshError} />
          </CardTitle>
          {devices.length > 0 && (
            <div className="flex flex-wrap gap-1.5">
              <Badge variant="outline" className={cn(pill, 'border-foreground/15 bg-foreground/5')}>
                {t('deviceView.occupancyCount', { count: count('occupied') })}
              </Badge>
              <Badge variant="outline" className={cn(pill, 'bg-muted text-muted-foreground')}>
                {t('deviceView.freeDeviceCount', { count: count('free') })}
              </Badge>
              {unknown > 0 && (
                <Badge
                  variant="outline"
                  className={cn(
                    pill,
                    'border-highlight-yellow/35 bg-highlight-yellow/10 text-highlight-yellow'
                  )}
                >
                  {t('deviceView.unknownDeviceCount', { count: unknown })}
                </Badge>
              )}
            </div>
          )}
        </div>
      </CardHeader>
      <CardContent className="min-w-0 space-y-3">
        {node?.stale && (
          <p role="status" className="text-highlight-yellow text-xs">
            {t('deviceView.historicalBindings')}
          </p>
        )}
        {devices.length === 0 ? (
          <p role="status" className="text-muted-foreground text-xs">
            {t(loading ? 'deviceView.loading' : 'deviceView.unavailable')}
          </p>
        ) : (
          <DeviceLayers devices={devices} stale={Boolean(node?.stale)} />
        )}
      </CardContent>
    </Card>
  )
}

export function DevicePanel({ node, gpuDetail }: { node: string; gpuDetail?: IClusterNodeGPU }) {
  const { t } = useTranslation()
  const query = useDeviceView(node)
  const data = query.data?.nodes.find((n) => n.node === node)
  const groups = deviceDisplayGroups(data?.devices ?? [], gpuDetail?.gpuDevices ?? [])

  if (!groups.length) {
    if (!gpuDetail?.haveGPU) return null
    return (
      <Card className="min-w-0">
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-base">
            <Zap className="size-4 shrink-0" aria-hidden="true" />
            <span>{t('nodeDetail.gpu.allocationStatus')}</span>
            <DeviceSourceStatus node={data} refreshError={query.isError} />
          </CardTitle>
        </CardHeader>
        <CardContent>
          <p role="status" className="text-muted-foreground text-xs">
            {t(query.isPending ? 'deviceView.loading' : 'deviceView.unavailable')}
          </p>
        </CardContent>
      </Card>
    )
  }

  return (
    <div className="@container/devices min-w-0 space-y-4">
      {groups.map((group) => (
        <div
          key={group.key}
          className="grid min-w-0 grid-cols-1 items-stretch gap-4 @min-[60rem]/devices:grid-cols-[minmax(17rem,21rem)_minmax(0,1fr)]"
        >
          <DeviceHardwareCard group={group} />
          <DeviceGroupCard
            group={group}
            node={data}
            loading={query.isPending}
            refreshError={query.isError}
          />
        </div>
      ))}
    </div>
  )
}
