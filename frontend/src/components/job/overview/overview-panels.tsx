import type { LucideIcon } from 'lucide-react'
import { FlaskConical, UsersRound } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Card, CardAction, CardContent, CardHeader } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'

import { getJobPhaseLabel, jobPhases } from '@/components/badge/job-phase-badge'
import { PhaseBadge } from '@/components/badge/phase-badge'
import { SegmentedBar } from '@/components/metrics/segmented-bar'

import type { JobDisplayPhaseValue } from '@/services/api/vcjob'

import { cn } from '@/lib/utils'

export interface PanelData {
  loading: boolean
  error: boolean
}

interface ActivityCount {
  id: string
  label: string
  value: number
}

const extraPhaseColors: Record<string, string> = {
  Inqueue: 'var(--highlight-indigo)',
  Starting: 'var(--highlight-sky)',
}

const phaseColor = (id: string) =>
  jobPhases.find((item) => item.value === id)?.color ??
  extraPhaseColors[id] ??
  'var(--highlight-slate)'

export function OverviewPanel({
  title,
  icon: Icon,
  description,
  action,
  className,
  children,
}: {
  title: string
  icon: LucideIcon
  description?: string
  action?: ReactNode
  className?: string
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
    <Card className={cn('@container/overview-panel min-w-0 gap-4 py-5 shadow-xs', className)}>
      <CardHeader className="flex min-h-8 items-center justify-between gap-3 px-5">
        {description ? (
          <Tooltip>
            <TooltipTrigger asChild>{heading}</TooltipTrigger>
            <TooltipContent className="max-w-80">{description}</TooltipContent>
          </Tooltip>
        ) : (
          heading
        )}
        {action && <CardAction className="-my-1 -mr-2 self-center">{action}</CardAction>}
      </CardHeader>
      <CardContent className="px-5">{children}</CardContent>
    </Card>
  )
}

export function PanelPlaceholder({ loading, error, empty }: PanelData & { empty: string }) {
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
  onOpen,
  loading,
  error,
}: PanelData & {
  rows: { id: string; phase: JobDisplayPhaseValue; value: number; filterable: boolean }[]
  days: number
  onOpen: (phase: string) => void
}) {
  const { t, i18n } = useTranslation()
  const count = (value: number) => value.toLocaleString(i18n.language)
  return (
    <OverviewPanel
      title={t('overviewDashboard.jobStatus')}
      icon={FlaskConical}
      description={t('overviewDashboard.jobStatusHint', { days })}
    >
      {rows.length ? (
        <div className="space-y-3">
          <SegmentedBar
            label={t('overviewDashboard.jobStatus')}
            format={count}
            segments={rows.map(({ id, phase, value }) => ({
              key: id,
              label: getJobPhaseLabel(phase).label,
              value,
              style: { backgroundColor: phaseColor(id) },
            }))}
          />
          <ul className="divide-y">
            {rows.map(({ id, phase, value, filterable }) => (
              <li key={id} className="flex items-center justify-between gap-3 py-1.5 text-sm">
                <PhaseBadge
                  phase={phase}
                  getPhaseLabel={getJobPhaseLabel}
                  onClick={filterable ? () => onOpen(id) : undefined}
                />
                <span className="font-medium tabular-nums">{count(value)}</span>
              </li>
            ))}
          </ul>
        </div>
      ) : (
        <PanelPlaceholder
          loading={loading}
          error={error}
          empty={t('overviewDashboard.noJobs', { days })}
        />
      )}
    </OverviewPanel>
  )
}

export function UserSubmissionsPanel({
  rows,
  days,
  loading,
  error,
}: PanelData & { rows: ActivityCount[]; days: number }) {
  const { t, i18n } = useTranslation()
  const top = rows.slice(0, 5)
  const other = rows.slice(5)
  const max = Math.max(1, ...top.map(({ value }) => value))
  const count = (value: number) => value.toLocaleString(i18n.language)
  const row = 'grid grid-cols-[minmax(0,8rem)_minmax(0,1fr)_3.5rem] items-center gap-3'
  return (
    <OverviewPanel
      title={t('overviewDashboard.userSubmissions')}
      icon={UsersRound}
      description={t('overviewDashboard.userSubmissionsHint', { days })}
    >
      {rows.length ? (
        <div>
          <div className={cn(row, 'text-muted-foreground pb-1 text-xs')}>
            <span>{t('overviewDashboard.user')}</span>
            <span className="col-span-2 text-right">{t('overviewDashboard.submittedJobs')}</span>
          </div>
          <dl className="divide-y">
            {top.map(({ id, label, value }) => (
              <div key={id} className={cn(row, 'py-2 text-sm')}>
                <dt className="truncate" title={label}>
                  {label}
                </dt>
                <dd aria-hidden className="bg-muted h-2 overflow-hidden rounded-full">
                  <div
                    className="bg-primary/80 h-full rounded-full"
                    style={{ width: `${(value / max) * 100}%` }}
                  />
                </dd>
                <dd className="text-right font-medium tabular-nums">{count(value)}</dd>
              </div>
            ))}
            {other.length > 0 && (
              <div className={cn(row, 'text-muted-foreground py-2 text-sm')}>
                <dt className="col-span-2 truncate">
                  {t('overviewDashboard.otherUsers', { count: other.length })}
                </dt>
                <dd className="text-right tabular-nums">
                  {count(other.reduce((sum, item) => sum + item.value, 0))}
                </dd>
              </div>
            )}
          </dl>
        </div>
      ) : (
        <PanelPlaceholder
          loading={loading}
          error={error}
          empty={t('overviewDashboard.noJobs', { days })}
        />
      )}
    </OverviewPanel>
  )
}
