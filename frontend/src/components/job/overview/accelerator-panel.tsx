import { ArrowRight, Gpu } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'

import AcceleratorBadge from '@/components/badge/accelerator-badge'
import { SegmentedBar, hatchStyle } from '@/components/metrics/segmented-bar'
import { StatList } from '@/components/metrics/stat-list'

import type { INodeBriefInfo } from '@/services/api/cluster'
import type { Resource } from '@/services/api/resource'

import { convertKResourceToResource } from '@/utils/resource'

import { OverviewPanel, type PanelData, PanelPlaceholder } from './overview-panels'

export interface AcceleratorTotals {
  total: number
  schedulable: number
  used: number
}

interface AcceleratorAllocation extends AcceleratorTotals {
  name: string
}

export function getAcceleratorAllocations(nodes: INodeBriefInfo[], resources: Resource[]) {
  return resources.flatMap(({ name }): AcceleratorAllocation[] => {
    let total = 0
    let schedulable = 0
    let used = 0
    for (const node of nodes) {
      const allocatable =
        convertKResourceToResource('accelerator', node.allocatable?.[name] ?? '0') ?? 0
      const capacity = convertKResourceToResource('accelerator', node.capacity?.[name] ?? '0') ?? 0
      total += Math.max(capacity, allocatable)
      if (!node.schedulableForAccount) continue
      const requested = convertKResourceToResource('accelerator', node.used?.[name] ?? '0') ?? 0
      schedulable += allocatable
      used += Math.min(allocatable, requested)
    }
    return total > 0 ? [{ name, total, schedulable, used }] : []
  })
}

const allocatedSwatch = { className: 'bg-primary' }
const freeSwatch = { className: 'bg-primary/25' }
const unavailableSwatch = { style: hatchStyle }

export function AcceleratorPanel({
  rows,
  summary,
  onOpen,
  loading,
  error,
  className,
}: PanelData & {
  rows: AcceleratorAllocation[]
  summary: AcceleratorTotals
  onOpen: () => void
  className?: string
}) {
  const { t, i18n } = useTranslation()
  const count = (value: number) => value.toLocaleString(i18n.language)
  const label = (key: string) => t('overviewDashboard.' + key)
  return (
    <OverviewPanel
      title={t('overviewDashboard.accelerators')}
      icon={Gpu}
      description={t('overviewDashboard.acceleratorHint')}
      className={className}
      action={
        <Button variant="ghost" size="sm" onClick={onOpen}>
          {t('queueBoard.nodes')}
          <ArrowRight />
        </Button>
      }
    >
      {rows.length ? (
        <div className="space-y-4">
          <StatList
            items={[
              { key: 'totalCards', label: label('totalCards'), value: count(summary.total) },
              {
                key: 'schedulableCards',
                label: label('schedulableCards'),
                value: count(summary.schedulable),
              },
              {
                key: 'allocatedCards',
                label: label('allocatedCards'),
                value: count(summary.used),
                swatch: allocatedSwatch,
              },
              {
                key: 'freeCards',
                label: label('freeCards'),
                value: count(summary.schedulable - summary.used),
                swatch: freeSwatch,
              },
              {
                key: 'unavailableCards',
                label: label('unavailableCards'),
                value: count(summary.total - summary.schedulable),
                swatch: unavailableSwatch,
              },
            ]}
          />
          <ul className="space-y-3 border-t pt-4">
            {rows.map(({ name, total, schedulable, used }) => (
              <li key={name} className="space-y-1.5">
                <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 text-sm">
                  <AcceleratorBadge acceleratorString={name} />
                  <div className="flex items-baseline gap-2 tabular-nums">
                    <Tooltip>
                      <TooltipTrigger asChild>
                        <span className="cursor-help font-medium" tabIndex={0}>
                          {count(used)} / {count(schedulable)}
                        </span>
                      </TooltipTrigger>
                      <TooltipContent className="max-w-72">
                        {t('overviewDashboard.modelAllocationHint', { total, schedulable, used })}
                      </TooltipContent>
                    </Tooltip>
                    <span className="text-muted-foreground text-xs">
                      {[
                        t('overviewDashboard.unallocated', { count: schedulable - used }),
                        total > schedulable &&
                          t('overviewDashboard.unavailable', { count: total - schedulable }),
                      ]
                        .filter(Boolean)
                        .join(' · ')}
                    </span>
                  </div>
                </div>
                <SegmentedBar
                  label={name}
                  format={count}
                  segments={[
                    {
                      key: 'used',
                      label: label('allocatedCards'),
                      value: used,
                      ...allocatedSwatch,
                    },
                    {
                      key: 'free',
                      label: label('freeCards'),
                      value: schedulable - used,
                      ...freeSwatch,
                    },
                    {
                      key: 'unavailable',
                      label: label('unavailableCards'),
                      value: total - schedulable,
                      ...unavailableSwatch,
                    },
                  ]}
                />
              </li>
            ))}
          </ul>
        </div>
      ) : (
        <PanelPlaceholder
          loading={loading}
          error={error}
          empty={t('overviewDashboard.noAccelerators')}
        />
      )}
    </OverviewPanel>
  )
}
