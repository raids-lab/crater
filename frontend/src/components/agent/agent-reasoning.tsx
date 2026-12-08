import type { ReasoningUIPart } from 'ai'
import { ChevronRightIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'

import { AgentProgressCard } from './agent-progress-card'

export function AgentReasoning({ part, thinking }: { part: ReasoningUIPart; thinking: boolean }) {
  const { t, i18n } = useTranslation()
  const duration = part.providerMetadata?.crater?.durationMs
  const title =
    typeof duration === 'number' && Number.isFinite(duration) && duration >= 0
      ? t('craterAgent.reasoning.duration', {
          seconds: new Intl.NumberFormat(i18n.language, { maximumFractionDigits: 1 }).format(
            duration / 1_000
          ),
        })
      : t('craterAgent.reasoning.title')
  const label = thinking ? <AgentProgressCard progress={{ phase: 'thinking' }} /> : title

  if (!part.text) {
    return (
      <div className="text-muted-foreground flex min-h-7 items-center px-1.5 text-xs">{label}</div>
    )
  }

  return (
    <Collapsible key={thinking ? 'thinking' : 'finished'} className="text-muted-foreground">
      <CollapsibleTrigger asChild>
        <Button
          type="button"
          variant="ghost"
          className="group h-auto min-h-7 max-w-full justify-start gap-1 px-1.5 py-0 text-xs font-normal"
        >
          {label}
          <ChevronRightIcon
            aria-hidden="true"
            className="size-3.5 group-data-[state=open]:rotate-90"
          />
        </Button>
      </CollapsibleTrigger>
      <CollapsibleContent className="border-border mt-1 ml-2 border-l py-1 pl-3 text-xs leading-relaxed wrap-anywhere whitespace-pre-wrap">
        {part.text}
      </CollapsibleContent>
    </Collapsible>
  )
}
