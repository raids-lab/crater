'use client'

import type { CSSProperties } from 'react'

import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'

import {
  getAcceleratorVendorLabel,
  getAcceleratorVendorStyle,
  parseAcceleratorString,
} from '@/utils/accelerator'

import { cn } from '@/lib/utils'

interface DualColorBadgeProps {
  acceleratorString: string
  modelLabel?: string
  className?: string
}

export default function AcceleratorBadge({
  acceleratorString,
  modelLabel,
  className,
}: DualColorBadgeProps) {
  const { vendor, model } = parseAcceleratorString(acceleratorString)
  const { badgeClassName, fillColor } = getAcceleratorVendorStyle(vendor)
  const alias = modelLabel?.trim()
  const hasAlias = !!alias && alias !== model
  const displayModel = hasAlias ? alias : model.toUpperCase()

  const tooltipText = hasAlias ? acceleratorString : displayModel

  const badge = (
    <div
      className={cn(
        'focus-visible:outline-ring relative inline-flex h-5 min-w-0 items-center overflow-hidden rounded-xs ring-1 focus-visible:outline-2 focus-visible:outline-offset-2',
        badgeClassName,
        'dark:ring-[color:color-mix(in_srgb,var(--accelerator-color),white_36%)]',
        className
      )}
      style={{ '--accelerator-color': fillColor } as CSSProperties}
    >
      {vendor && (
        <span
          className={cn(
            badgeClassName,
            'relative shrink-0 py-1 pr-1.5 pl-2 text-[11px] font-medium text-white uppercase'
          )}
        >
          {getAcceleratorVendorLabel(vendor)}
        </span>
      )}
      {displayModel && (
        <span
          className="bg-card dark:text-foreground min-w-0 flex-1 truncate px-2 py-1 text-[11px] font-medium"
          style={{
            clipPath: vendor ? 'polygon(4px 0, 100% 0, 100% 100%, 0 100%)' : 'none',
          }}
        >
          {displayModel}
        </span>
      )}
    </div>
  )

  if (!tooltipText) return badge

  return (
    <Tooltip>
      <TooltipTrigger asChild tabIndex={0}>
        {badge}
      </TooltipTrigger>
      <TooltipContent
        sideOffset={6}
        className="bg-popover text-popover-foreground ring-border [&_svg]:bg-popover [&_svg]:fill-popover max-w-[min(24rem,calc(100vw-2rem))] font-mono break-all shadow-md ring-1"
      >
        {tooltipText}
      </TooltipContent>
    </Tooltip>
  )
}
