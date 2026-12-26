import { V1ResourceList, convertKResourceToResource } from './resource'
import { type ResourceRequestInput, convertToResourceList } from './resource-request'

export interface BillingPriceSource {
  label: string
  unitPrice?: number
}

export interface BillingPriceEntryInput {
  label?: string
  multiplier?: number
  resourceList?: V1ResourceList
  incompleteResourceConfig?: boolean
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
  multiplier?: number
  incompleteResourceConfig?: boolean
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

export function formatBillingQuotePoints(value: number, locale?: string): string {
  const formatter = new Intl.NumberFormat(locale, {
    minimumFractionDigits: 2,
    maximumFractionDigits: 6,
  })
  return value > 0 && value < 0.000001 ? `<${formatter.format(0.000001)}` : formatter.format(value)
}

export function quoteResourceRequest(resource: ResourceRequestInput): BillingPriceEntryInput {
  const count = resource.gpu?.count ?? NaN
  return {
    resourceList: convertToResourceList(resource),
    incompleteResourceConfig:
      !Number.isInteger(count) || count < 0 || (count > 0 && !resource.gpu?.model),
  }
}

export const summarizeBillingPriceEntries = (
  entries: BillingPriceEntryInput[],
  priceSources: Record<string, BillingPriceSource>
): BillingPriceEntrySummary[] =>
  entries.map((entry) => {
    const multiplier = entry.multiplier ?? 1
    const validMultiplier = Number.isInteger(multiplier) && multiplier >= 1
    const items = Object.entries(entry.resourceList ?? {})
      .map(([name, rawValue]) => {
        const source = priceSources[name]
        const amount = convertKResourceToResource(name, rawValue)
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
      .filter((item) => item.amount !== 0)
    const complete =
      validMultiplier &&
      !entry.incompleteResourceConfig &&
      items.every((item) => item.costPerHour !== undefined)
    const knownSubtotalPerHour = items.reduce((sum, item) => sum + (item.costPerHour ?? 0), 0)
    return {
      label: entry.label,
      multiplier: validMultiplier ? multiplier : undefined,
      incompleteResourceConfig: entry.incompleteResourceConfig,
      items,
      knownSubtotalPerHour,
      subtotalPerHour: complete ? knownSubtotalPerHour : undefined,
      unitCostPerHour: complete ? knownSubtotalPerHour / multiplier : undefined,
    }
  })
