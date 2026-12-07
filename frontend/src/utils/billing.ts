import { V1ResourceList, convertKResourceToResource } from './resource'

interface BillingPriceSource {
  label: string
  unitPrice?: number
}

interface BillingPriceItem {
  name: string
  label: string
  unitPrice: number
}

type BillingEstimate =
  | { state: 'incomplete' }
  | { state: 'missing'; names: string[] }
  | { state: 'ready'; items: BillingPriceItem[]; pointsPerHour: number }

export const formatBillingPoints = (value?: number) =>
  new Intl.NumberFormat('zh-CN', {
    minimumFractionDigits: 2,
    maximumFractionDigits: 2,
  }).format(value ?? 0)

export const formatBillingUnitPrice = (value: number, locale?: string) =>
  new Intl.NumberFormat(locale, {
    minimumFractionDigits: 2,
    maximumFractionDigits: 6,
  }).format(value)

export function estimateBillingPrice(
  resources: V1ResourceList,
  prices: Record<string, BillingPriceSource>
): BillingEstimate {
  const items: BillingPriceItem[] = []
  const missing: string[] = []
  let pointsPerHour = 0
  for (const [name, raw] of Object.entries(resources ?? {})) {
    const amount = convertKResourceToResource(name, raw)
    if (amount === undefined || amount < 0) return { state: 'incomplete' }
    if (amount === 0) continue

    const source = prices[name]
    const price = source?.unitPrice
    if (price === undefined || !Number.isFinite(price) || price < 0) {
      missing.push(source?.label || name)
      continue
    }
    items.push({ name, label: source.label || name, unitPrice: price })
    pointsPerHour += amount * price
  }

  if (missing.length) return { state: 'missing', names: missing }
  if (!items.length) return { state: 'incomplete' }
  return { state: 'ready', items, pointsPerHour }
}
