import { BotIcon, CopyIcon, PencilIcon, SendIcon, XIcon } from 'lucide-react'
import type { FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'

import { UserAvatar } from '@/components/user/user-avatar'

import type { AgentChatMessage, AgentIdentity } from '@/services/api/agent'

import { cn } from '@/lib/utils'

import type { AgentFormRuntime } from './agent-context'
import {
  AgentAssistantContent,
  AgentMarkdown,
  agentAssistantBlocks,
  agentMessageText,
} from './agent-message-content'
import { AgentProgressCard } from './agent-progress-card'
import type { AgentResponseProgress } from './agent-response-progress'
import {
  AgentRecordedToolCard,
  AgentToolCard,
  type AgentToolPart,
  isAgentConfirmationTool,
} from './agent-tool-card'
import { isAgentNavigationBlocked } from './form-capabilities'
import type { AgentActionsController } from './use-agent-actions'

type MessageActions = Pick<
  AgentActionsController,
  | 'navigateFromTool'
  | 'navigateToJobDetailFromTool'
  | 'applyFormPatch'
  | 'rejectTool'
  | 'continueFormAction'
  | 'cloneActions'
>

function AgentAvatar() {
  return (
    <Avatar className="mt-1 size-7 shrink-0">
      <AvatarFallback className="bg-primary/10 text-primary">
        <BotIcon className="size-3.5" />
      </AvatarFallback>
    </Avatar>
  )
}

type ChatMessageProps = {
  identity: AgentIdentity
  message: AgentChatMessage
  user?: { name: string; avatar?: string }
  busy: boolean
  progress?: AgentResponseProgress
  editing?: {
    text: string
    onChange: (text: string) => void
    onCancel: () => void
    onResend: (event: FormEvent) => void
  }
  onCopy: (text: string) => void
  onEdit: (messageID: string, text: string) => void
  runtime?: AgentFormRuntime
  actions: MessageActions
}

const assistantReplyClass =
  'border-border/75 flex min-w-0 items-start gap-2.5 rounded-2xl border px-3 py-2.5'

function confirmationLeadText(parts: readonly AgentToolPart[]) {
  for (const part of parts) {
    if (typeof part.input !== 'object' || part.input === null || Array.isArray(part.input)) continue
    const input = part.input as Record<string, unknown>
    const value =
      part.type === 'tool-navigate_to_page' || part.type === 'tool-navigate_to_job_detail'
        ? input.reason
        : input.summary
    if (typeof value === 'string' && value.trim()) return value.trim()
  }
  return ''
}

export function AgentChatMessageView({
  identity,
  message,
  user,
  busy,
  progress,
  editing,
  onCopy,
  onEdit,
  runtime,
  actions,
}: ChatMessageProps) {
  const { t } = useTranslation()
  const text = agentMessageText(message)
  const toolParts = message.parts.filter((part): part is typeof part & AgentToolPart =>
    part.type.startsWith('tool-')
  )
  const confirmationToolParts = toolParts.filter((part) => isAgentConfirmationTool(part.type))
  const fromUser = message.role === 'user'
  const blocks = fromUser ? [] : agentAssistantBlocks(message.parts)
  const interrupted = message.run?.status === 'canceled'
  const confirmationText = !fromUser && !text ? confirmationLeadText(confirmationToolParts) : ''
  const displayText = text || confirmationText
  if (!displayText && blocks.length === 0 && !progress) return null
  const renderToolCard = (part: AgentToolPart) =>
    interrupted ? (
      <AgentRecordedToolCard key={part.toolCallId} part={part} interrupted />
    ) : (
      <AgentToolCard
        key={part.toolCallId}
        identity={identity}
        part={part}
        runtime={runtime}
        busy={busy}
        navigationBlocked={isAgentNavigationBlocked(confirmationToolParts, part.toolCallId)}
        onNavigate={(path) => actions.navigateFromTool(message.id, part, path)}
        onNavigateJob={(jobName) => actions.navigateToJobDetailFromTool(message.id, part, jobName)}
        onApply={(patches) => actions.applyFormPatch(message.id, part, patches)}
        onReject={() => actions.rejectTool(message.id, part)}
        onContinue={() => actions.continueFormAction(message.id, part)}
        clone={actions.cloneActions(message.id, part)}
      />
    )

  if (editing) {
    return (
      <form className="flex flex-row-reverse items-start gap-2.5" onSubmit={editing.onResend}>
        <UserAvatar user={user} className="mt-1" />
        <div className="border-primary/40 bg-background min-w-0 flex-1 space-y-2 rounded-2xl border p-3 shadow-sm">
          <Textarea
            autoFocus
            rows={2}
            value={editing.text}
            className="max-h-40 min-h-20 resize-none overflow-y-auto"
            aria-label={t('craterAgent.editMessage')}
            onChange={(event) => editing.onChange(event.target.value)}
            onKeyDown={(event) => {
              if (event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229) return
              if (event.key === 'Escape') editing.onCancel()
              if (event.key === 'Enter' && !event.shiftKey) {
                event.preventDefault()
                event.currentTarget.form?.requestSubmit()
              }
            }}
          />
          <div className="flex justify-end gap-2">
            <Button type="button" size="sm" variant="ghost" onClick={editing.onCancel}>
              <XIcon />
              {t('craterAgent.cancelEdit')}
            </Button>
            <Button type="submit" size="sm" disabled={!editing.text.trim()}>
              <SendIcon />
              {t('craterAgent.resend')}
            </Button>
          </div>
        </div>
      </form>
    )
  }

  return (
    <div
      className={cn(
        'group max-w-full',
        fromUser ? 'flex min-w-0 flex-row-reverse items-start gap-2.5' : assistantReplyClass
      )}
    >
      {fromUser ? <UserAvatar user={user} className="mt-1" /> : <AgentAvatar />}
      <div className={cn('min-w-0', fromUser ? 'max-w-[85%]' : 'flex-1')}>
        <div
          className={cn(
            'max-w-full min-w-0 text-sm leading-6',
            fromUser
              ? 'bg-primary/10 text-foreground rounded-2xl rounded-tr-md px-3.5 py-2'
              : 'space-y-3 py-0.5'
          )}
        >
          {!fromUser && progress && progress.phase !== 'thinking' && (
            <AgentProgressCard progress={progress} />
          )}
          {fromUser && <p className="wrap-anywhere whitespace-pre-wrap">{displayText}</p>}
          {confirmationText && <AgentMarkdown>{confirmationText}</AgentMarkdown>}
          <AgentAssistantContent
            blocks={blocks}
            thinking={progress?.phase === 'thinking'}
            interrupted={interrupted}
            renderTool={renderToolCard}
          />
        </div>
        <div
          className={cn(
            'text-muted-foreground mt-0.5 flex gap-0.5 opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100 [@media(hover:none)]:opacity-100',
            fromUser && 'justify-end'
          )}
        >
          {fromUser && (
            <Button
              type="button"
              variant="ghost"
              size="icon"
              className="size-7"
              disabled={busy}
              aria-label={t('craterAgent.editMessage')}
              onClick={() => onEdit(message.id, text)}
            >
              <PencilIcon className="size-4" />
            </Button>
          )}
          <Button
            type="button"
            variant="ghost"
            size="icon"
            className="size-7"
            aria-label={t('craterAgent.copy')}
            disabled={!displayText}
            onClick={() => onCopy(displayText)}
          >
            <CopyIcon className="size-4" />
          </Button>
        </div>
      </div>
    </div>
  )
}

export function AgentTurnProgress({ progress }: { progress: AgentResponseProgress }) {
  return (
    <div className={assistantReplyClass}>
      <AgentAvatar />
      <div className="min-w-0 flex-1">
        <AgentProgressCard progress={progress} />
      </div>
    </div>
  )
}

export function copyAgentText(text: string, t: ReturnType<typeof useTranslation>[0]) {
  void navigator.clipboard
    .writeText(text)
    .then(() =>
      toast.success(t('craterAgent.copySuccess'), {
        icon: <CopyIcon className="size-4" />,
        position: 'bottom-right',
      })
    )
    .catch(() => toast.error(t('craterAgent.copyFailed'), { position: 'bottom-right' }))
}
