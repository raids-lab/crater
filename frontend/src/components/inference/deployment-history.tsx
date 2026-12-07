import { formatDuration } from 'date-fns'
import { enUS, ja, ko, zhCN } from 'date-fns/locale'
import { useTranslation } from 'react-i18next'

import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'

import ResourceBadges from '@/components/badge/resource-badges'

import type { KthenaService } from '@/services/api/inference'

import { formatBillingPoints } from '@/utils/billing'

import { DeploymentStatistics } from './deployment-statistics'

const durationLocales = { en: enUS, ja, ko, zh: zhCN }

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
  const duration = history?.podSeconds ?? 0
  const podTime = formatDuration(
    {
      hours: Math.floor(duration / 3600),
      minutes: Math.floor(duration / 60) % 60,
      seconds: duration % 60,
    },
    { locale: durationLocales[language as keyof typeof durationLocales], zero: duration === 0 }
  )
  const rows = [
    [t('kthena.history.configuredReplicas'), service.desiredReplicas],
    [
      t('kthena.detail.requestedResources'),
      <ResourceBadges resources={service.instanceResources ?? {}} />,
    ],
    ...(history
      ? [
          [t('kthena.history.meteredPods'), history.meteredPods],
          [t('kthena.history.podTime'), podTime],
          [t('kthena.history.firstStart'), absoluteTime(history.firstPodStartedAt)],
          [t('kthena.history.lastEnd'), absoluteTime(history.lastPodEndedAt)],
          [t('kthena.history.points'), formatBillingPoints(history.billedPoints)],
          [t('kthena.history.lastSettlement'), absoluteTime(history.lastSettledAt)],
        ]
      : []),
  ]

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
          <dl className="grid grid-cols-2 gap-4 text-sm md:grid-cols-4">
            {rows.map(([label, value]) => (
              <div key={String(label)} className="min-w-0 space-y-1">
                <dt className="text-muted-foreground">{label}</dt>
                <dd className="wrap-anywhere tabular-nums">{value}</dd>
              </div>
            ))}
          </dl>
          {!history && (
            <p className="text-muted-foreground text-sm">
              {t(
                service.historyUnavailable ? 'kthena.history.unavailable' : 'kthena.history.empty'
              )}
            </p>
          )}
        </CardContent>
      </Card>
      <DeploymentStatistics id={service.id} runs={history?.podRuns} admin={admin} />
    </div>
  )
}
