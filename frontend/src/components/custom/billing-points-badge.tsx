import { Badge } from '@/components/ui/badge'

import { formatBillingPoints } from '@/utils/billing'

import { cn } from '@/lib/utils'

interface BillingPointsBadgeProps {
  value?: number
  className?: string
  showLabel?: boolean
}

export function BillingPointsBadge({
  value,
  className,
  showLabel = false,
}: BillingPointsBadgeProps) {
  return (
    <Badge variant="secondary" className={cn('font-mono font-normal', className)}>
      {value === undefined
        ? '计费信息不可用'
        : showLabel
          ? `累计 ${formatBillingPoints(value)}`
          : formatBillingPoints(value)}
    </Badge>
  )
}
