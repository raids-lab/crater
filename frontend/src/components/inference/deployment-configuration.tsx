import { useTranslation } from 'react-i18next'

import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'

import ResourceBadges from '@/components/badge/resource-badges'
import { NothingCore } from '@/components/placeholder/nothing'

import type { KthenaService } from '@/services/api/inference'

export function DeploymentConfiguration({ service }: { service: KthenaService }) {
  const { t } = useTranslation()
  const configuration = service.configuration
  if (!configuration) {
    return <NothingCore className="min-h-48" title={t('kthena.detail.configUnavailable')} />
  }
  const fields = [
    [
      t('kthena.table.model'),
      [service.servedModel, service.platformModelId && `#${service.platformModelId}`]
        .filter(Boolean)
        .join(' · '),
    ],
    [t('kthena.detail.engine'), configuration.engine],
    [t('kthena.detail.replicas'), service.desiredReplicas],
    [
      t('kthena.detail.instanceResources'),
      <ResourceBadges resources={service.instanceResources} />,
    ],
  ]
  return (
    <div className="max-w-4xl space-y-4 pb-4">
      <Card>
        <CardHeader>
          <CardTitle>{t('kthena.detail.configTab')}</CardTitle>
        </CardHeader>
        <CardContent>
          <dl className="grid gap-4 sm:grid-cols-2">
            {fields.map(([label, value]) => (
              <div key={String(label)} className="min-w-0 space-y-1 text-sm">
                <dt className="text-muted-foreground">{label}</dt>
                <dd className="wrap-anywhere">{value}</dd>
              </div>
            ))}
          </dl>
        </CardContent>
      </Card>
      {configuration.roles.map((role) => (
        <Card key={role.name}>
          <CardHeader>
            <CardTitle className="text-sm">
              {t('kthena.detail.role', { name: role.name })}
            </CardTitle>
          </CardHeader>
          <CardContent className="grid gap-4 text-sm sm:grid-cols-3">
            <div className="min-w-0 space-y-1 sm:col-span-3">
              <p className="text-muted-foreground">{t('podLogs.image')}</p>
              <p className="font-mono wrap-anywhere">{role.image}</p>
            </div>
            <div>
              <p className="text-muted-foreground">{t('kthena.detail.instances')}</p>
              <p>{role.instances}</p>
            </div>
            <div>
              <p className="text-muted-foreground">{t('kthena.detail.nodesPerInstance')}</p>
              <p>{role.nodesPerInstance}</p>
            </div>
            <div>
              <p className="text-muted-foreground">{t('kthena.detail.tensorParallel')}</p>
              <p>{role.tensorParallel}</p>
            </div>
          </CardContent>
        </Card>
      ))}
    </div>
  )
}
