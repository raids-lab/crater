import { Link } from '@tanstack/react-router'
import { AlertCircleIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'

import ResourceBadges from '@/components/badge/resource-badges'
import UserLabel from '@/components/label/user-label'

import type { DeploymentResources, KthenaService } from '@/services/api/inference'

import type { useInferenceStatus } from '@/hooks/inference/use-inference-keys'

export type DeploymentStatusQuery = ReturnType<typeof useInferenceStatus>

export function DeploymentCreationNotice({ status }: { status: DeploymentStatusQuery }) {
  const { t } = useTranslation()
  if (status.isPending || (status.isSuccess && status.data.canCreate)) return null

  const message = status.isError
    ? 'kthena.form.statusUnavailable'
    : status.data.enabled
      ? 'kthena.form.creationNotGranted'
      : 'kthena.singleNode.creationDisabled'
  return (
    <Alert variant={status.isError ? 'destructive' : 'default'}>
      <AlertCircleIcon />
      <AlertDescription className="wrap-anywhere">
        {t(message)}
        {status.isError && (
          <Button type="button" variant="outline" size="sm" onClick={() => void status.refetch()}>
            {t('common.refresh')}
          </Button>
        )}
      </AlertDescription>
    </Alert>
  )
}

export function DeploymentOwner({ service }: { service: KthenaService }) {
  const info = service.userInfo?.username
    ? service.userInfo
    : { username: service.owner, nickname: '' }
  return info.username ? <UserLabel info={info} /> : <>—</>
}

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
      className="text-primary font-medium wrap-anywhere underline-offset-4 hover:underline"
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
        <div className="grid grid-cols-[auto_minmax(0,1fr)] items-center gap-2" key={label}>
          <dt className="text-muted-foreground">{label}</dt>
          <dd>
            {resources == null ? (
              '—'
            ) : Object.keys(resources).length > 0 ? (
              <ResourceBadges resources={resources} className="flex-row" />
            ) : (
              t('kthena.detail.noResources')
            )}
          </dd>
        </div>
      ))}
    </dl>
  )
}
