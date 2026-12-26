import { useQuery } from '@tanstack/react-query'
import { CoinsIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'

import { apiBillingPriceList } from '@/services/api/billing'
import { billingStatusQueryOptions } from '@/services/query/billing'

import {
  BillingPriceEntryInput,
  BillingPriceSource,
  formatBillingQuotePoints,
  summarizeBillingPriceEntries,
} from '@/utils/billing'
import { isBillingVisibleForUser } from '@/utils/billing-visibility'

import { cn } from '@/lib/utils'

interface BillingPricePreviewProps {
  entries: BillingPriceEntryInput[]
  className?: string
}

export function BillingPricePreview({ entries, className }: BillingPricePreviewProps) {
  const { t, i18n } = useTranslation()
  const formatPoints = (value: number) => formatBillingQuotePoints(value, i18n.resolvedLanguage)
  const statusQuery = useQuery(billingStatusQueryOptions())
  const billingVisible = isBillingVisibleForUser(statusQuery.data)
  const pricesQuery = useQuery({
    queryKey: ['resources', 'billing-price-preview'],
    queryFn: apiBillingPriceList,
    select: (res) =>
      Object.fromEntries(
        res.data.map((resource) => [
          resource.name,
          {
            label: resource.label || resource.name,
            unitPrice: resource.unitPrice,
          },
        ])
      ) as Record<string, BillingPriceSource>,
    staleTime: 60_000,
    enabled: billingVisible,
  })
  if (entries.length === 0 || (statusQuery.isSuccess && !billingVisible)) return null

  const failed = statusQuery.isError || pricesQuery.isError
  const loading = statusQuery.isPending || pricesQuery.isPending
  const summaries = summarizeBillingPriceEntries(entries, pricesQuery.data ?? {})
  const total = summaries.every((summary) => summary.subtotalPerHour !== undefined)
    ? summaries.reduce((sum, summary) => sum + summary.subtotalPerHour!, 0)
    : undefined
  const uniqueItems = new Map(
    summaries.flatMap((summary) => summary.items.map((item) => [item.name, item] as const))
  )
  const retry = () => {
    if (statusQuery.isError) void statusQuery.refetch()
    if (pricesQuery.isError) void pricesQuery.refetch()
  }

  return (
    <section
      aria-label={t('billing.quote.title')}
      className={cn('bg-muted/20 min-w-0 rounded-xl border p-4', className)}
    >
      <div className="flex items-center gap-2 text-sm font-medium">
        <CoinsIcon className="text-primary size-4 shrink-0" />
        {t('billing.quote.title')}
      </div>
      {failed ? (
        <div role="alert" className="mt-3 flex flex-wrap items-center gap-2 text-sm">
          {t('billing.quote.loadError')}
          <Button type="button" variant="outline" size="sm" onClick={retry}>
            {t('dataList.retry')}
          </Button>
        </div>
      ) : loading ? (
        <p role="status" className="text-muted-foreground mt-3 text-sm">
          {t('billing.quote.loading')}
        </p>
      ) : (
        <>
          <div className="mt-3 flex flex-wrap gap-2">
            {Array.from(uniqueItems.values()).map((item) => (
              <Badge
                key={item.name}
                variant="outline"
                className="bg-background max-w-full font-normal break-words whitespace-normal"
              >
                {item.label}{' '}
                {item.amount === undefined
                  ? t('billing.quote.invalidQuantity')
                  : item.unitPrice === undefined
                    ? t('billing.quote.missingPrice')
                    : formatPoints(item.unitPrice)}
              </Badge>
            ))}
          </div>
          {summaries.length > 1 && (
            <div className="mt-3 grid gap-2">
              {summaries.map((summary) => (
                <div
                  key={summary.label}
                  className="bg-background/80 flex flex-wrap justify-between gap-2 rounded-lg border px-3 py-2 text-sm"
                >
                  <span>
                    {summary.label}{' '}
                    {summary.multiplier === undefined
                      ? t('billing.quote.invalidReplicas')
                      : `×${summary.multiplier}`}
                  </span>
                  <span className="flex flex-wrap gap-x-3">
                    <span>
                      {t('billing.quote.perReplica', {
                        value:
                          summary.unitCostPerHour === undefined
                            ? t('billing.quote.pending')
                            : formatPoints(summary.unitCostPerHour),
                      })}
                    </span>
                    <span>
                      {t('billing.quote.subtotal', {
                        value:
                          summary.subtotalPerHour === undefined
                            ? t('billing.quote.pending')
                            : formatPoints(summary.subtotalPerHour),
                      })}
                    </span>
                  </span>
                </div>
              ))}
            </div>
          )}
          <div className="bg-background mt-3 flex flex-wrap items-center justify-between gap-3 rounded-lg border px-3 py-2">
            <div>
              <div className="text-sm font-medium">
                {total === undefined ? t('billing.quote.knownSubtotal') : t('billing.quote.total')}
              </div>
              <div className="text-muted-foreground text-xs">
                {total === undefined
                  ? summaries.some((summary) => summary.incompleteResourceConfig)
                    ? t('billing.quote.missingResources')
                    : t('billing.quote.incomplete')
                  : total === 0
                    ? t('billing.quote.free')
                    : t('billing.quote.hourly')}
              </div>
            </div>
            <div className="font-mono text-sm font-semibold">
              {formatPoints(
                total ?? summaries.reduce((sum, summary) => sum + summary.knownSubtotalPerHour, 0)
              )}
            </div>
          </div>
        </>
      )}
      {statusQuery.isSuccess && (
        <div className="text-muted-foreground mt-3 text-xs">
          {t('billing.quote.freeDuration', { minutes: statusQuery.data.jobFreeMinutes })}
        </div>
      )}
    </section>
  )
}
