import { useQuery } from '@tanstack/react-query'
import { CoinsIcon } from 'lucide-react'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'

import { apiBillingPriceList } from '@/services/api/billing'
import { billingStatusQueryOptions } from '@/services/query/billing'

import {
  BillingPriceEntryInput,
  BillingPriceSource,
  formatBillingPoints,
  summarizeBillingPriceEntries,
} from '@/utils/billing'
import { isBillingVisibleForUser } from '@/utils/billing-visibility'

import { cn } from '@/lib/utils'

interface BillingPricePreviewProps {
  entries: BillingPriceEntryInput[]
  className?: string
}

export function BillingPricePreview({ entries, className }: BillingPricePreviewProps) {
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
      aria-label="资源价格预览"
      className={cn('bg-muted/20 min-w-0 rounded-xl border p-4', className)}
    >
      <div className="flex items-center gap-2 text-sm font-medium">
        <CoinsIcon className="text-primary size-4 shrink-0" />
        资源价格预览（点/单位/小时）
      </div>
      {failed ? (
        <div role="alert" className="mt-3 flex flex-wrap items-center gap-2 text-sm">
          价格加载失败，暂时无法报价。
          <Button type="button" variant="outline" size="sm" onClick={retry}>
            重试
          </Button>
        </div>
      ) : loading ? (
        <p role="status" className="text-muted-foreground mt-3 text-sm">
          正在加载资源价格…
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
                {item.label}：
                {item.amount === undefined
                  ? '资源数量无效'
                  : item.unitPrice === undefined
                    ? '单价未提供'
                    : formatBillingPoints(item.unitPrice)}
              </Badge>
            ))}
          </div>
          {summaries.length > 1 && (
            <div className="mt-3 grid gap-2">
              {summaries.map((summary, index) => (
                <div
                  key={index}
                  className="bg-background/80 flex flex-wrap justify-between gap-2 rounded-lg border px-3 py-2 text-sm"
                >
                  <span>
                    {summary.label} ×
                    {Number.isFinite(summary.multiplier) ? summary.multiplier : '待填写'}
                  </span>
                  <span>
                    单副本{' '}
                    {summary.unitCostPerHour === undefined
                      ? '待完善'
                      : formatBillingPoints(summary.unitCostPerHour)}
                    ；小计{' '}
                    {summary.subtotalPerHour === undefined
                      ? '待完善'
                      : formatBillingPoints(summary.subtotalPerHour)}
                  </span>
                </div>
              ))}
            </div>
          )}
          <div className="bg-background mt-3 flex flex-wrap items-center justify-between gap-3 rounded-lg border px-3 py-2">
            <div>
              <div className="text-sm font-medium">
                {total === undefined ? '已知资源小计（点/小时）' : '整个作业理论总价（点/小时）'}
              </div>
              <div className="text-muted-foreground text-xs">
                {total === undefined
                  ? '资源数量或单价不完整，完整报价暂不可用。'
                  : total === 0
                    ? '当前申请资源的单价均明确为零，免费。'
                    : '按提交资源和副本数计算，按小时展示。'}
              </div>
            </div>
            <div className="font-mono text-sm font-semibold">
              {formatBillingPoints(
                total ?? summaries.reduce((sum, summary) => sum + summary.knownSubtotalPerHour, 0)
              )}
            </div>
          </div>
        </>
      )}
      {statusQuery.isSuccess && (
        <div className="text-muted-foreground mt-3 text-xs">
          每个作业免费时长：{statusQuery.data.jobFreeMinutes}{' '}
          分钟，从开始运行起算；免费时长结束后按上述单价结算。
        </div>
      )}
    </section>
  )
}
