import { useNavigate } from '@tanstack/react-router'
import { useAtomValue } from 'jotai'
import { Fragment, useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { ScrollArea } from '@/components/ui/scroll-area'

import type { AgentIdentity } from '@/services/api/agent'

import { atomAgentCreatedJob } from '@/utils/store'

import { cn } from '@/lib/utils'

import { AgentChatMessageView, AgentTurnProgress, copyAgentText } from './agent-chat-message'
import type { AgentFormRuntime, AgentPageContext } from './agent-context'
import { getSavedAgentProgress } from './agent-response-progress'
import { type AgentToolPart, confirmedAgentJobName } from './agent-tool-card'
import { isRecord } from './agent-tool-status'
import { AgentWelcome } from './agent-welcome'
import type { AgentActionsController } from './use-agent-actions'
import type { AgentChatController } from './use-agent-chat'

interface AgentChatContentProps {
  identity: AgentIdentity
  conversationID: string
  accountKey: string
  user?: { id: number; name: string; avatar?: string }
  account?: string
  pageRoute: string
  pageContext?: AgentPageContext
  runtime?: AgentFormRuntime
  chat: AgentChatController
  actions: AgentActionsController
  hasDraft: boolean
  onSelectExample: (example: string) => void
  sendPrompt: (prompt: string) => void
  close: () => void
}

export function AgentChatContent({
  identity,
  conversationID,
  accountKey,
  user,
  account,
  pageRoute,
  pageContext,
  runtime,
  chat,
  actions,
  hasDraft,
  onSelectExample,
  sendPrompt,
  close,
}: AgentChatContentProps) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const lastCreated = useAtomValue(atomAgentCreatedJob)
  const { messages, busy, recoveringRun, awaitingConfirmation, responseProgress, editing } = chat
  const last = messages.at(-1)
  const lastUserID = messages.filter(({ role }) => role === 'user').at(-1)?.id
  const { viewportRef, contentRef } = useAgentMessageScroll(conversationID, lastUserID)
  const showWelcome = messages.length === 0
  const createdJob =
    identity === 'user' &&
    lastCreated?.conversationId === conversationID &&
    lastCreated.userId === user?.id &&
    lastCreated.account === account &&
    !messages.some(({ parts }) =>
      parts.some((part) => {
        if (part.type !== 'tool-navigate_to_page' || !('output' in part)) return false
        return confirmedAgentJobName(part as AgentToolPart) === lastCreated.jobName
      })
    )
      ? lastCreated
      : undefined

  const completedParts =
    last?.role === 'assistant' && last.run?.status === 'completed' ? last.parts : []
  const followUpJob = completedParts
    .filter(
      (part): part is typeof part & AgentToolPart => part.type === 'tool-navigate_to_job_detail'
    )
    .map(confirmedAgentJobName)
    .filter(Boolean)
    .at(-1)
  const appliedCurrentForm =
    runtime &&
    runtime.account === account &&
    completedParts.some(
      (part) =>
        part.type === 'tool-propose_form_patch' &&
        'state' in part &&
        part.state === 'output-available' &&
        isRecord(part.input) &&
        part.input.instanceId === runtime.instanceId &&
        isRecord(part.output) &&
        part.output.status === 'accepted' &&
        (part.output.application === undefined || part.output.application === 'applied')
    )

  return (
    <>
      {createdJob && (
        <div className="space-y-2 border-b px-4 py-3 text-sm">
          <p className="break-all">
            {t('craterAgent.createdJob.submitted', { jobName: createdJob.jobName })}
          </p>
          <div className="flex flex-wrap gap-2">
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={() =>
                void navigate({
                  to: '/portal/jobs/detail/$name',
                  params: { name: createdJob.jobName },
                })
              }
            >
              {t('craterAgent.createdJob.view')}
            </Button>
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={busy || awaitingConfirmation}
              onClick={() =>
                sendPrompt(
                  t('craterAgent.createdJob.diagnosePrompt', { jobName: createdJob.jobName })
                )
              }
            >
              {t('craterAgent.createdJob.diagnose')}
            </Button>
          </div>
        </div>
      )}
      <ScrollArea
        viewportRef={viewportRef}
        className={cn(
          'min-h-0 flex-1 px-4 py-4 sm:px-5 [&>[data-slot=scroll-area-viewport]]:!overflow-x-hidden [&>[data-slot=scroll-area-viewport]>div]:!w-full [&>[data-slot=scroll-area-viewport]>div]:!min-w-0',
          showWelcome
            ? '[&>[data-slot=scroll-area-viewport]>div]:!flex [&>[data-slot=scroll-area-viewport]>div]:min-h-full [&>[data-slot=scroll-area-viewport]>div]:flex-col'
            : '[&>[data-slot=scroll-area-viewport]>div]:!block'
        )}
      >
        <div
          ref={contentRef}
          className={cn(
            'mx-auto w-full max-w-3xl min-w-0 space-y-5',
            showWelcome ? 'my-auto' : 'pr-1'
          )}
        >
          {showWelcome && (
            <AgentWelcome
              key={accountKey + ':' + conversationID}
              identity={identity}
              accountKey={accountKey}
              pageRoute={pageRoute}
              pageContext={pageContext}
              disabled={busy || awaitingConfirmation}
              onSelectExample={onSelectExample}
            />
          )}
          {messages.map((message) => {
            const savedProgress = getSavedAgentProgress(message)
            return (
              <Fragment key={message.id}>
                <AgentChatMessageView
                  identity={identity}
                  message={message}
                  user={user}
                  busy={busy || recoveringRun}
                  progress={
                    savedProgress ??
                    (responseProgress?.messageID === message.id ? responseProgress : undefined)
                  }
                  editing={
                    editing?.id === message.id
                      ? {
                          text: editing.text,
                          onChange: (text) => chat.setEditing({ id: message.id, text }),
                          onCancel: () => chat.setEditing(undefined),
                          onResend: (event) => {
                            event.preventDefault()
                            chat.resendEditedMessage()
                          },
                        }
                      : undefined
                  }
                  onCopy={(text) => copyAgentText(text, t)}
                  onEdit={(id, text) => chat.setEditing({ id, text })}
                  runtime={runtime}
                  actions={actions}
                />
                {message.role === 'user' && savedProgress && (
                  <AgentTurnProgress progress={savedProgress} />
                )}
              </Fragment>
            )
          })}
          {!busy && !awaitingConfirmation && !hasDraft && (followUpJob || appliedCurrentForm) && (
            <div className="flex flex-wrap gap-2">
              {followUpJob && (
                <>
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    onClick={() =>
                      sendPrompt(
                        t('craterAgent.followUp.jobStatusPrompt', { jobName: followUpJob })
                      )
                    }
                  >
                    {t('craterAgent.followUp.jobStatus')}
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    onClick={() =>
                      sendPrompt(t('craterAgent.followUp.jobLogsPrompt', { jobName: followUpJob }))
                    }
                  >
                    {t('craterAgent.followUp.jobLogs')}
                  </Button>
                </>
              )}
              {appliedCurrentForm && (
                <Button type="button" size="sm" variant="outline" onClick={close}>
                  {t('craterAgent.followUp.reviewForm')}
                </Button>
              )}
            </div>
          )}
          {responseProgress && !responseProgress.messageID && !getSavedAgentProgress(last) && (
            <AgentTurnProgress progress={responseProgress} />
          )}
          {chat.error && <p className="text-destructive text-sm">{chat.error.message}</p>}
        </div>
      </ScrollArea>
    </>
  )
}

function useAgentMessageScroll(conversationID: string, lastUserID?: string) {
  const viewportRef = useRef<HTMLDivElement>(null)
  const contentRef = useRef<HTMLDivElement>(null)
  const pinned = useRef(true)
  useEffect(() => {
    const viewport = viewportRef.current
    const content = contentRef.current
    if (!viewport || !content) return
    const updatePin = () => {
      pinned.current = viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight < 96
    }
    const observer = new ResizeObserver(() => {
      if (pinned.current) viewport.scrollTop = viewport.scrollHeight
    })
    observer.observe(content)
    observer.observe(viewport)
    viewport.addEventListener('scroll', updatePin, { passive: true })
    return () => {
      observer.disconnect()
      viewport.removeEventListener('scroll', updatePin)
    }
  }, [])
  useEffect(() => {
    const viewport = viewportRef.current
    if (!viewport) return
    pinned.current = true
    viewport.scrollTop = viewport.scrollHeight
  }, [conversationID, lastUserID])
  return { viewportRef, contentRef }
}
