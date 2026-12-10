'use client'

import type { CSSProperties } from 'react'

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
  const displayModel = alias && alias !== model ? alias : model.toUpperCase()

  return (
    <div
      className={cn(
        'relative inline-flex h-5 min-w-0 items-center overflow-hidden rounded-xs ring-1',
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
          title={displayModel}
        >
          {displayModel}
        </span>
      )}
    </div>
  )
}
