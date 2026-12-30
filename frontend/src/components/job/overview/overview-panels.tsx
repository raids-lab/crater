import type { PieCustomLayerProps, PieTooltipProps } from '@nivo/pie'
import { useQuery } from '@tanstack/react-query'
import { useAtomValue } from 'jotai'
import {
  ArrowRight,
  ChevronRight,
  Clock,
  FlaskConical,
  Gpu,
  type LucideIcon,
  UsersRound,
} from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardHeader } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'

import AcceleratorBadge from '@/components/badge/accelerator-badge'
import { jobPhases } from '@/components/badge/job-phase-badge'
import NivoPie from '@/components/chart/nivo-pie'
import PieCard from '@/components/chart/pie-card'
import { overviewWaitingId } from '@/components/job/statuses'
import { JobNameCell } from '@/components/label/job-name-label'
import { SegmentedBar, hatchStyle } from '@/components/metrics/segmented-bar'
import { StatList } from '@/components/metrics/stat-list'

import type { INodeBriefInfo } from '@/services/api/cluster'
import type { QueueJob } from '@/services/api/job-queue'
import type { Resource } from '@/services/api/resource'
import { queryJobQueue } from '@/services/query/job-queue'

import { convertKResourceToResource } from '@/utils/resource'
import { atomUserContext, atomUserInfo } from '@/utils/store'

import { cn } from '@/lib/utils'

import { QueueObservedAt, useQueueClock } from '../queue/rows'

interface ActivityCount {
  id: string
  label: string
  value: number
}

interface JobActivityCount extends ActivityCount {
  phases: string[]
  onOpen: (phases: string[]) => void
}

function JobKeyboardLayer({
  dataWithArc,
  centerX,
  centerY,
  arcGenerator,
}: PieCustomLayerProps<JobActivityCount>) {
  return (
    <g transform={`translate(${centerX},${centerY})`}>
      {dataWithArc
        .filter(({ data }) => data.phases.length > 0)
        .map(({ id, data, arc, formattedValue }) => (
          <path
            key={id}
            d={arcGenerator(arc)!}
            fill="transparent"
            pointerEvents="none"
            className="focus-visible:stroke-foreground stroke-transparent outline-none"
            strokeWidth={2}
            role="button"
            tabIndex={0}
            aria-label={`${data.label}: ${formattedValue}`}
            onClick={() => data.onOpen(data.phases)}
            onKeyDown={(event) => {
              if (event.key === 'Enter' || event.key === ' ') {
                event.preventDefault()
                data.onOpen(data.phases)
              }
            }}
          />
        ))}
    </g>
  )
}

function UserSubmissionsTooltip({ datum }: PieTooltipProps<ActivityCount>) {
  return (
    <div className="bg-popover text-popover-foreground w-max max-w-40 rounded-md border px-3 py-2 text-xs break-words shadow-md">
      {datum.data.label}: <strong className="tabular-nums">{datum.formattedValue}</strong>
    </div>
  )
}

interface AcceleratorTotals {
  total: number
  schedulable: number
  used: number
}

interface AcceleratorAllocation extends AcceleratorTotals {
  name: string
  label: string
  clusterAllocatable: number
  clusterUsed: number
}

interface PanelData {
  loading: boolean
  error: boolean
}

const extraPhaseColors: Record<string, string> = {
  Inqueue: 'var(--highlight-indigo)',
  Starting: 'var(--highlight-sky)',
  [overviewWaitingId]: 'var(--highlight-purple)',
}

export interface OverviewMetricCardItem {
  title: string
  description?: string
  badge?: string
  value: ReactNode
  meta?: string
  valueClassName?: string
  icon: LucideIcon
  onPrimaryClick?: () => void
  primaryAriaLabel?: string
  footerLabel: string
  footerValue: ReactNode
  footerDetail?: string
  onFooterClick?: () => void
  footerAriaLabel?: string
}

