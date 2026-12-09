import { CircleAlert, TriangleAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'

import SimpleTooltip from '@/components/label/simple-tooltip'

import type { DeviceNode } from '@/services/api/devices'

import { useIsMobile } from '@/hooks/use-mobile'

import { cn } from '@/lib/utils'

import { deviceSourceRows } from './device-layout'

export function DeviceSourceStatus({
  node,
  refreshError,
}: {
  node?: DeviceNode
  refreshError: boolean
}) {
  const { t, i18n } = useTranslation()
  const isMobile = useIsMobile()
  const rows = deviceSourceRows(node?.sources ?? {})
  const hasUnresolved = Boolean(node?.bindings.some((b) => b.resolution === 'unresolved'))
  const hasUnmatchedInventory = Boolean(
    node && (node.summary.unmatched > 0 || node.summary.unclassified > 0)
  )
  const missing =
    rows.some((row) => !row.available) ||
    Boolean(node?.stale) ||
    refreshError ||
    hasUnresolved ||
    hasUnmatchedInventory

  const ariaLabel = t(missing ? 'deviceView.informationMissing' : 'deviceView.sourceStatus')

  const statusContent = (
    <div className="max-w-72 space-y-2 py-1 text-left text-xs font-normal tracking-normal normal-case">
      {missing && (
        <p className="text-highlight-yellow font-medium">{t('deviceView.informationMissing')}</p>
      )}
      <ul className="space-y-1.5">
        {rows.map(({ name, available }) => (
          <li
            key={name}
            className={cn('flex items-center gap-2', !available && 'text-highlight-yellow')}
          >
            {!available && <TriangleAlert className="size-3 shrink-0" aria-hidden="true" />}
            <span>
              {t(`deviceView.sources.${name}`)} ·{' '}
              {t(available ? 'deviceView.available' : 'deviceView.sourceUnavailable')}
            </span>
          </li>
        ))}
      </ul>
      {node?.stale && <p className="text-highlight-yellow">{t('deviceView.stale')}</p>}
      {refreshError && (
        <p className="text-highlight-yellow">{t('deviceView.refreshUnavailable')}</p>
      )}
      {hasUnresolved && <p className="text-highlight-yellow">{t('deviceView.unresolvedHint')}</p>}
      {hasUnmatchedInventory && node && (
        <p className="text-highlight-yellow">
          {t('deviceView.inventoryNotice', { ...node.summary })}
        </p>
      )}
      {node && (
        <p className="border-t border-current/20 pt-2 opacity-80">
          {t('deviceView.updatedAt')}:{' '}
          {new Date(node.collectedAt).toLocaleString(i18n.resolvedLanguage)}
        </p>
      )}
    </div>
  )

  const icon = (
    <CircleAlert
      className={cn(
        'size-3.5 shrink-0',
        missing ? 'text-highlight-yellow' : 'text-muted-foreground hover:text-foreground'
      )}
      aria-hidden="true"
    />
  )

  if (isMobile) {
    return (
      <Popover>
        <PopoverTrigger asChild>
          <button
            type="button"
            aria-label={ariaLabel}
            className="focus-visible:ring-ring inline-flex size-6 items-center justify-center rounded-sm focus-visible:ring-2 focus-visible:outline-hidden"
          >
            {icon}
          </button>
        </PopoverTrigger>
        <PopoverContent align="start" className="w-72 p-3">
          {statusContent}
        </PopoverContent>
      </Popover>
    )
  }

  return (
    <SimpleTooltip ariaLabel={ariaLabel} tooltip={statusContent}>
      <span className="inline-flex cursor-help items-center">{icon}</span>
    </SimpleTooltip>
  )
}
