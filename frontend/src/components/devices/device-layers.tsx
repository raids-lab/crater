import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'

import type { ObservedDevice } from '@/services/api/devices'

import { cn } from '@/lib/utils'

import { DeviceCardInfo } from './device-card-info'
import { buildDeviceFloors, deviceHealthTone } from './device-floors'
import { DeviceLayerRow, trackStyle } from './device-layer-row'
import { deviceLabel } from './device-layout'
import { layerRowClass } from './device-tones'

function tileTone(device: ObservedDevice) {
  const health = deviceHealthTone(device)
  if (health === 'fault') return 'border-destructive/60 bg-destructive/8 text-destructive'
  if (health === 'warning') {
    return 'border-highlight-yellow/60 bg-highlight-yellow/8'
  }
  if (device.occupancy === 'unknown') return 'border-highlight-yellow/60 border-dashed'
  if (device.occupancy === 'occupied') return 'border-foreground/20 bg-card'
  return 'border-border bg-muted/40 text-muted-foreground'
}

/**
 * Card row with one layer per occupant underneath. Every layer shares the
 * card columns, so a party's real cards and any overlap read straight down.
 */
export function DeviceLayers({ devices, stale }: { devices: ObservedDevice[]; stale: boolean }) {
  const { t } = useTranslation()
  const floors = useMemo(() => buildDeviceFloors(devices), [devices])
  const [hoverLayer, setHoverLayer] = useState<string | null>(null)
  const [hoverCard, setHoverCard] = useState<string | null>(null)
  const [cardPopover, setCardPopover] = useState<string | null>(null)

  const focusCard = hoverCard ?? cardPopover
  const activeColumn = focusCard ? devices.findIndex((d) => d.id === focusCard) : -1
  const hoveredLayer = floors.find((f) => f.key === hoverLayer)

  return (
    <div className="@container/layers min-w-0">
      <div className={cn(layerRowClass, 'px-2 pb-2')}>
        <span className="text-muted-foreground hidden self-end pb-1 text-xs @min-[40rem]/layers:block">
          {t('deviceView.occupiedBy')}
        </span>
        <div className="grid gap-1.5" style={trackStyle(devices.length)}>
          {devices.map((device) => {
            const health = deviceHealthTone(device)
            const inLayer = hoveredLayer?.deviceIds.includes(device.id)
            return (
              <Popover
                key={device.id}
                open={cardPopover === device.id}
                onOpenChange={(open) => setCardPopover(open ? device.id : null)}
              >
                <PopoverTrigger asChild>
                  <button
                    type="button"
                    data-device-id={device.id}
                    aria-label={[
                      deviceLabel(device),
                      t(`deviceView.states.${device.occupancy}`),
                      device.occupants.length
                        ? t('deviceView.occupantCount', { count: device.occupants.length })
                        : '',
                      health === 'fault' ? t('deviceView.health.fault_reported') : '',
                      health === 'warning' ? t('deviceView.health.warning_reported') : '',
                    ]
                      .filter(Boolean)
                      .join(' · ')}
                    onMouseEnter={() => setHoverCard(device.id)}
                    onMouseLeave={() => setHoverCard(null)}
                    className={cn(
                      'focus-visible:ring-ring relative flex h-12 min-w-0 flex-col items-center justify-center rounded-md border transition-all hover:shadow-sm focus-visible:ring-2 focus-visible:outline-hidden',
                      tileTone(device),
                      (inLayer || focusCard === device.id) &&
                        'ring-foreground/50 ring-offset-background ring-2 ring-offset-1'
                    )}
                  >
                    <span className="font-mono text-sm leading-none font-semibold tabular-nums">
                      {device.index !== '' ? device.index : '·'}
                    </span>
                    <span className="text-muted-foreground mt-1 text-[10px] leading-none">
                      {deviceLabel(device).split('-')[0]}
                    </span>
                    {(health === 'fault' || health === 'warning') && (
                      <span
                        aria-hidden="true"
                        className={cn(
                          'absolute top-1 right-1 size-1.5 rounded-full',
                          health === 'fault' ? 'bg-destructive' : 'bg-highlight-yellow'
                        )}
                      />
                    )}
                  </button>
                </PopoverTrigger>
                <PopoverContent
                  side="bottom"
                  align="center"
                  className="w-80 max-w-[calc(100vw-2rem)] p-0"
                >
                  <DeviceCardInfo
                    device={device}
                    floors={floors.filter((f) => f.deviceIds.includes(device.id))}
                    stale={stale}
                  />
                </PopoverContent>
              </Popover>
            )
          })}
        </div>
      </div>

      {floors.length > 0 ? (
        <ol className="space-y-0.5 border-t pt-2">
          {floors.map((floor) => (
            <DeviceLayerRow
              key={floor.key}
              floor={floor}
              devices={devices}
              highlighted={
                hoverLayer === floor.key || (!!focusCard && floor.deviceIds.includes(focusCard))
              }
              dimmed={
                focusCard
                  ? !floor.deviceIds.includes(focusCard)
                  : hoverLayer !== null && hoverLayer !== floor.key
              }
              activeColumn={activeColumn}
              onHover={setHoverLayer}
            />
          ))}
        </ol>
      ) : (
        <p className="text-muted-foreground border-t px-2 pt-3 text-xs">
          {t('deviceView.noOccupants')}
        </p>
      )}
    </div>
  )
}
