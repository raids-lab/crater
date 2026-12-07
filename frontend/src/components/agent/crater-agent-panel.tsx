import { useQuery } from '@tanstack/react-query'
import { useLocation, useNavigate, useRouter } from '@tanstack/react-router'
import { useAtom, useAtomValue, useSetAtom, useStore } from 'jotai'
import { XIcon } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import { type AgentIdentity, apiGetAgentAvailability } from '@/services/api/agent'

import {
  atomAgentActionContext,
  atomAgentConversationScope,
  atomAgentFormRuntime,
  atomAgentPageResourceContext,
  atomAgentPanelOpen,
  atomAgentUserFloatingButtonEnabled,
  atomUserContext,
  atomUserInfo,
} from '@/utils/store'

import { AgentChatContent } from './agent-chat-content'
import { copyAgentText } from './agent-chat-message'
import { AgentComposer } from './agent-composer'
import type { AgentConversationScope } from './agent-context'
import { buildPageContext } from './agent-page-context'
import { AgentPanelLayout } from './agent-panel-layout'
import { getWaitingPlatformModelMessage } from './agent-response-progress'
import { ConversationSidebar } from './conversation-sidebar'
import { type AgentActionsController, useAgentActions } from './use-agent-actions'
import { type AgentChatController, useAgentChat } from './use-agent-chat'
import { useAgentConversation } from './use-agent-conversation'

export function CraterAgentPanel({ identity }: { identity: AgentIdentity }) {
  const { t } = useTranslation()
  const store = useStore()
  const navigate = useNavigate()
  const router = useRouter()
  const { pathname } = useLocation()
  const user = useAtomValue(atomUserInfo)
  const userId = user?.id
  const account = useAtomValue(atomUserContext)?.queue
  const [open, setOpen] = useAtom(atomAgentPanelOpen)
  const [action, setAction] = useAtom(atomAgentActionContext)
  const runtime = useAtomValue(atomAgentFormRuntime)
  const resource = useAtomValue(atomAgentPageResourceContext)
  const setConversationScope = useSetAtom(atomAgentConversationScope)
  const floatingButtonEnabled = useAtomValue(atomAgentUserFloatingButtonEnabled)
  const [input, setInput] = useState('')
  const composerRef = useRef<HTMLTextAreaElement>(null)
  const availability = useQuery({
    queryKey: ['agent', 'availability'],
    queryFn: apiGetAgentAvailability,
    staleTime: 5 * 60 * 1_000,
  })
  const enabled = availability.data?.data.enabled === true
  const currentPageContext = () =>
    buildPageContext(
      store.get(atomAgentActionContext),
      store.get(atomAgentFormRuntime),
      store.get(atomAgentPageResourceContext),
      router.state.location.pathname
    )
  const currentAccount = () => store.get(atomUserContext)?.queue

  // Conversation selection installs its saved messages in the SDK and resets
  // the current draft and action work. The SDK owns the only message list.
  const conversation = useAgentConversation({
    identity,
    userId,
    enabled,
    open,
    streamInProgress: () => chat.generating || chat.isLocked(),
    onReset: (messages) => {
      chat.reset(messages)
      actions.reset()
      setInput('')
    },
  })
  const chat: AgentChatController = useAgentChat({
    identity,
    open,
    conversation,
    pageContext: currentPageContext,
    account: currentAccount,
    restoreDraft: (text) => setInput((current) => (current.trim() ? current : text)),
  })
  const sendPrompt = (prompt: string) => {
    if (chat.sendPrompt(prompt)) setInput('')
  }
  const close = () => setOpen(false)
  const currentScope = (): AgentConversationScope | undefined => {
    const userId = store.get(atomUserInfo)?.id
    const account = currentAccount()
    if (userId && account) return { userId, account, conversationId: conversation.currentID() }
  }
  const actions: AgentActionsController = useAgentActions({
    identity,
    open,
    pathname,
    formRuntime: runtime,
    conversation,
    chat,
    currentScope,
    pageContext: currentPageContext,
    closePanel: close,
    sendPrompt,
  })
  const { id: conversationId, hasSelected } = conversation

  useEffect(() => {
    if (identity !== 'user' || !userId || !account || !hasSelected) return
    const scope = { userId, account, conversationId }
    setConversationScope(scope)
    return () => setConversationScope((current) => (current === scope ? undefined : current))
  }, [identity, userId, account, conversationId, hasSelected, setConversationScope])

  return (
    <AgentPanelLayout
      open={enabled && open}
      onOpenChange={setOpen}
      showLauncher={enabled && floatingButtonEnabled}
      history={
        <ConversationSidebar
          conversations={conversation.conversations}
          activeConversationID={conversationId}
          busy={chat.busy}
          onCreate={conversation.create}
          onSelect={(item) => void conversation.select(item)}
          onRename={(id, title) => void conversation.rename(id, title)}
          onDelete={(id) => void conversation.remove(id)}
          onCopyID={(text) => copyAgentText(text, t)}
        />
      }
    >
      {action && (
        <div className="bg-muted/50 flex items-start justify-between gap-3 border-b px-4 py-3">
          <div className="min-w-0">
            <p className="text-sm font-semibold">{action.title}</p>
            <p className="text-muted-foreground mt-0.5 text-xs">{action.prompt}</p>
          </div>
          <Button
            type="button"
            size="icon"
            variant="ghost"
            className="size-7 shrink-0"
            aria-label={t('craterAgent.clearTask')}
            onClick={() => setAction(undefined)}
          >
            <XIcon />
          </Button>
        </div>
      )}
      <AgentChatContent
        identity={identity}
        user={user}
        account={account}
        accountKey={conversation.identityKey + ':' + (account ?? 0)}
        conversationID={conversationId}
        pageRoute={pathname}
        pageContext={
          chat.messages.length === 0
            ? buildPageContext(action, runtime, resource, pathname)
            : undefined
        }
        runtime={runtime}
        chat={chat}
        actions={actions}
        hasDraft={Boolean(input.trim())}
        onSelectExample={(example) => {
          setInput(example)
          composerRef.current?.focus()
        }}
        sendPrompt={sendPrompt}
        close={close}
      />
      <AgentComposer
        composerRef={composerRef}
        input={input}
        setInput={setInput}
        onSend={() => sendPrompt(input)}
        onStop={chat.cancel}
        onConfigureModel={() => {
          close()
          void navigate({ to: '/portal/more/user', hash: 'personal-llm' })
        }}
        busy={chat.busy}
        generating={chat.generating}
        stopping={chat.stopping}
        recoveringRun={Boolean(chat.recoveringRun)}
        awaitingConfirmation={chat.awaitingConfirmation}
        platformWaitMessage={getWaitingPlatformModelMessage(chat.messages, chat.responseProgress)}
      />
    </AgentPanelLayout>
  )
}