export function OverviewMetricCards({ items }: { items: OverviewMetricCardItem[] }) {
  return (
    <div className="grid grid-cols-1 gap-4 @xl/main:grid-cols-2 @5xl/main:grid-cols-4">
      {items.map((item) => {
        const Icon = item.icon
        const label = (
          <span
            className={cn(
              'text-muted-foreground flex min-w-0 items-center gap-1.5 text-sm',
              item.description && 'cursor-help'
            )}
            tabIndex={item.description && !item.onPrimaryClick ? 0 : undefined}
          >
            <Icon className="size-4 shrink-0" />
            <span className="truncate">{item.title}</span>
          </span>
        )
        const mainContent = (
          <>
            <div className="flex items-center justify-between gap-2">
              {item.description ? (
                <Tooltip>
                  <TooltipTrigger asChild>{label}</TooltipTrigger>
                  <TooltipContent className="max-w-72">{item.description}</TooltipContent>
                </Tooltip>
              ) : (
                label
              )}
              {item.badge ? (
                <span
                  title={item.badge}
                  className="bg-primary/10 text-primary max-w-28 shrink-0 truncate rounded-full px-2 py-0.5 text-[11px] font-medium"
                >
                  {item.badge}
                </span>
              ) : null}
            </div>
            <div className="flex items-baseline justify-between gap-2">
              <span
                className={cn(
                  'text-2xl leading-none font-semibold tracking-tight tabular-nums @[250px]/card:text-3xl',
                  item.valueClassName
                )}
              >
                {item.value}
              </span>
              {item.meta || item.onPrimaryClick ? (
                <span className="text-muted-foreground flex shrink-0 items-center gap-0.5 text-xs tabular-nums">
                  {item.meta ? <span>{item.meta}</span> : null}
                  {item.onPrimaryClick ? (
                    <ChevronRight className="group-hover:text-foreground size-3.5 shrink-0 transition-transform group-hover:translate-x-0.5" />
                  ) : null}
                </span>
              ) : null}
            </div>
          </>
        )
        const footerContent = (
          <>
            <span className="truncate">{item.footerLabel}</span>
            <span className="flex shrink-0 items-center gap-1 tabular-nums">
              <strong className="text-foreground font-semibold">{item.footerValue}</strong>
              {item.footerDetail ? <span>{item.footerDetail}</span> : null}
              {item.onFooterClick ? (
                <ChevronRight className="size-3.5 shrink-0 transition-transform group-hover:translate-x-0.5" />
              ) : null}
            </span>
          </>
        )

        return (
          <Card key={item.title} className="@container/card gap-0 overflow-hidden py-0 shadow-xs">
            {item.onPrimaryClick ? (
              <button
                type="button"
                onClick={item.onPrimaryClick}
                aria-label={item.primaryAriaLabel}
                className="group hover:bg-muted/30 focus-visible:ring-ring flex flex-1 flex-col gap-2.5 px-5 pt-4 pb-3.5 text-left transition-colors focus-visible:ring-2 focus-visible:outline-none focus-visible:ring-inset"
              >
                {mainContent}
              </button>
            ) : (
              <div className="flex flex-1 flex-col gap-2.5 px-5 pt-4 pb-3.5">{mainContent}</div>
            )}
            {item.onFooterClick ? (
              <button
                type="button"
                onClick={item.onFooterClick}
                aria-label={item.footerAriaLabel}
                className="group bg-muted/30 text-muted-foreground hover:bg-muted/60 hover:text-foreground focus-visible:ring-ring flex items-center justify-between gap-2 border-t px-5 py-2 text-xs transition-colors focus-visible:ring-2 focus-visible:outline-none focus-visible:ring-inset"
              >
                {footerContent}
              </button>
            ) : (
              <div className="bg-muted/30 text-muted-foreground flex items-center justify-between gap-2 border-t px-5 py-2 text-xs">
                {footerContent}
              </div>
            )}
          </Card>
        )
      })}
    </div>
  )
}

function OverviewPanel({
  title,
  icon: Icon,
  description,
  badge,
  action,
  children,
}: {
  title: string
  icon: LucideIcon
  description?: string
  badge?: string
  action?: ReactNode
  children: ReactNode
}) {
  const heading = (
    <h2
      className={cn(
        'flex items-center gap-2 text-base font-semibold',
        description && 'cursor-help'
      )}
      tabIndex={description ? 0 : undefined}
    >
      <Icon className="text-muted-foreground size-4 shrink-0" />
      {title}
    </h2>
  )
  return (
    <Card className="@container/overview-panel min-w-0 gap-4 py-5">
      <CardHeader className="flex items-center justify-between gap-3 px-5">
        <div className="flex min-w-0 items-center gap-2">
          {description ? (
            <Tooltip>
              <TooltipTrigger asChild>{heading}</TooltipTrigger>
              <TooltipContent className="max-w-80">{description}</TooltipContent>
            </Tooltip>
          ) : (
            heading
          )}
          {badge ? (
            <span
              title={badge}
              className="bg-primary/10 text-primary max-w-32 shrink-0 truncate rounded-full px-2 py-0.5 text-[11px] font-medium"
            >
              {badge}
            </span>
          ) : null}
        </div>
        {action && <CardAction className="self-center">{action}</CardAction>}
      </CardHeader>
      <CardContent className="px-5">{children}</CardContent>
    </Card>
  )
}

