import type { CSSProperties } from 'react'

import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'

import { cn } from '@/lib/utils'

export interface BarSegment {
  key: string
  label: string
  value: number
  className?: string
  style?: CSSProperties
}

/** Diagonal texture for capacity that exists but is outside the current scope. */
export const hatchStyle: CSSProperties = {
  backgroundImage:
    'repeating-linear-gradient(135deg, color-mix(in oklab, var(--muted-foreground) 55%, transparent) 0 1.5px, transparent 1.5px 4.5px)',
  backgroundColor: 'color-mix(in oklab, var(--muted-foreground) 12%, transparent)',
}

/**
 * A thin part-to-whole bar. Segments are separated by a surface gap and show
 * their value on hover; the text around the bar carries the figures.
 */
export function SegmentedBar({
  segments,
  label,
  format = (value) => value.toLocaleString(),
  className,
}: {
  segments: BarSegment[]
  label: string
  format?: (value: number) => string
  className?: string
}) {
  const total = segments.reduce((sum, { value }) => sum + value, 0)
  return (
    <div
      role="img"
      aria-label={`${label}: ${segments.map((s) => `${s.label} ${format(s.value)}`).join(', ')}`}
      className={cn('bg-muted flex h-2 w-full gap-0.5 overflow-hidden rounded-full', className)}
    >
      {segments
        .filter(({ value }) => value > 0)
        .map((segment) => (
          <Tooltip key={segment.key}>
            <TooltipTrigger asChild>
              <span
                className={cn('h-full min-w-1', segment.className)}
                style={{ ...segment.style, flex: `${segment.value} 1 0` }}
              />
            </TooltipTrigger>
            <TooltipContent>
              {segment.label} {format(segment.value)} · {Math.round((segment.value / total) * 100)}%
            </TooltipContent>
          </Tooltip>
        ))}
    </div>
  )
}
