import { Link } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import ResourceBadges from '@/components/badge/resource-badges'

import type { DeploymentResources } from '@/services/api/inference'

export function DeploymentNameLink({
  id,
  name,
  admin = false,
  linkable = true,
}: {
  id: string
  name: string
  admin?: boolean
  linkable?: boolean
}) {
  if (!id || !linkable) return <span className="wrap-anywhere">{name}</span>
  return (
    <Link
      className="font-medium wrap-anywhere hover:underline"
      to={admin ? '/admin/inference-services/$id' : '/portal/inference-services/$id'}
      params={{ id }}
    >
      {name}
    </Link>
  )
}

export function DeploymentResourceSummary({
  requested,
  quotaResources,
  allocatedResources,
}: DeploymentResources & { requested?: Record<string, string> }) {
  const { t } = useTranslation()
  const fields = [
    [t('kthena.detail.requestedResources'), requested],
    [t('kthena.detail.quotaResources'), quotaResources],
    [t('kthena.detail.allocatedResources'), allocatedResources],
  ] as const
  return (
    <dl className="grid min-w-36 gap-1 text-xs">
      {fields.map(([label, resources]) => (
        <div className="flex flex-wrap items-center gap-2" key={label}>
          <dt className="text-muted-foreground">{label}</dt>
          <dd>
            {resources == null ? (
              '—'
            ) : Object.keys(resources).length > 0 ? (
              <ResourceBadges resources={resources} />
            ) : (
              t('kthena.detail.noResources')
            )}
          </dd>
        </div>
      ))}
    </dl>
  )
}
