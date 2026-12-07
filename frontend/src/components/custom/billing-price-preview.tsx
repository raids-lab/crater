import { useQuery } from '@tanstack/react-query'
import { CoinsIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'

import ResourceBadges from '@/components/badge/resource-badges'

import { apiBillingPriceList } from '@/services/api/billing'
import { apiGetBillingStatus } from '@/services/api/system-config'

import { estimateBillingPrice, formatBillingUnitPrice } from '@/utils/billing'
import { isBillingVisibleForUser } from '@/utils/billing-visibility'
import { aggregateResourceLists } from '@/utils/form'
import type { V1ResourceList } from '@/utils/resource'

export function BillingPricePreview({
  tasks,
  serving = false,
}: {
  tasks: { label?: string; replicas: number; resources: V1ResourceList }[]
  serving?: boolean
}) {
  const { t, i18n } = useTranslation()
  const billing = useQuery({
    queryKey: ['system-config', 'billing-status'],
    queryFn: () => apiGetBillingStatus().then((res) => res.data),
    staleTime: 60_000,
  })
  const enabled = isBillingVisibleForUser(billing.data)
  const prices = useQuery({
    queryKey: ['resources', 'billing-price-preview'],
    queryFn: () => apiBillingPriceList().then((res) => res.data),
    select: (rows) => Object.fromEntries(rows.map((resource) => [resource.name, resource])),
    staleTime: 60_000,
    enabled,
  })

  const complete = tasks.every(
    ({ resources, replicas }) => resources && Number.isInteger(replicas) && replicas > 0
  )
  const resources = complete ? aggregateResourceLists(tasks) : undefined
  const estimate = estimateBillingPrice(resources, prices.data ?? {})
  const failure = billing.isError || (enabled && prices.isError)
  const format = (value: number) => formatBillingUnitPrice(value, i18n.resolvedLanguage)
  const freeMinutes = billing.data?.jobFreeMinutes ?? 0
  const distributed = tasks.length > 1

  let status: string | undefined
  if (failure) status = t('billing.preview.failed')
  else if (billing.isPending || (enabled && prices.isPending)) status = t('billing.preview.loading')
  else if (!enabled)
    status = t(billing.data?.featureEnabled ? 'billing.preview.paused' : 'billing.preview.disabled')
  else if (estimate.state === 'incomplete') status = t('billing.preview.incomplete')
  else if (estimate.state === 'missing')
    status = t('billing.preview.missing', { names: estimate.names.join(', ') })

  return (
    <div className="bg-muted/20 space-y-3 rounded-xl border p-4">
      <div className="flex items-center gap-2 text-sm font-medium">
        <CoinsIcon className="text-primary size-4 shrink-0" />
        {t('billing.preview.title')}
      </div>
      {enabled && distributed && (
        <dl className="text-muted-foreground grid gap-2 text-xs">
          {tasks.map(({ label, replicas, resources }) => (
            <div key={label}>
              <dt>
                {t('billing.preview.role', {
                  label,
                  replicas: Number.isInteger(replicas) && replicas > 0 ? replicas : '—',
                })}
              </dt>
              <dd>{resources ? <ResourceBadges resources={resources} /> : '—'}</dd>
            </div>
          ))}
        </dl>
      )}
      {status ? (
        <p
          role={failure ? 'alert' : 'status'}
          className="text-muted-foreground text-sm wrap-anywhere"
        >
          {status}
        </p>
      ) : (
        estimate.state === 'ready' && (
          <>
            <div className="flex flex-wrap gap-2">
              {estimate.items.map(({ name, label, unitPrice, amount, unit }) => (
                <Badge
                  key={name}
                  variant="outline"
                  className="bg-background max-w-full font-normal whitespace-normal"
                >
                  <span className="wrap-anywhere">
                    {label} {t('billing.preview.quantity', { amount, unit: t(unit) })}
                  </span>
                  <span className="text-muted-foreground wrap-anywhere">
                    {t('billing.preview.unitPrice', { points: format(unitPrice), unit: t(unit) })}
                  </span>
                </Badge>
              ))}
            </div>
            <div className="bg-background flex flex-wrap items-baseline justify-between gap-2 rounded-lg border px-3 py-2 text-sm">
              <span className="font-medium">
                {t(distributed ? 'billing.preview.jobHourly' : 'billing.preview.hourly')}
              </span>
              <span className="font-mono font-semibold">
                {t('billing.preview.pointsPerHour', { points: format(estimate.pointsPerHour) })}
              </span>
            </div>
          </>
        )
      )}
      {enabled && freeMinutes > 0 && (
        <p className="text-muted-foreground text-xs">
          {t(serving ? 'billing.preview.freePodMinutes' : 'billing.preview.freeMinutes', {
            count: freeMinutes,
          })}
        </p>
      )}
    </div>
  )
}
