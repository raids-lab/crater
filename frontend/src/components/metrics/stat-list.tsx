import type { CSSProperties, ReactNode } from 'react'

import { cn } from '@/lib/utils'

export interface StatItem {
  key: string
  label: string
  value: ReactNode
  /** Legend swatch tying the figure to a bar segment. */
  swatch?: { className?: string; style?: CSSProperties }
}

/** A row of compact labelled figures that reflows into as many columns as fit. */
export function StatList({ items, className }: { items: StatItem[]; className?: string }) {
  return (
    <dl
      className={cn(
        'grid grid-cols-[repeat(auto-fill,minmax(5.5rem,1fr))] gap-x-4 gap-y-3',
        className
      )}
    >
      {items.map(({ key, label, value, swatch }) => (
        <div key={key} className="min-w-0">
          <dt className="text-muted-foreground flex items-center gap-1.5 text-xs">
            {swatch && (
              <span
                aria-hidden
                className={cn('size-2 shrink-0 rounded-[2px]', swatch.className)}
                style={swatch.style}
              />
            )}
            <span className="truncate">{label}</span>
          </dt>
          <dd className="mt-1 text-lg leading-none font-semibold tabular-nums">{value}</dd>
        </div>
      ))}
    </dl>
  )
}