function PanelPlaceholder({ loading, error, empty }: PanelData & { empty: string }) {
  const { t } = useTranslation()
  if (loading)
    return (
      <div className="space-y-3 py-1" aria-busy="true" aria-label={t('overviewDashboard.loading')}>
        <Skeleton className="h-5 w-full" />
        <Skeleton className="h-5 w-full" />
        <Skeleton className="h-5 w-full" />
      </div>
    )

  return (
    <p role={error ? 'status' : undefined} className="text-muted-foreground py-6 text-sm">
      {error ? t('overviewDashboard.loadError') : empty}
    </p>
  )
}

export function JobActivityPanel({
  rows,
  days,
  account,
  onOpen,
  loading,
  error,
}: PanelData & {
  rows: Omit<JobActivityCount, 'onOpen'>[]
  days: number
  account?: boolean
  onOpen: (phases: string[]) => void
}) {
  const { t } = useTranslation()
  const chartRows = rows.map((row) => ({ ...row, onOpen }))
  return (
    <PieCard
      cardTitle={t('overviewDashboard.jobStatus')}
      icon={FlaskConical}
      cardDescription={t(
        account ? 'overviewDashboard.jobStatusHintAccount' : 'overviewDashboard.jobStatusHint',
        { days }
      )}
    >
      {rows.length ? (
        <NivoPie
          data={chartRows}
          role="group"
          layers={['arcs', 'arcLinkLabels', 'arcLabels', 'legends', JobKeyboardLayer]}
          margin={{ top: 20, right: 80, bottom: 30, left: 80 }}
          arcLinkLabelsDiagonalLength={8}
          arcLinkLabelsStraightLength={8}
          arcLinkLabelsTextOffset={4}
          colors={({ id }) =>
            jobPhases.find((item) => item.value === id)?.color ??
            extraPhaseColors[String(id)] ??
            'var(--highlight-slate)'
          }
          arcLabelsTextColor="#ffffff"
          onClick={({ data }) => {
            if (data.phases.length > 0) onOpen(data.phases)
          }}
        />
      ) : (
        <PanelPlaceholder
          loading={loading}
          error={error}
          empty={t('overviewDashboard.noJobs', { days })}
        />
      )}
    </PieCard>
  )
}

export function UserSubmissionsPanel({
  rows,
  days,
  account,
  loading,
  error,
}: PanelData & { rows: ActivityCount[]; days: number; account?: boolean }) {
  const { t } = useTranslation()
  return (
    <PieCard
      cardTitle={t('overviewDashboard.userSubmissions')}
      icon={UsersRound}
      cardDescription={t(
        account
          ? 'overviewDashboard.userSubmissionsHintAccount'
          : 'overviewDashboard.userSubmissionsHint',
        { days }
      )}
      className="[&>div:last-child]:overflow-visible"
    >
      {rows.length ? (
        <NivoPie
          data={rows}
          margin={{ top: 20, right: 80, bottom: 30, left: 80 }}
          padAngle={Math.min(0.7, 10 / rows.length)}
          cornerRadius={1}
          arcLinkLabelsDiagonalLength={5}
          arcLinkLabelsStraightLength={5}
          arcLinkLabelsTextOffset={4}
          arcLinkLabel={({ data }) => {
            const characters = Array.from(data.label)
            return characters.length > 5 ? `${characters.slice(0, 4).join('')}…` : data.label
          }}
          tooltip={UserSubmissionsTooltip}
          arcLabelsSkipAngle={20}
          arcLinkLabelsSkipAngle={20}
        />
      ) : (
        <PanelPlaceholder
          loading={loading}
          error={error}
          empty={t('overviewDashboard.noJobs', { days })}
        />
      )}
    </PieCard>
  )
}

export function getAcceleratorAllocations(nodes: INodeBriefInfo[], resources: Resource[]) {
  return resources.flatMap(({ name, label }): AcceleratorAllocation[] => {
    let total = 0
    let schedulable = 0
    let used = 0
    let clusterAllocatable = 0
    let clusterUsed = 0
    for (const node of nodes) {
      const allocatable =
        convertKResourceToResource('accelerator', node.allocatable?.[name] ?? '0') ?? 0
      const capacity = convertKResourceToResource('accelerator', node.capacity?.[name] ?? '0') ?? 0
      const requested = convertKResourceToResource('accelerator', node.used?.[name] ?? '0') ?? 0
      total += Math.max(capacity, allocatable)
      clusterAllocatable += allocatable
      clusterUsed += Math.min(allocatable, requested)
      if (!node.schedulableForAccount) continue
      schedulable += allocatable
      used += Math.min(allocatable, requested)
    }
    return total > 0
      ? [{ name, label, total, schedulable, used, clusterAllocatable, clusterUsed }]
      : []
  })
}

