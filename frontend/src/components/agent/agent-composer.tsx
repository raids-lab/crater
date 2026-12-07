import { SendIcon, SquareIcon } from 'lucide-react'
import { type Ref, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'

import { cn } from '@/lib/utils'

interface AgentComposerProps {
  composerRef: Ref<HTMLTextAreaElement>
  input: string
  setInput: (text: string) => void
  onSend: () => void
  onStop: () => void
  onConfigureModel: () => void
  busy: boolean
  generating: boolean
  stopping: boolean
  recoveringRun: boolean
  awaitingConfirmation: boolean
  platformWaitMessage?: string
}

export function AgentComposer({
  composerRef,
  input,
  setInput,
  onSend,
  onStop,
  onConfigureModel,
  busy,
  generating,
  stopping,
  recoveringRun,
  awaitingConfirmation,
  platformWaitMessage,
}: AgentComposerProps) {
  const { t } = useTranslation()
  const [slowPlatformMessage, setSlowPlatformMessage] = useState<string>()
  useEffect(() => {
    if (!platformWaitMessage) return
    const reminder = window.setTimeout(() => setSlowPlatformMessage(platformWaitMessage), 20_000)
    return () => window.clearTimeout(reminder)
  }, [platformWaitMessage])
  const sendLabel = generating ? t('craterAgent.stop') : t('craterAgent.send')
  const placeholder = awaitingConfirmation
    ? t('craterAgent.confirmationRequiredPlaceholder')
    : t('craterAgent.placeholder')

  return (
    <form
      className="mx-auto w-full max-w-3xl shrink-0 px-4 pt-2 pb-3 sm:px-5"
      onSubmit={(event) => {
        event.preventDefault()
        onSend()
      }}
    >
      {platformWaitMessage !== undefined && platformWaitMessage === slowPlatformMessage && (
        <div
          role="status"
          className="text-muted-foreground mb-2 flex flex-wrap items-center justify-between gap-1 text-xs"
        >
          <span>{t('craterAgent.platformModelSlow')}</span>
          <Button
            type="button"
            variant="link"
            className="h-auto p-0 text-xs"
            onClick={onConfigureModel}
          >
            {t('craterAgent.configurePersonalModel')}
          </Button>
        </div>
      )}
      <div className="bg-background border-input focus-within:border-ring focus-within:ring-ring/15 flex items-end gap-1.5 rounded-2xl border p-1.5 focus-within:ring-2">
        <Textarea
          ref={composerRef}
          value={input}
          rows={1}
          className="max-h-36 min-h-9 min-w-0 flex-1 resize-none overflow-y-auto rounded-xl border-0 bg-transparent px-2.5 py-2 text-sm leading-5 shadow-none focus-visible:ring-0 dark:bg-transparent"
          aria-label={t('craterAgent.placeholder')}
          placeholder={placeholder}
          onChange={(event) => setInput(event.target.value)}
          onKeyDown={(event) => {
            if (event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229) return
            if (event.key === 'Enter' && !event.shiftKey) {
              event.preventDefault()
              if (!busy && !awaitingConfirmation) event.currentTarget.form?.requestSubmit()
            }
          }}
        />
        <Button
          type={generating ? 'button' : 'submit'}
          size="icon"
          className="size-9 shrink-0 rounded-full shadow-none"
          disabled={
            generating ? stopping : busy || recoveringRun || awaitingConfirmation || !input.trim()
          }
          aria-label={sendLabel}
          title={sendLabel}
          onClick={generating ? onStop : undefined}
        >
          {generating ? (
            <SquareIcon className="size-4 fill-current" />
          ) : (
            <SendIcon className="size-[17px]" strokeWidth={1.8} />
          )}
        </Button>
      </div>
      <p
        className={cn(
          'mt-2 text-center text-[11px] leading-normal',
          awaitingConfirmation ? 'text-blue-700 dark:text-blue-300' : 'text-muted-foreground'
        )}
      >
        {awaitingConfirmation ? t('craterAgent.confirmationRequired') : t('craterAgent.disclaimer')}
      </p>
    </form>
  )
}
