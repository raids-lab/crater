import { CircleAlert, TriangleAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'

import TooltipCopy from '@/components/label/tooltop-copy'

import type { ObservedDevice } from '@/services/api/devices'

import { cn } from '@/lib/utils'

import {
  type DeviceFloor,
  deviceHealthTone,
  occupantSourceLabel,
  occupantTitle,
} from './device-floors'
import { deviceLabel } from './device-layout'
import { categoryTones } from './device-tones'

const healthBadge = {
  fault: 'border-destructive/30 bg-destructive/10 text-destructive',
  warning: 'border-highlight-yellow/35 bg-highlight-yellow/10 text-highlight-yellow',
  ok: 'border-highlight-emerald/30 bg-highlight-emerald/10 text-highlight-emerald',
  unknown: 'border-border bg-muted text-muted-foreground',
}

const occupancyBadge = {
  occupied: 'border-foreground/15 bg-foreground/5 text-foreground',
  free: 'border-border bg-muted text-muted-foreground',
  unknown: 'border-highlight-yellow/35 bg-highlight-yellow/10 text-highlight-yellow',
}

export function DeviceCardInfo({
  device,
  floors,
  stale,
}: {
  device: ObservedDevice
  /** Layers that hold this card, in display order. */
  floors: DeviceFloor[]
  stale: boolean
}) {
  const { t } = useTranslation()
  const health = deviceHealthTone(device)
  const conditions = device.conditions ?? []
  const healthKey =
    health === 'fault'
      ? 'fault_reported'
      : health === 'warning'
        ? 'warning_reported'
        : health === 'ok'
          ? device.health
          : 'unknown'

  return (
    <div className="divide-y text-xs">
      <div className="space-y-2 p-3">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="mr-1 font-mono text-sm font-semibold">{deviceLabel(device)}</span>
          <Badge
            variant="outline"
            className={cn('h-5 px-1.5 text-[10px]', occupancyBadge[device.occupancy])}
          >
            {t(`deviceView.states.${device.occupancy}`)}
          </Badge>
          <Badge variant="outline" className={cn('h-5 px-1.5 text-[10px]', healthBadge[health])}>
            {t(`deviceView.health.${healthKey}`)}
          </Badge>
        </div>
        <dl className="text-muted-foreground grid grid-cols-[auto_minmax(0,1fr)] gap-x-2 gap-y-1">
          <dt>{t('deviceView.deviceId')}</dt>
          <dd className="min-w-0">
            <TooltipCopy
              name={device.id}
              className="text-foreground/85 text-left font-mono text-[11px] break-all"
            />
          </dd>
          {device.devicePath && (
            <>
              <dt>{t('deviceView.path')}</dt>
              <dd className="text-foreground/85 font-mono break-all">{device.devicePath}</dd>
            </>
          )}
          {device.pciAddress && (
            <>
              <dt>{t('deviceView.pci')}</dt>
              <dd className="text-foreground/85 font-mono break-all">{device.pciAddress}</dd>
            </>
          )}
        </dl>
      </div>

      {conditions.length > 0 && (
        <div className="space-y-1.5 p-3">
          <p className="text-muted-foreground font-medium">{t('deviceView.healthTitle')}</p>
          <ul className="space-y-1.5">
            {conditions.map((condition, index) => {
              const Icon = condition.severity === 'error' ? CircleAlert : TriangleAlert
              return (
                <li
                  key={`${condition.code}-${index}`}
                  className={cn(
                    'flex items-start gap-1.5',
                    condition.severity === 'error' ? 'text-destructive' : 'text-highlight-yellow'
                  )}
                >
                  <Icon className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
                  <span className="min-w-0 [overflow-wrap:anywhere]">
                    {condition.detail || condition.code}
                    {condition.metric && (
                      <span className="text-muted-foreground ml-1 font-mono text-[11px]">
                        {condition.metric}
                        {condition.value !== undefined ? ` = ${condition.value}` : ''}
                      </span>
                    )}
                  </span>
                </li>
              )
            })}
          </ul>
        </div>
      )}

      <div className="space-y-1.5 p-3">
        {device.occupancy === 'unknown' && (
          <p role="status" className="text-highlight-yellow">
            {t(stale ? 'deviceView.historicalBindings' : 'deviceView.unknownHint')}
          </p>
        )}
        {floors.length > 0 ? (
          <>
            <p className="text-muted-foreground font-medium">
              {t('deviceView.occupiedBy')} · {floors.length}
            </p>
            <ul className="-mx-1.5 space-y-0.5">
              {floors.map((floor) => (
                <li key={floor.key}>
                  <div className="flex w-full min-w-0 items-center gap-2 px-1.5 py-1 text-left">
                    <span
                      className={cn(
                        'size-2 shrink-0 rounded-full',
                        categoryTones[floor.category].dot
                      )}
                      aria-hidden="true"
                    />
                    <span className="text-foreground min-w-0 flex-1 truncate">
                      {occupantTitle(floor.occupant, t)}
                    </span>
                    <span className="text-muted-foreground shrink-0 text-[11px]">
                      {occupantSourceLabel(floor.occupant, t)}
                    </span>
                  </div>
                </li>
              ))}
            </ul>
          </>
        ) : (
          device.occupancy !== 'unknown' && (
            <p className="text-muted-foreground">{t('deviceView.noOccupants')}</p>
          )
        )}
      </div>
    </div>
  )
}
