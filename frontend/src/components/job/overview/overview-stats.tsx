import type { LucideIcon } from 'lucide-react'
import type { ReactNode } from 'react'

import { Card } from '@/components/ui/card'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'

import { cn } from '@/lib/utils'

export interface OverviewStat {
  key: string
  label: string
  hint: string
  icon: LucideIcon
  value: ReactNode
  /** Opens a filtered view behind the figure. */
  onOpen?: () => void
  openLabel?: string
  detail?: ReactNode
}

/** The current-state figures that lead the overview, in one divided strip. */
export function OverviewStats({ items }: { items: OverviewStat[] }) {
  return (
    <Card
      className={cn(
        'bg-border grid gap-px overflow-hidden p-0 shadow-xs',
        items.length > 1 && 'grid-cols-2 @3xl/main:grid-cols-4'
      )}
    >
      {items.map(({ key, label, hint, icon: Icon, value, onOpen, openLabel, detail }) => (
        <dl key={key} className="bg-card flex min-w-0 flex-col gap-1.5 px-4 py-4 @md/main:px-5">
          <Tooltip>
            <TooltipTrigger asChild>
              <dt
                tabIndex={0}
                className="text-muted-foreground flex w-fit cursor-help items-center gap-1.5 text-xs @md/main:text-sm"
              >
                <Icon className="size-4 shrink-0" />
                {label}
              </dt>
            </TooltipTrigger>
            <TooltipContent className="max-w-72">{hint}</TooltipContent>
          </Tooltip>
          <dd className="text-2xl leading-tight font-semibold tabular-nums @3xl/main:text-3xl">
            {onOpen ? (
              <button
                type="button"
                aria-label={openLabel}
                onClick={onOpen}
                className="decoration-muted-foreground/40 rounded-sm underline decoration-dotted underline-offset-4 hover:decoration-current hover:decoration-solid"
              >
                {value}
              </button>
            ) : (
              value
            )}
          </dd>
          {detail && <dd className="text-muted-foreground text-xs">{detail}</dd>}
        </dl>
      ))}
    </Card>
  )
}
