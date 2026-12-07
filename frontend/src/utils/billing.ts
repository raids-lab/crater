import { V1ResourceList, convertKResourceToResource } from './resource'

export interface BillingPriceSource {
  label: string
  unitPrice?: number
}

export interface BillingPriceEntryInput {
  label?: string
  multiplier?: number
  resourceList?: V1ResourceList
}

export interface BillingResourceCostItem {
  name: string
  label: string
  amount?: number
  unitPrice?: number
  costPerHour?: number
}

export interface BillingPriceEntrySummary {
  label?: string
  multiplier: number
  unitCostPerHour?: number
  subtotalPerHour?: number
  knownSubtotalPerHour: number
  items: BillingResourceCostItem[]
}

export const formatBillingPoints = (value?: number) =>
  new Intl.NumberFormat('zh-CN', {
    minimumFractionDigits: 2,
    maximumFractionDigits: 2,
  }).format(value ?? 0)

export const calcBillingAmount = (resourceName: string, rawValue?: string) =>
  convertKResourceToResource(resourceName, rawValue)

export const summarizeBillingPriceEntries = (
  entries: BillingPriceEntryInput[],
  priceSources: Record<string, BillingPriceSource>
): BillingPriceEntrySummary[] =>
  entries.map((entry) => {
    const multiplier = entry.multiplier ?? 1
    const validMultiplier = Number.isFinite(multiplier) && multiplier >= 0
    const items = Object.entries(entry.resourceList ?? {})
      .map(([name, rawValue]) => {
        const source = priceSources[name]
        const amount = calcBillingAmount(name, rawValue)
        const unitPrice =
          Number.isFinite(source?.unitPrice) && source!.unitPrice! >= 0
            ? source!.unitPrice
            : undefined
        const costPerHour =
          validMultiplier && amount !== undefined && unitPrice !== undefined
            ? amount * unitPrice * multiplier
            : undefined
        return { name, label: source?.label ?? name, amount, unitPrice, costPerHour }
      })
      .filter((item) => item.amount !== 0 && multiplier !== 0)
    const complete = validMultiplier && items.every((item) => item.costPerHour !== undefined)
    const knownSubtotalPerHour = items.reduce((sum, item) => sum + (item.costPerHour ?? 0), 0)
    return {
      label: entry.label,
      multiplier,
      items,
      knownSubtotalPerHour,
      subtotalPerHour: complete ? knownSubtotalPerHour : undefined,
      unitCostPerHour: complete && multiplier > 0 ? knownSubtotalPerHour / multiplier : undefined,
    }
  })