const allocatedSwatch = { className: 'bg-primary' }
const freeSwatch = { className: 'bg-primary/25' }
const unavailableSwatch = { style: hatchStyle }

export function AcceleratorPanel({
  rows,
  summary,
  badge,
  onOpen,
  loading,
  error,
}: PanelData & {
  rows: AcceleratorAllocation[]
  summary: AcceleratorTotals
  badge?: string
  onOpen: () => void
}) {
  const { t, i18n } = useTranslation()
  const count = (value: number) => value.toLocaleString(i18n.language)
  const label = (key: string) => t('overviewDashboard.' + key)
  return (
    <OverviewPanel
      title={t('overviewDashboard.accelerators')}
      icon={Gpu}
      description={t('overviewDashboard.acceleratorHint')}
      badge={badge}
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
            {rows.map(({ name, label: modelLabel, total, schedulable, used }) => (
              <li key={name} className="space-y-1.5">
                <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 text-sm">
                  <AcceleratorBadge acceleratorString={name} modelLabel={modelLabel} />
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

function OldestJobs({ rows, username }: { rows: QueueJob[]; username?: string }) {
  const { t } = useTranslation()
  const clock = useQueueClock()
  return (
    <div>
      <div className="text-muted-foreground flex justify-between gap-2 pb-1 text-xs">
        <span>{t('overviewDashboard.oldestJobs')}</span>
        <span>{t('queueBoard.wait')}</span>
      </div>
      <ul className="divide-y">
        {rows.map((job) => (
          <li key={job.jobName} className="flex items-center justify-between gap-2 py-2 text-sm">
            <div className="min-w-0">
              <JobNameCell
                jobInfo={{ name: job.name || job.jobName, jobName: job.jobName }}
                linkable={job.userInfo.username === username}
                nameClassName="max-w-full"
              />
            </div>
            <span className="text-muted-foreground shrink-0 tabular-nums">
              {clock.elapsed(job.createdAt)}
            </span>
          </li>
        ))}
      </ul>
    </div>
  )
}

export function AccountQueuePanel({
  onOpen,
  accountName,
}: {
  onOpen: () => void
  accountName?: string
}) {
  const { t } = useTranslation()
  const user = useAtomValue(atomUserInfo)
  const account = useAtomValue(atomUserContext)
  const query = useQuery(queryJobQueue(user?.id, account?.queue))
  const rows = query.data?.jobs ?? []
  const admitted = rows.filter((job) => job.phase === 'Inqueue').length
  const own = rows.filter((job) => job.userInfo.username === user?.name).length
  return (
    <OverviewPanel
      title={t('queueBoard.accountQueue')}
      icon={Clock}
      description={t('overviewDashboard.accountQueueHint')}
      badge={accountName}
      action={
        <Button variant="ghost" size="sm" onClick={onOpen}>
          {t('queueBoard.viewQueue')}
          <ArrowRight />
        </Button>
      }
    >
      {query.data ? (
        <div className="space-y-4">
          <dl className="grid grid-cols-3 divide-x border-y py-3">
            {[
              { label: t('queueBoard.pending'), value: rows.length - admitted },
              { label: t('queueBoard.admitted'), value: admitted },
              { label: t('overviewDashboard.myJobs'), value: own },
            ].map(({ label, value }) => (
              <div key={label} className="min-w-0 px-3 first:pl-0 sm:px-4">
                <dt className="text-muted-foreground text-xs">{label}</dt>
                <dd className="mt-1 text-xl font-semibold tabular-nums">{value}</dd>
              </div>
            ))}
          </dl>
          {rows.length > 0 ? (
            <QueueObservedAt.Provider
              value={Date.parse(query.data.observedAt) || query.dataUpdatedAt}
            >
              <OldestJobs rows={rows.slice(0, 3)} username={user?.name} />
            </QueueObservedAt.Provider>
          ) : (
            <p className="text-muted-foreground text-sm">{t('overviewDashboard.noQueue')}</p>
          )}
        </div>
      ) : (
        <PanelPlaceholder
          loading={query.isPending}
          error={query.isError}
          empty={t('overviewDashboard.noQueue')}
        />
      )}
    </OverviewPanel>
  )
}
