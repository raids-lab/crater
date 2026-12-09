import { Link } from '@tanstack/react-router'
import { ExternalLink } from 'lucide-react'
import type { CSSProperties } from 'react'
import { useTranslation } from 'react-i18next'

import type { ObservedDevice } from '@/services/api/devices'

import useIsAdmin from '@/hooks/use-admin'

import { cn } from '@/lib/utils'

import {
  type DeviceFloor,
  compactDeviceList,
  deviceKindLabel,
  occupantSourceLabel,
  occupantTitle,
} from './device-floors'
import { primaryOccupantBinding, uniqueProcesses } from './device-layout'
import { categoryTones, layerRowClass } from './device-tones'

/** Contiguous column runs, e.g. positions [0,1,2,5] -> [[0,3],[5,1]]. */
function segments(positions: number[]): [start: number, span: number][] {
  const out: [number, number][] = []
  for (const position of positions) {
    const last = out[out.length - 1]
    if (last && last[0] + last[1] === position) last[1]++
    else out.push([position, 1])
  }
  return out
}

function ownerOf(floor: DeviceFloor) {
  const binding = primaryOccupantBinding(floor.occupant)
  if (!binding || binding.redacted) return undefined
  if (binding.job)
    return [binding.job.userName, binding.job.accountName].filter(Boolean).join(' · ')
  const bindings = floor.occupant.bindings
  return bindings.find((b) => b.owner)?.owner || bindings.find((b) => b.loginUser)?.loginUser
}

export function trackStyle(count: number): CSSProperties {
  return { gridTemplateColumns: `repeat(${count}, minmax(0, 1fr))` }
}

export function DeviceLayerRow({
  floor,
  devices,
  highlighted,
  dimmed,
  activeColumn,
  onHover,
}: {
  floor: DeviceFloor
  devices: ObservedDevice[]
  highlighted: boolean
  dimmed: boolean
  activeColumn: number
  onHover: (key: string | null) => void
}) {
  const { t } = useTranslation()
  const isAdminView = useIsAdmin()
  const tone = categoryTones[floor.category]
  const binding = primaryOccupantBinding(floor.occupant)
  const held = devices.filter((d) => floor.deviceIds.includes(d.id))
  const positions = held.map((d) => devices.indexOf(d))
  const processes = uniqueProcesses(floor.occupant.bindings).length
  const owner = ownerOf(floor)
  const meta = [
    `${deviceKindLabel(held)} ${compactDeviceList(held)}`,
    owner,
    processes ? t('deviceView.processes', { count: processes }) : undefined,
  ].filter(Boolean)

  return (
    <li
      data-floor-key={floor.key}
      className={cn('transition-opacity duration-150', dimmed && 'opacity-40')}
      onMouseEnter={() => onHover(floor.key)}
      onMouseLeave={() => onHover(null)}
    >
      <div
        className={cn(
          layerRowClass,
          'rounded-lg px-2 py-2 transition-colors',
          highlighted ? 'bg-muted/60' : 'hover:bg-muted/40'
        )}
      >
        <div className="flex min-w-0 items-start gap-2">
          <div className="min-w-0 flex-1">
            <div className="flex min-w-0 items-center gap-1.5">
              <span className={cn('size-2 shrink-0 rounded-full', tone.dot)} aria-hidden="true" />
              <span
                className="min-w-0 truncate text-sm font-medium"
                title={occupantTitle(floor.occupant, t)}
              >
                {occupantTitle(floor.occupant, t)}
              </span>
              {binding?.job && !binding.redacted && (
                <Link
                  to={isAdminView ? '/admin/jobs/$name' : '/portal/jobs/detail/$name'}
                  params={{ name: binding.job.jobName }}
                  aria-label={t('deviceView.viewJob')}
                  className="text-muted-foreground hover:text-primary shrink-0"
                >
                  <ExternalLink className="size-3.5" aria-hidden="true" />
                </Link>
              )}
            </div>
            <p className="text-muted-foreground mt-0.5 truncate pl-3.5 text-xs">
              <span className="text-foreground/70">{occupantSourceLabel(floor.occupant, t)}</span>
              {meta.length > 0 && ` · ${meta.join(' · ')}`}
            </p>
          </div>
        </div>

        <div className="grid h-7 gap-1.5" style={trackStyle(devices.length)} aria-hidden="true">
          {devices.map((device, index) => (
            <span
              key={device.id}
              style={{ gridColumn: index + 1, gridRow: 1 }}
              className={cn(
                'my-2.5 rounded-full transition-colors',
                index === activeColumn ? 'bg-foreground/15' : 'bg-muted'
              )}
            />
          ))}
          {segments(positions).map(([start, span]) => (
            <span
              key={start}
              style={{ gridColumn: `${start + 1} / span ${span}`, gridRow: 1 }}
              className={cn(
                'my-1 rounded-full transition-colors',
                highlighted ? tone.barActive : tone.bar
              )}
            />
          ))}
        </div>
      </div>
    </li>
  )
}
