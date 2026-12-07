import { useChat } from '@ai-sdk/react'
import { DefaultChatTransport } from 'ai'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  type AgentChatMessage,
  type AgentIdentity,
  AgentRequestError,
  agentChatEndpoint,
  agentIdentityHeader,
  apiCancelAgentConversationRun,
  fetchAgentStream,
} from '@/services/api/agent'

import type { AgentPageContext } from './agent-context'
import { agentMessageText } from './agent-message-content'
import { type AgentResponseOutcome, getAgentResponseProgress } from './agent-response-progress'
import { agentMessageNeedsConfirmation } from './form-capabilities'
import type { AgentConversationController, AgentHistoryExpectation } from './use-agent-conversation'

interface ChatOptions {
  identity: AgentIdentity
  open: boolean
  conversation: AgentConversationController
  pageContext: () => AgentPageContext | undefined
  account: () => string | undefined
  restoreDraft: (text: string) => void
}

interface AgentRequest {
  conversationID: string
  userMessageID: string
  userText: string
  continuation: boolean
  account?: string
  finalizing?: boolean
  cancelPromise?: Promise<void>
}

const cancellationRetryDelays = [0, 100, 250, 500]
const emptyMessages: AgentChatMessage[] = []

export function useAgentChat(options: ChatOptions) {
  const { t } = useTranslation()
  const { identity, conversation, open } = options
  const latest = useRef(options)
  latest.current = options
  const [outcome, setOutcome] = useState<AgentResponseOutcome>()
  const [editing, setEditing] = useState<{ id: string; text: string }>()
  const [interacting, setInteracting] = useState(false)
  const [liveReply, setLiveReply] = useState<{ id: string; account?: string }>()
  const interaction = useRef<symbol | undefined>(undefined)
  const activeRequest = useRef<AgentRequest | undefined>(undefined)

  const transport = useMemo(
    () =>
      new DefaultChatTransport<AgentChatMessage>({
        api: agentChatEndpoint,
        headers: () => ({ [agentIdentityHeader]: identity }),
        fetch: fetchAgentStream,
        prepareSendMessagesRequest: ({ messages, body }) => {
          const message = messages[messages.length - 1]
          const continuation = message.role === 'assistant'
          const previous = continuation ? message : messages.at(-2)
          const current = latest.current
          const conversationID = current.conversation.currentID()
          activeRequest.current = {
            conversationID,
            userMessageID: message.id,
            userText: continuation ? '' : agentMessageText(message),
            continuation,
            account: current.account(),
          }
          return {
            body: {
              conversationId: conversationID,
              parentMessageId: previous?.id ?? null,
              mode: continuation ? 'continue' : (body?.mode ?? 'append'),
              continuationToolCallId: continuation ? body?.continuationToolCallId : undefined,
              message,
              pageContext: current.pageContext(),
            },
          }
        },
      }),
    [identity]
  )

  const {
    messages: sdkMessages,
    setMessages,
    sendMessage,
    addToolOutput,
    status,
    stop,
    error,
    clearError,
  } = useChat<AgentChatMessage>({
    transport,
    throttle: 40,
    sendAutomaticallyWhen: () => false,
    onFinish: ({ message, isAbort, isError }) =>
      finish(isAbort ? 'stopped' : isError ? 'failed' : 'complete', message),
    onError: (chatError) => finish('failed', undefined, chatError),
  })
  const messages = conversation.viewCurrent ? sdkMessages : emptyMessages
  const generating = status === 'submitted' || status === 'streaming'
  const busy = generating || interacting || conversation.synchronizing || conversation.loading
  const latestMessage = messages.at(-1)
  const recoveringRun = latestMessage?.role === 'user' && latestMessage.run?.status === 'running'
  const awaitingConfirmation = messages.some(agentMessageNeedsConfirmation)

  function unlock(token: symbol | undefined) {
    if (interaction.current !== token) return
    interaction.current = undefined
    setInteracting(false)
  }

  function lock() {
    if (busy || interaction.current) return
    const token = Symbol()
    interaction.current = token
    setInteracting(true)
    return () => unlock(token)
  }

  function synchronize(conversationID: string, expectation?: AgentHistoryExpectation) {
    return conversation.synchronize(conversationID, setMessages, expectation)
  }

  function finish(result: AgentResponseOutcome, message?: AgentChatMessage, chatError?: Error) {
    const request = activeRequest.current
    if (!request || request.finalizing) return
    request.finalizing = true
    const token = interaction.current
    const id = request.conversationID
    if (!conversation.isCurrent(id)) {
      activeRequest.current = undefined
      unlock(token)
      return
    }
    const success = result === 'complete'
    setOutcome(result)
    if (!success) conversation.finishTitle(id, false)

    const conflict = chatError instanceof AgentRequestError && chatError.status === 409
    if (chatError) {
      toast.error(
        conflict && chatError.message.includes('conversation changed')
          ? t('craterAgent.conversationRefreshed')
          : chatError.message
      )
    }
    const assistantResponseExpected = Boolean(
      message &&
        (agentMessageText(message).trim() ||
          message.parts.some((part) => part.type.startsWith('tool-')))
    )
    const cancellation =
      success || conflict
        ? Promise.resolve()
        : (request.cancelPromise ?? cancelRun(identity, request))
    void cancellation
      .catch((cancelError: Error) => toast.error(cancelError.message))
      .then(() =>
        synchronize(
          id,
          request.continuation || chatError
            ? undefined
            : {
                userMessageID: request.userMessageID,
                assistantResponseExpected: result !== 'failed' && assistantResponseExpected,
                initialDelay: success ? undefined : 100,
              }
        )
      )
      .then(() => {
        if (!conversation.isCurrent(id) || activeRequest.current !== request) return
        if (chatError) {
          clearError()
          if (conflict) latest.current.restoreDraft(request.userText)
        }
        if (success && message) {
          setLiveReply({ id: message.id, account: request.account })
          conversation.finishTitle(id, true)
        }
      })
      .catch((syncError: Error) => toast.error(syncError.message))
      .finally(() => {
        if (activeRequest.current === request) activeRequest.current = undefined
        unlock(token)
      })
  }

  useEffect(() => {
    if (!open || busy || !recoveringRun) return
    let pending = false
    let disposed = false
    const id = conversation.id
    const timer = window.setInterval(() => {
      if (pending) return
      pending = true
      void latest.current.conversation
        .readHistory(id)
        .then((saved) => {
          if (!disposed && !interaction.current && saved) setMessages(saved)
        })
        .catch(() => {})
        .finally(() => {
          pending = false
        })
    }, 2_500)
    return () => {
      disposed = true
      window.clearInterval(timer)
    }
    // The latest conversation controller is read when polling.
  }, [busy, conversation.id, open, recoveringRun, setMessages])

  function start(send: () => Promise<void>, release: () => void) {
    clearError()
    setOutcome(undefined)
    setLiveReply(undefined)
    void send()
      .catch((failure: Error) => {
        if (activeRequest.current) finish('failed', undefined, failure)
        else {
          setOutcome('failed')
          toast.error(failure.message)
        }
      })
      .finally(() => {
        if (!activeRequest.current) release()
      })
  }

  function sendPrompt(prompt: string) {
    const text = prompt.trim()
    if (!text || awaitingConfirmation || recoveringRun) return false
    const release = lock()
    if (!release) return false
    conversation.beginTurn(messages.some(({ role }) => role === 'user') ? undefined : text)
    start(() => sendMessage({ text }), release)
    return true
  }

  function resendEditedMessage() {
    const text = editing?.text.trim()
    const index = messages.findIndex(({ id }) => id === editing?.id)
    if (!text || index < 0 || awaitingConfirmation || recoveringRun) return
    const release = lock()
    if (!release) return
    const first = index === messages.findIndex(({ role }) => role === 'user')
    conversation.beginTurn(first ? text : undefined, true)
    setMessages(messages.slice(0, index))
    setEditing(undefined)
    start(() => sendMessage({ text }, { body: { mode: 'replace' } }), release)
  }

  function continueForm(toolCallId: string) {
    const release = lock()
    if (!release) return false
    conversation.beginTurn()
    start(() => sendMessage(undefined, { body: { continuationToolCallId: toolCallId } }), release)
    return true
  }

  function cancel() {
    if (!generating || outcome === 'stopped') return
    const request = activeRequest.current
    if (request && !request.cancelPromise) request.cancelPromise = cancelRun(identity, request)
    setOutcome('stopped')
    void stop()
  }

  function reset(next: AgentChatMessage[]) {
    if (generating) void stop()
    activeRequest.current = undefined
    unlock(interaction.current)
    setMessages(next)
    setOutcome(undefined)
    setEditing(undefined)
    setLiveReply(undefined)
    clearError()
  }

  return {
    messages,
    busy,
    generating,
    stopping: outcome === 'stopped',
    recoveringRun,
    awaitingConfirmation,
    responseProgress: getAgentResponseProgress(messages, status, outcome),
    liveReply: liveReply?.account === options.account() ? liveReply?.id : undefined,
    editing,
    setEditing,
    error,
    synchronize,
    reset,
    sendPrompt,
    resendEditedMessage,
    continueForm,
    cancel,
    lock,
    isLocked: () => Boolean(interaction.current),
    mergeToolMessage: (saved: AgentChatMessage) => {
      setMessages((current) =>
        current.map((message) =>
          message.id === saved.id ? { ...saved, run: saved.run ?? message.run } : message
        )
      )
    },
    addToolOutput,
  }
}

export type AgentChatController = ReturnType<typeof useAgentChat>

async function cancelRun(identity: AgentIdentity, request: AgentRequest) {
  let lastError: unknown
  for (const delay of cancellationRetryDelays) {
    if (delay) await new Promise<void>((resolve) => window.setTimeout(resolve, delay))
    try {
      const { data } = await apiCancelAgentConversationRun(
        identity,
        request.conversationID,
        request.userMessageID
      )
      if (data) return
      lastError = undefined
    } catch (error) {
      lastError = error
    }
  }
  if (lastError) throw lastError
}
