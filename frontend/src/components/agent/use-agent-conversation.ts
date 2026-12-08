import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  type AgentChatMessage,
  type AgentConversation,
  type AgentIdentity,
  apiDeleteAgentConversation,
  apiGenerateAgentConversationTitle,
  apiGetAgentConversationMessages,
  apiGetAgentConversations,
  apiRenameAgentConversation,
} from '@/services/api/agent'

const activeConversationCache = new Map<string, string>()
const synchronizationRetryDelays = [0, 100, 250, 500, 1_000, 1_500]

export interface AgentHistoryExpectation {
  userMessageID: string
  assistantResponseExpected: boolean
  initialDelay?: number
}

interface ConversationOptions {
  identity: AgentIdentity
  userId?: number
  enabled: boolean
  open: boolean
  streamInProgress: () => boolean
  onReset: (messages: AgentChatMessage[]) => void
}

export function useAgentConversation(options: ConversationOptions) {
  const { t } = useTranslation()
  const { identity, userId, open, enabled } = options
  const identityKey = (userId ?? 0) + ':' + identity
  const [conversations, setConversations] = useState<AgentConversation[]>([])
  const [id, setID] = useState<string>(() => crypto.randomUUID())
  const [loadedIdentity, setLoadedIdentity] = useState<string>()
  const [synchronizing, setSynchronizing] = useState(false)
  const view = useRef({ id, identityKey })
  const navRequest = useRef(0)
  const syncRequest = useRef(0)
  const pendingTitle = useRef<{ id: string; text: string; requested: boolean } | undefined>(
    undefined
  )
  const latest = useRef(options)
  latest.current = options

  function isCurrentIdentity() {
    return latest.current.identity === identity && latest.current.userId === userId
  }

  function reset(nextID: string, messages: AgentChatMessage[]) {
    if (userId !== undefined) activeConversationCache.set(identityKey, nextID)
    view.current = { id: nextID, identityKey }
    syncRequest.current += 1
    pendingTitle.current = undefined
    setSynchronizing(false)
    setID(nextID)
    latest.current.onReset(messages)
  }
  const resetRef = useRef(reset)
  resetRef.current = reset

  useEffect(() => {
    if (!enabled || !open || userId === undefined) return
    // Opening the panel while its current request is still being saved must not
    // replace the stream with an earlier copy of the same conversation.
    if (view.current.identityKey === identityKey && latest.current.streamInProgress()) return
    const sequence = ++navRequest.current
    let disposed = false
    const isCurrent = () => !disposed && navRequest.current === sequence
    setLoadedIdentity(undefined)
    async function load() {
      try {
        const { data } = await apiGetAgentConversations(identity)
        if (!isCurrent()) return
        const cached = activeConversationCache.get(identityKey)
        const messages =
          cached && data.some((item) => item.id === cached)
            ? (await apiGetAgentConversationMessages(identity, cached)).data
            : []
        if (!isCurrent()) return
        setConversations(data)
        resetRef.current(cached ?? crypto.randomUUID(), messages)
      } catch (error) {
        if (isCurrent()) {
          if (view.current.identityKey !== identityKey) {
            setConversations([])
            resetRef.current(crypto.randomUUID(), [])
          }
          toast.error((error as Error).message)
        }
      } finally {
        if (isCurrent()) setLoadedIdentity(identityKey)
      }
    }
    void load()
    return () => {
      disposed = true
    }
  }, [enabled, identity, identityKey, open, userId])

  function create() {
    navRequest.current += 1
    reset(crypto.randomUUID(), [])
  }

  async function select(conversation: AgentConversation) {
    if (conversation.id === view.current.id) return
    const sequence = ++navRequest.current
    try {
      const { data } = await apiGetAgentConversationMessages(identity, conversation.id)
      if (sequence === navRequest.current && isCurrentIdentity()) reset(conversation.id, data)
    } catch (error) {
      if (sequence === navRequest.current && isCurrentIdentity())
        toast.error((error as Error).message)
    }
  }

  async function rename(conversationID: string, title: string) {
    try {
      await apiRenameAgentConversation(identity, conversationID, title)
      if (!isCurrentIdentity()) return
      setConversations((current) =>
        current.map((item) =>
          item.id === conversationID
            ? { ...item, title, customTitle: true, updatedAt: Date.now() }
            : item
        )
      )
    } catch (error) {
      if (isCurrentIdentity()) toast.error((error as Error).message)
    }
  }

  async function remove(conversationID: string) {
    try {
      await apiDeleteAgentConversation(identity, conversationID)
      if (!isCurrentIdentity()) return
      setConversations((current) => current.filter((item) => item.id !== conversationID))
      if (conversationID === view.current.id) create()
    } catch (error) {
      if (isCurrentIdentity()) toast.error((error as Error).message)
    }
  }

  function beginTurn(firstMessage?: string, replace = false) {
    navRequest.current += 1
    const conversationID = view.current.id
    setConversations((current) => {
      const existing = current.find((item) => item.id === conversationID)
      const now = Date.now()
      if (!existing) {
        return [
          { id: conversationID, title: '', createdAt: now, updatedAt: now, customTitle: false },
          ...current,
        ]
      }
      if (!replace || firstMessage === undefined || existing.customTitle) return current
      return current.map((item) =>
        item === existing
          ? { ...item, title: t('craterAgent.newConversation'), updatedAt: now }
          : item
      )
    })
    if (firstMessage !== undefined)
      pendingTitle.current = { id: conversationID, text: firstMessage, requested: false }
  }

  function finishTitle(conversationID: string, success: boolean) {
    const pending = pendingTitle.current
    if (!pending || pending.id !== conversationID || pending.requested) return
    if (!success) {
      pendingTitle.current = undefined
      return
    }
    pending.requested = true
    void apiGenerateAgentConversationTitle(identity, pending.id, pending.text)
      .then(({ data }) => {
        const title = data?.title?.trim()
        if (!title || !isCurrentIdentity() || pendingTitle.current !== pending) return
        setConversations((current) =>
          current.map((item) =>
            item.id === pending.id && !item.customTitle
              ? { ...item, title, updatedAt: Date.now() }
              : item
          )
        )
      })
      .catch(() => {})
      .finally(() => {
        if (pendingTitle.current === pending) pendingTitle.current = undefined
      })
  }

  function isCurrent(conversationID: string) {
    return (
      view.current.id === conversationID &&
      view.current.identityKey === identityKey &&
      isCurrentIdentity()
    )
  }

  async function readHistory(conversationID: string) {
    const selection = view.current
    if (!isCurrent(conversationID)) return
    const { data } = await apiGetAgentConversationMessages(identity, conversationID)
    if (selection === view.current && isCurrent(conversationID)) return data
  }

  async function synchronize(
    conversationID: string,
    publish: (messages: AgentChatMessage[]) => void,
    expectation?: AgentHistoryExpectation
  ) {
    if (!isCurrent(conversationID)) return
    const sequence = ++syncRequest.current
    const stillCurrent = () => sequence === syncRequest.current && isCurrent(conversationID)
    setSynchronizing(true)
    let messages: AgentChatMessage[] = []
    try {
      if (expectation?.initialDelay) await wait(expectation.initialDelay)
      for (const delay of synchronizationRetryDelays) {
        if (delay) await wait(delay)
        if (!stillCurrent()) return
        messages = (await apiGetAgentConversationMessages(identity, conversationID)).data
        if (!stillCurrent()) return
        if (expectedHistorySaved(messages, expectation)) {
          publish(messages)
          return messages
        }
      }
      publish(messages)
      throw new Error(t('craterAgent.syncFailed'))
    } finally {
      if (stillCurrent()) setSynchronizing(false)
    }
  }

  const viewCurrent = view.current.identityKey === identityKey
  return {
    id,
    identityKey,
    viewCurrent,
    conversations: viewCurrent ? conversations : [],
    hasSelected: viewCurrent && conversations.some((item) => item.id === id),
    loading: open && loadedIdentity !== identityKey,
    synchronizing,
    create,
    select,
    rename,
    remove,
    beginTurn,
    finishTitle,
    isCurrent,
    currentID: () => view.current.id,
    readHistory,
    synchronize,
  }
}

export type AgentConversationController = ReturnType<typeof useAgentConversation>

function expectedHistorySaved(messages: AgentChatMessage[], expectation?: AgentHistoryExpectation) {
  if (!expectation) return true
  const index = messages.findIndex(({ id }) => id === expectation.userMessageID)
  return (
    index >= 0 &&
    (!expectation.assistantResponseExpected ||
      messages.slice(index + 1).some(({ role }) => role === 'assistant'))
  )
}

function wait(delay: number) {
  return new Promise<void>((resolve) => window.setTimeout(resolve, delay))
}
