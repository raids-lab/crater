import { useTranslation } from 'react-i18next'

import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'

import { PodDetailFields } from '@/components/codeblock/pod-container-dialog'
import { NothingCore } from '@/components/placeholder/nothing'

import type { KthenaService } from '@/services/api/inference'

import { DeploymentResourceSummary } from './deployment-summary'

export function DeploymentConfiguration({ service }: { service: KthenaService }) {
  const { t, i18n } = useTranslation()
  const formatDate = new Intl.DateTimeFormat(i18n.resolvedLanguage, {
    dateStyle: 'medium',
    timeStyle: 'short',
  })
  const timestamp = (date: string) => (
    <time dateTime={date}>{formatDate.format(new Date(date))}</time>
  )
  const configuration = service.configuration
  if (!configuration) {
    return <NothingCore className="min-h-48" title={t('kthena.detail.configUnavailable')} />
  }
  const fields: React.ComponentProps<typeof PodDetailFields>['fields'] = [
    [
      t('kthena.table.model'),
      [service.servedModel, service.platformModelId && `#${service.platformModelId}`]
        .filter(Boolean)
        .join(' · '),
    ],
    [t('kthena.detail.engine'), configuration.engine],
    [t('kthena.detail.replicas'), service.desiredReplicas],
    [
      t('kthena.detail.runtimeLimit'),
      service.maxRuntimeMinutes > 0
        ? t('kthena.detail.runtimeMinutes', { count: service.maxRuntimeMinutes })
        : t('kthena.detail.manualStop'),
    ],
    !!service.runtimeDeadline && [t('kthena.detail.deadline'), timestamp(service.runtimeDeadline)],
    !!service.stopReason && [
      t('kthena.detail.stopReason'),
      t('kthena.stopReason.' + service.stopReason),
    ],
    !!service.stopRequestedAt && [
      t('kthena.detail.stopRequestedAt'),
      timestamp(service.stopRequestedAt),
    ],
  ]
  return (
    <div className="max-w-4xl space-y-4 pb-4">
      <Card>
        <CardHeader>
          <CardTitle>{t('kthena.detail.configTab')}</CardTitle>
        </CardHeader>
        <CardContent>
          <PodDetailFields columns="gap-4 sm:grid-cols-2" fields={fields} />
          <div className="mt-4">
            <DeploymentResourceSummary
              requested={service.totalResources}
              quotaResources={service.quotaResources}
              allocatedResources={service.allocatedResources}
            />
          </div>
        </CardContent>
      </Card>
      {configuration.roles.map((role) => (
        <Card key={role.name}>
          <CardHeader>
            <CardTitle className="text-sm">
              {t('kthena.detail.role', { name: role.name })}
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            <PodDetailFields
              columns="gap-4"
              fields={[[t('podLogs.image'), <span className="font-mono">{role.image}</span>]]}
            />
            <PodDetailFields
              columns="gap-4 sm:grid-cols-3"
              fields={[
                [t('kthena.detail.instances'), role.instances],
                [t('kthena.detail.nodesPerInstance'), role.nodesPerInstance],
                [t('kthena.detail.tensorParallel'), role.tensorParallel],
              ]}
            />
          </CardContent>
        </Card>
      ))}
    </div>
  )
}
