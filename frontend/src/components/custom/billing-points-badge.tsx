import { useTranslation } from 'react-i18next'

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
  const { t } = useTranslation()
  return (
    <Badge variant="secondary" className={cn('font-mono font-normal', className)}>
      {value === undefined
        ? t('billing.cost.unavailable')
        : showLabel
          ? t('billing.cost.cumulative', { value: formatBillingPoints(value) })
          : formatBillingPoints(value)}
    </Badge>
  )
}
