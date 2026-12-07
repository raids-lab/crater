import { useQuery } from '@tanstack/react-query'
import { CoinsIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'

import { apiBillingPriceList } from '@/services/api/billing'
import { apiGetBillingStatus } from '@/services/api/system-config'

import { estimateBillingPrice, formatBillingPoints, formatBillingUnitPrice } from '@/utils/billing'
import { isBillingVisibleForUser } from '@/utils/billing-visibility'
import type { V1ResourceList } from '@/utils/resource'

export function BillingPricePreview({
  resources,
  serving = false,
}: {
  resources?: V1ResourceList
  serving?: boolean
}) {
  const { t, i18n } = useTranslation()
  const billing = useQuery({
    queryKey: ['system-config', 'billing-status', 'price-preview'],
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

  if (billing.isSuccess && !enabled) return null
  const estimate = estimateBillingPrice(resources, prices.data ?? {})
  const failure = billing.isError || prices.isError
  const loading = billing.isPending || (enabled && prices.isPending)
  const freeMinutes = billing.data?.jobFreeMinutes ?? 0

  return (
    <div className="bg-muted/20 rounded-xl border p-4">
      <div className="flex items-center gap-2 text-sm font-medium">
        <CoinsIcon className="text-primary size-4 shrink-0" />
        {t('billing.preview.title')}
      </div>
      {failure || loading || estimate.state !== 'ready' ? (
        <p
          role={failure ? 'alert' : 'status'}
          className="text-muted-foreground mt-3 text-sm wrap-anywhere"
        >
          {failure
            ? t('billing.preview.failed')
            : loading
              ? t('billing.preview.loading')
              : estimate.state === 'missing'
                ? t('billing.preview.missing', { names: estimate.names.join(', ') })
                : t('billing.preview.incomplete')}
        </p>
      ) : (
        <>
          <div className="mt-3 flex flex-wrap gap-2">
            {estimate.items.map(({ name, label, unitPrice }) => (
              <Badge
                key={name}
                variant="outline"
                className="bg-background max-w-full font-normal whitespace-normal"
              >
                <span className="text-muted-foreground wrap-anywhere">{label}</span>
                <span className="font-mono">
                  {formatBillingUnitPrice(unitPrice, i18n.resolvedLanguage)}
                </span>
              </Badge>
            ))}
          </div>
          <div className="bg-background mt-3 flex flex-wrap items-baseline justify-between gap-2 rounded-lg border px-3 py-2 text-sm">
            <span className="font-medium">{t('billing.preview.hourly')}</span>
            <span className="font-mono font-semibold">
              {t('billing.preview.pointsPerHour', {
                points: formatBillingPoints(estimate.pointsPerHour),
              })}
            </span>
          </div>
        </>
      )}
      {enabled && (
        <p className="text-muted-foreground mt-3 text-xs">
          {t(serving ? 'kthena.price.podHint' : 'billing.preview.jobHint')}
          {freeMinutes > 0 && <> {t('billing.preview.freeMinutes', { count: freeMinutes })}</>}
        </p>
      )}
    </div>
  )
}
