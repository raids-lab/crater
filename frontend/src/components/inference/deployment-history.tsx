import { useTranslation } from 'react-i18next'

import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'

import ResourceBadges from '@/components/badge/resource-badges'
import { PodDetailFields } from '@/components/codeblock/pod-container-dialog'

import type { KthenaService } from '@/services/api/inference'

import { formatBillingPoints } from '@/utils/billing'
import { dateLocale, formatElapsedSeconds } from '@/utils/formatter'

import { DeploymentMetrics } from './deployment-metrics'

export function DeploymentHistory({
  service,
  admin = false,
}: {
  service: KthenaService
  admin?: boolean
}) {
  const { t, i18n } = useTranslation()
  const language = i18n.resolvedLanguage || 'zh'
  const date = new Intl.DateTimeFormat(language, { dateStyle: 'medium', timeStyle: 'medium' })
  const absoluteTime = (value?: string) => (value ? date.format(new Date(value)) : '—')
  const history = service.history
  const rows: Array<readonly [string, React.ReactNode]> = [
    [t('kthena.history.configuredReplicas'), service.desiredReplicas],
    [
      t('kthena.detail.requestedResources'),
      <ResourceBadges resources={service.instanceResources ?? {}} />,
    ],
  ]
  if (history)
    rows.push(
      [t('kthena.history.meteredPods'), history.meteredPods],
      [
        t('kthena.history.podTime'),
        formatElapsedSeconds(history.podSeconds, dateLocale(language), history.podSeconds === 0),
      ],
      [t('kthena.history.firstStart'), absoluteTime(history.firstPodStartedAt)],
      [t('kthena.history.lastEnd'), absoluteTime(history.lastPodEndedAt)],
      [
        t('kthena.history.points'),
        history.lastSettledAt ? formatBillingPoints(history.billedPoints) : '—',
      ],
      [t('kthena.history.lastSettlement'), absoluteTime(history.lastSettledAt)]
    )

  return (
    <div className="space-y-6">
      <Card className="max-w-5xl">
        <CardHeader>
          <CardTitle>{t('kthena.history.summary')}</CardTitle>
          {service.phase === 'Suspended' && (
            <CardDescription>{t('kthena.stop.resourcesReleased')}</CardDescription>
          )}
        </CardHeader>
        <CardContent className="space-y-4">
          <PodDetailFields columns="grid-cols-2 gap-4 tabular-nums md:grid-cols-4" fields={rows} />
          {history?.settlementBlocked && (
            <p role="status" className="text-highlight-orange text-sm">
              {t('kthena.history.settlementBlocked')}
            </p>
          )}
          {!history && (
            <p className="text-muted-foreground text-sm">
              {t(
                service.historyUnavailable ? 'kthena.history.unavailable' : 'kthena.history.empty'
              )}
            </p>
          )}
        </CardContent>
      </Card>
      <DeploymentMetrics id={service.id} runs={history?.podRuns ?? []} admin={admin} />
    </div>
  )
}
