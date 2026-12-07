import { useChat } from '@ai-sdk/react'
import { useQuery } from '@tanstack/react-query'
import { useLocation, useNavigate } from '@tanstack/react-router'
import { DefaultChatTransport, type UIMessage } from 'ai'
import { useAtom, useAtomValue, useSetAtom } from 'jotai'
import { HTTPError } from 'ky'
import {
  BotIcon,
  CopyIcon,
  PanelLeftCloseIcon,
  PanelLeftOpenIcon,
  PencilIcon,
  SendIcon,
  SquareIcon,
  XIcon,
} from 'lucide-react'
import {
  type FormEvent,
  Fragment,
  type KeyboardEvent,
  type PointerEvent,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Button } from '@/components/ui/button'
import { ScrollArea } from '@/components/ui/scroll-area'
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from '@/components/ui/sheet'
import { Textarea } from '@/components/ui/textarea'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'

import type {
  AgentActionContext,
  AgentFormPatch,
  AgentFormRuntime,
  AgentPageContext,
  AgentResourceContext,
} from '@/components/agent/agent-context'
import { getAgentSubmissionFeedback } from '@/components/agent/agent-form-feedback'
import {
  type AgentSubmissionRecord,
  readAgentSubmission,
} from '@/components/agent/agent-form-submission'
import {
  AgentAssistantContent,
  AgentMarkdown,
  agentAssistantBlocks,
  agentMessageText as messageText,
} from '@/components/agent/agent-message-content'
import { AgentProgressCard } from '@/components/agent/agent-progress-card'
import {
  type AgentResponseOutcome,
  type AgentResponseProgress,
  getAgentResponseProgress,
  getSavedAgentProgress,
  getWaitingPlatformModelMessage,
} from '@/components/agent/agent-response-progress'
import {
  type AgentCloneCardActions,
  AgentRecordedToolCard,
  AgentToolCard,
  type AgentToolPart,
  confirmedAgentJobName,
  isAgentConfirmationTool,
  parsePatches,
} from '@/components/agent/agent-tool-card'
import { AgentWelcome } from '@/components/agent/agent-welcome'
import { ConversationSidebar } from '@/components/agent/conversation-sidebar'
import {
  agentNavigationFormTarget,
  isAgentNavigationBlocked,
  isAgentNavigationDestination,
  isAgentNavigationUnfinished,
  needsAgentFormOptions,
} from '@/components/agent/form-capabilities'
import { getNewJobLink } from '@/components/job/new-job-button'
import { UserAvatar } from '@/components/user/user-avatar'

import {
  type AgentChatMessage,
  type AgentConversation,
  type AgentIdentity,
  agentIdentityHeader,
  apiCancelAgentConversationRun,
  apiDeleteAgentConversation,
  apiGetAgentAvailability,
  apiGetAgentConversationMessages,
  apiGetAgentConversations,
  apiRenameAgentConversation,
  apiSaveAgentToolOutput,
} from '@/services/api/agent'
import { JobType, apiJobGetDetail } from '@/services/api/vcjob'
import { apiFetch } from '@/services/client'

import {
  atomAgentActionContext,
  atomAgentConversationScope,
  atomAgentCreatedJob,
  atomAgentFormRuntime,
  atomAgentPageResourceContext,
  atomAgentPanelOpen,
  atomAgentUserFloatingButtonEnabled,
  atomUserContext,
  atomUserInfo,
} from '@/utils/store'

import { cn } from '@/lib/utils'

const chatEndpoint = '/api/v1/agent/chat'
const streamThrottleMilliseconds = 40
const panelWidthStorageKey = 'crater_agent_panel_width'
const defaultPanelWidth = 760
const minimumPanelWidth = 560
const maximumPanelWidth = 1100
const bottomStickThreshold = 96
const activeConversationCache = new Map<string, string>()
type PendingConversationTitle = {
  conversationID: string
  firstMessage: string
}

type AgentSendMode = 'append' | 'replace'

type PendingFormAction = {
  messageID: string
  toolCallID: string
  path: string
  capabilityID: string
  automatic: boolean
  startedAt: number
  notified: boolean
}

type CloneDraft = NonNullable<AgentCloneCardActions['draft']> & {
  messageID: string
  toolCallID: string
  instanceId: string
  userId: number
}

type AgentRequestContext = {
  conversationID: string
  userMessageID: string
  userText: string
  continuation: boolean
  finalizing: boolean
  cancelPromise?: Promise<void>
}

type SynchronizationExpectation = {
  userMessageID: string
  assistantResponseExpected: boolean
  initialDelay?: number
}

type SynchronizeConversation = (
  conversationID: string,
  expectation?: SynchronizationExpectation
) => Promise<void>

const synchronizationRetryDelays = [0, 100, 250, 500, 1_000, 1_500]
const cancellationRetryDelays = [0, 100, 250, 500]

function createConversationID() {
  return crypto.randomUUID()
}

function clampPanelWidth(width: number) {
  if (typeof window === 'undefined') return defaultPanelWidth
  const viewportMaximum = Math.max(320, Math.min(maximumPanelWidth, window.innerWidth - 16))
  const viewportMinimum = Math.min(minimumPanelWidth, viewportMaximum)
  return Math.min(viewportMaximum, Math.max(viewportMinimum, width))
}

function initialPanelWidth() {
  if (typeof window === 'undefined') return defaultPanelWidth
  const storedWidth = Number(localStorage.getItem(panelWidthStorageKey))
  if (!Number.isFinite(storedWidth) || storedWidth <= 0) return defaultPanelWidth
  return Math.min(maximumPanelWidth, Math.max(minimumPanelWidth, storedWidth))
}

function AgentAvatar() {
  return (
    <Avatar className="mt-1 size-7 shrink-0">
      <AvatarFallback className="bg-primary/10 text-primary">
        <BotIcon className="size-3.5" />
      </AvatarFallback>
    </Avatar>
  )
}

type ResizeHandleProps = {
  panelWidth: number
  setPanelWidth: (width: number) => void
}

function ResizeHandle({ panelWidth, setPanelWidth }: ResizeHandleProps) {
  const { t } = useTranslation()
  const startRef = useRef<{ pointerX: number; panelWidth: number } | null>(null)
  const currentWidthRef = useRef(panelWidth)
  currentWidthRef.current = panelWidth

  useEffect(
    () => () => {
      document.body.style.cursor = ''
      document.body.style.userSelect = ''
    },
    []
  )

  const startResize = (event: PointerEvent<HTMLDivElement>) => {
    startRef.current = { pointerX: event.clientX, panelWidth: clampPanelWidth(panelWidth) }
    event.currentTarget.setPointerCapture(event.pointerId)
    document.body.style.cursor = 'ew-resize'
    document.body.style.userSelect = 'none'
  }

  const resize = (event: PointerEvent<HTMLDivElement>) => {
    const start = startRef.current
    if (!start) return
    const nextWidth = clampPanelWidth(start.panelWidth + start.pointerX - event.clientX)
    currentWidthRef.current = nextWidth
    setPanelWidth(nextWidth)
  }

  const finishResize = (event: PointerEvent<HTMLDivElement>) => {
    if (!startRef.current) return
    startRef.current = null
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId)
    }
    document.body.style.cursor = ''
    document.body.style.userSelect = ''
    localStorage.setItem(panelWidthStorageKey, String(currentWidthRef.current))
  }

  const resizeWithKeyboard = (event: KeyboardEvent<HTMLDivElement>) => {
    let nextWidth = clampPanelWidth(panelWidth)
    if (event.key === 'ArrowLeft') nextWidth += 24
    else if (event.key === 'ArrowRight') nextWidth -= 24
    else if (event.key === 'Home') nextWidth = minimumPanelWidth
    else if (event.key === 'End') nextWidth = maximumPanelWidth
    else return

    event.preventDefault()
    nextWidth = clampPanelWidth(nextWidth)
    setPanelWidth(nextWidth)
    localStorage.setItem(panelWidthStorageKey, String(nextWidth))
  }

  return (
    <div
      role="separator"
      tabIndex={0}
      aria-label={t('craterAgent.resize')}
      aria-orientation="vertical"
      aria-valuemin={minimumPanelWidth}
      aria-valuemax={maximumPanelWidth}
      aria-valuenow={Math.round(clampPanelWidth(panelWidth))}
      className="group absolute inset-y-0 -left-1.5 z-50 hidden w-3 cursor-ew-resize touch-none outline-none min-[576px]:block"
      onKeyDown={resizeWithKeyboard}
      onPointerCancel={finishResize}
      onPointerDown={startResize}
      onPointerMove={resize}
      onPointerUp={finishResize}
    >
      <span className="bg-border group-hover:bg-primary group-focus-visible:bg-primary absolute inset-y-0 left-1/2 w-px transition-colors" />
    </div>
  )
}

type ChatMessageProps = {
  identity: AgentIdentity
  message: AgentChatMessage
  user?: { name: string; avatar?: string }
  busy: boolean
  progress?: AgentResponseProgress
  editing: boolean
  editingText: string
  onEditingTextChange: (text: string) => void
  onCopy: (text: string) => void
  onEdit: (messageID: string, text: string) => void
  onCancelEdit: () => void
  onResend: (event: FormEvent) => void
  runtime?: AgentFormRuntime
  onNavigate: (messageID: string, part: AgentToolPart, path: string) => Promise<void>
  onNavigateJob: (messageID: string, part: AgentToolPart, jobName: string) => Promise<void>
  onApply: (
    messageID: string,
    part: AgentToolPart,
    patches: readonly AgentFormPatch[]
  ) => Promise<string[]>
  onReject: (messageID: string, part: AgentToolPart) => Promise<void>
  onContinue: (messageID: string, part: AgentToolPart) => Promise<void>
  cloneActions: (messageID: string, part: AgentToolPart) => AgentCloneCardActions | undefined
}

function isPendingConfirmationToolPart(part: AgentToolPart) {
  return isAgentConfirmationTool(part.type) && part.state === 'input-available'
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

function ChatMessage({
  identity,
  message,
  user,
  busy,
  progress,
  editing,
  editingText,
  onEditingTextChange,
  onCopy,
  onEdit,
  onCancelEdit,
  onResend,
  runtime,
  onNavigate,
  onNavigateJob,
  onApply,
  onReject,
  onContinue,
  cloneActions,
}: ChatMessageProps) {
  const { t } = useTranslation()
  const text = messageText(message)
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
        onNavigate={(path) => onNavigate(message.id, part, path)}
        onNavigateJob={(jobName) => onNavigateJob(message.id, part, jobName)}
        onApply={(patches) => onApply(message.id, part, patches)}
        onReject={() => onReject(message.id, part)}
        onContinue={() => onContinue(message.id, part)}
        clone={cloneActions(message.id, part)}
      />
    )

  if (editing) {
    return (
      <form className="flex flex-row-reverse items-start gap-2.5" onSubmit={onResend}>
        <UserAvatar user={user} className="mt-1" />
        <div className="border-primary/40 bg-background min-w-0 flex-1 space-y-2 rounded-2xl border p-3 shadow-sm">
          <Textarea
            autoFocus
            rows={2}
            value={editingText}
            className="max-h-40 min-h-20 resize-none overflow-y-auto"
            aria-label={t('craterAgent.editMessage')}
            onChange={(event) => onEditingTextChange(event.target.value)}
            onKeyDown={(event) => {
              if (event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229) return
              if (event.key === 'Escape') onCancelEdit()
              if (event.key === 'Enter' && !event.shiftKey) {
                event.preventDefault()
                event.currentTarget.form?.requestSubmit()
              }
            }}
          />
          <div className="flex justify-end gap-2">
            <Button type="button" size="sm" variant="ghost" onClick={onCancelEdit}>
              <XIcon />
              {t('craterAgent.cancelEdit')}
            </Button>
            <Button type="submit" size="sm" disabled={!editingText.trim()}>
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

type CraterAgentPanelProps = {
  identity: AgentIdentity
}

function AgentTurnProgress({ progress }: { progress: AgentResponseProgress }) {
  return (
    <div className={assistantReplyClass}>
      <AgentAvatar />
      <div className="min-w-0 flex-1">
        <AgentProgressCard progress={progress} />
      </div>
    </div>
  )
}

export function CraterAgentPanel({ identity }: CraterAgentPanelProps) {
  const { t } = useTranslation()
  const user = useAtomValue(atomUserInfo)
  const userID = user?.id
  const queue = useAtomValue(atomUserContext)?.queue
  const queueRef = useRef(queue)
  queueRef.current = queue
  const userIdRef = useRef(userID)
  userIdRef.current = userID
  const [input, setInput] = useState('')
  const [open, setOpen] = useAtom(atomAgentPanelOpen)
  const actionContext = useAtomValue(atomAgentActionContext)
  const clearActionContext = useSetAtom(atomAgentActionContext)
  const formRuntime = useAtomValue(atomAgentFormRuntime)
  const setConversationScope = useSetAtom(atomAgentConversationScope)
  const latestCreatedJob = useAtomValue(atomAgentCreatedJob)
  const resourceContext = useAtomValue(atomAgentPageResourceContext)
  const navigate = useNavigate()
  const location = useLocation()
  const floatingButtonEnabled = useAtomValue(atomAgentUserFloatingButtonEnabled)
  const availabilityQuery = useQuery({
    queryKey: ['agent', 'availability'],
    queryFn: apiGetAgentAvailability,
    staleTime: 5 * 60 * 1_000,
  })
  const available = availabilityQuery.data?.data.enabled === true
  const identityCacheKey = `${userID ?? 0}:${identity}`
  const [cancelled, setCancelled] = useState(false)
  const [responseOutcome, setResponseOutcome] = useState<AgentResponseOutcome>()
  const [editingMessageID, setEditingMessageID] = useState<string>()
  const [editingText, setEditingText] = useState('')
  const [panelWidth, setPanelWidth] = useState(initialPanelWidth)
  const [historyOpen, setHistoryOpen] = useState(
    () => typeof window === 'undefined' || window.innerWidth >= 640
  )
  const [conversations, setConversations] = useState<AgentConversation[]>([])
  const [activeConversationID, setActiveConversationID] = useState<string>(createConversationID)
  const hasSelectedConversation = conversations.some(({ id }) => id === activeConversationID)
  const [requestLocked, setRequestLocked] = useState(false)
  const [toolExecuting, setToolExecuting] = useState(false)
  const toolExecutingRef = useRef(false)
  const [synchronizing, setSynchronizing] = useState(false)
  const [historyLoadedIdentity, setHistoryLoadedIdentity] = useState<string>()
  const composerRef = useRef<HTMLTextAreaElement>(null)
  const viewportRef = useRef<HTMLDivElement | null>(null)
  const stickToBottomRef = useRef(true)
  const pendingTitleRef = useRef<PendingConversationTitle | undefined>(undefined)
  const sendModeRef = useRef<AgentSendMode>('append')
  const activeRequestRef = useRef<AgentRequestContext | undefined>(undefined)
  const continuedNavigationRef = useRef(new Set<string>())
  const continuationRef = useRef<string | undefined>(undefined)
  const pendingFormActionRef = useRef<PendingFormAction | undefined>(undefined)
  const liveCloneMessageRef = useRef<string | undefined>(undefined)
  const [cloneDraft, setCloneDraft] = useState<CloneDraft>()
  const pollFormActionRef = useRef<() => void>(() => {})
  const interactionLockedRef = useRef(false)
  const navigationSequenceRef = useRef(0)
  const synchronizationSequenceRef = useRef(0)
  const synchronizeConversationRef = useRef<SynchronizeConversation>(async () => {})
  const activeConversationIDRef = useRef(activeConversationID)
  activeConversationIDRef.current = activeConversationID
  const formRuntimeRef = useRef(formRuntime)
  formRuntimeRef.current = formRuntime
  const actionContextRef = useRef(actionContext)
  actionContextRef.current = actionContext
  const resourceContextRef = useRef(resourceContext)
  resourceContextRef.current = resourceContext
  const pathnameRef = useRef(location.pathname)
  pathnameRef.current = location.pathname
  const currentPageContextRef = useRef<() => AgentPageContext | undefined>(() => undefined)
  currentPageContextRef.current = () =>
    buildPageContext(
      actionContextRef.current,
      formRuntimeRef.current,
      resourceContextRef.current,
      pathnameRef.current
    )
  const transport = useMemo(
    () =>
      new DefaultChatTransport<AgentChatMessage>({
        api: chatEndpoint,
        headers: () => ({
          [agentIdentityHeader]: identity,
        }),
        fetch: agentFetch,
        prepareSendMessagesRequest: ({ messages }) => {
          const message = messages[messages.length - 1]
          const continuation = message.role === 'assistant'
          const parentMessageID = continuation
            ? message.id
            : messages.length > 1
              ? messages[messages.length - 2].id
              : null
          const mode = continuation ? 'continue' : sendModeRef.current
          const conversationID = activeConversationIDRef.current
          activeRequestRef.current = {
            conversationID,
            userMessageID: message.id,
            userText: continuation ? '' : messageText(message),
            continuation,
            finalizing: false,
          }
          sendModeRef.current = 'append'
          return {
            body: {
              conversationId: conversationID,
              parentMessageId: parentMessageID,
              mode,
              continuationToolCallId: continuation ? continuationRef.current : undefined,
              message,
              pageContext: currentPageContextRef.current(),
            },
          }
        },
      }),
    [identity]
  )
  const generatePendingConversationTitle = (conversationID: string) => {
    const pendingTitle = pendingTitleRef.current
    if (!pendingTitle || pendingTitle.conversationID !== conversationID) return
    pendingTitleRef.current = undefined

    void requestConversationTitle(identity, pendingTitle.conversationID, pendingTitle.firstMessage)
      .then((title) => {
        if (!title) return
        setConversations((current) =>
          current.map((conversation) =>
            conversation.id === pendingTitle.conversationID && !conversation.customTitle
              ? { ...conversation, title, updatedAt: Date.now() }
              : conversation
          )
        )
      })
      .catch(() => {
        // Title generation is optional and must never interrupt the conversation.
      })
  }
  const { messages, setMessages, sendMessage, addToolOutput, status, stop, error, clearError } =
    useChat<AgentChatMessage>({
      transport,
      throttle: streamThrottleMilliseconds,
      sendAutomaticallyWhen: () => false,
      onFinish: ({ message, isAbort, isError }) => {
        const request = activeRequestRef.current
        if (!request || request.finalizing) return
        request.finalizing = true
        setResponseOutcome(isAbort ? 'stopped' : isError ? 'failed' : 'complete')
        if (isAbort || isError) {
          if (pendingTitleRef.current?.conversationID === request.conversationID) {
            pendingTitleRef.current = undefined
          }
        }
        const assistantResponseExpected =
          messageText(message).trim().length > 0 ||
          message.parts.some((part) => part.type.startsWith('tool-'))
        const cancellation =
          isAbort || isError
            ? (request.cancelPromise ??
              cancelActiveRun(request.conversationID, request.userMessageID))
            : Promise.resolve()
        void cancellation
          .catch((cancelError: Error) => toast.error(cancelError.message))
          .then(() =>
            synchronizeConversationRef.current(
              request.conversationID,
              request.continuation
                ? undefined
                : {
                    userMessageID: request.userMessageID,
                    assistantResponseExpected: !isError && assistantResponseExpected,
                    initialDelay: isAbort || isError ? 100 : undefined,
                  }
            )
          )
          .then(() => {
            if (!isAbort && !isError) {
              liveCloneMessageRef.current = message.id
              generatePendingConversationTitle(request.conversationID)
            }
          })
          .catch((syncError: Error) => toast.error(syncError.message))
          .finally(() => {
            if (activeRequestRef.current === request) activeRequestRef.current = undefined
            interactionLockedRef.current = false
            setRequestLocked(false)
          })
      },
      onError: (chatError) => {
        const request = activeRequestRef.current
        if (!request || request.finalizing) return
        request.finalizing = true
        setResponseOutcome('failed')
        if (pendingTitleRef.current?.conversationID === request.conversationID) {
          pendingTitleRef.current = undefined
        }
        toast.error(
          chatError instanceof AgentRequestError &&
            chatError.status === 409 &&
            chatError.message.includes('conversation changed')
            ? t('craterAgent.conversationRefreshed')
            : chatError.message
        )
        const conflict = chatError instanceof AgentRequestError && chatError.status === 409
        void (
          request.cancelPromise ??
          (conflict
            ? Promise.resolve()
            : cancelActiveRun(request.conversationID, request.userMessageID))
        )
          .catch((cancelError: Error) => toast.error(cancelError.message))
          .then(() => synchronizeConversationRef.current(request.conversationID))
          .then(() => {
            clearError()
            if (conflict) {
              setInput((current) => (current.trim() ? current : request.userText))
            }
          })
          .catch((syncError: Error) => toast.error(syncError.message))
          .finally(() => {
            if (activeRequestRef.current === request) activeRequestRef.current = undefined
            interactionLockedRef.current = false
            setRequestLocked(false)
          })
      },
    })
  const cancelActiveRun = async (conversationID: string, userMessageID: string) => {
    let lastError: Error | undefined
    for (const delay of cancellationRetryDelays) {
      if (delay > 0) await new Promise((resolve) => window.setTimeout(resolve, delay))
      try {
        const response = await apiCancelAgentConversationRun(
          identity,
          conversationID,
          userMessageID
        )
        if (response.data) return
        lastError = undefined
      } catch (cancelError) {
        lastError = cancelError instanceof Error ? cancelError : new Error(String(cancelError))
      }
    }
    if (lastError) throw lastError
  }
  const synchronizeConversation: SynchronizeConversation = async (conversationID, expectation) => {
    const synchronizationSequence = synchronizationSequenceRef.current + 1
    synchronizationSequenceRef.current = synchronizationSequence
    setSynchronizing(true)
    let latestMessages: AgentChatMessage[] = []
    try {
      if (expectation?.initialDelay) {
        await new Promise((resolve) => window.setTimeout(resolve, expectation.initialDelay))
      }
      for (const delay of synchronizationRetryDelays) {
        if (delay > 0) await new Promise((resolve) => window.setTimeout(resolve, delay))
        latestMessages = (await apiGetAgentConversationMessages(identity, conversationID)).data
        const userMessageIndex = expectation
          ? latestMessages.findIndex((candidate) => candidate.id === expectation.userMessageID)
          : -1
        const responseSaved =
          !expectation ||
          (userMessageIndex >= 0 &&
            (!expectation.assistantResponseExpected ||
              latestMessages
                .slice(userMessageIndex + 1)
                .some((candidate) => candidate.role === 'assistant')))
        if (responseSaved) {
          if (activeConversationIDRef.current === conversationID) setMessages(latestMessages)
          return
        }
      }
      if (activeConversationIDRef.current === conversationID) setMessages(latestMessages)
      throw new Error(t('craterAgent.syncFailed'))
    } finally {
      if (synchronizationSequenceRef.current === synchronizationSequence) {
        setSynchronizing(false)
      }
    }
  }
  synchronizeConversationRef.current = synchronizeConversation
  const generating = status === 'submitted' || status === 'streaming'
  const showWelcome = messages.length === 0
  const responseProgress = getAgentResponseProgress(
    messages,
    status,
    cancelled ? 'stopped' : responseOutcome
  )
  const platformWaitMessage = getWaitingPlatformModelMessage(messages, responseProgress)
  const createdJob =
    identity === 'user' &&
    latestCreatedJob?.conversationId === activeConversationID &&
    latestCreatedJob.userId === userID &&
    latestCreatedJob.account === queue &&
    !messages.some((message) =>
      message.parts.some((part) => {
        if (part.type !== 'tool-navigate_to_page' || !('output' in part)) return false
        const receipt = readAgentSubmission(part.output)
        return receipt?.phase === 'submitted' && receipt.jobName === latestCreatedJob.jobName
      })
    )
      ? latestCreatedJob
      : undefined
  const [slowPlatformMessage, setSlowPlatformMessage] = useState<string>()
  const showPersonalModelLink =
    platformWaitMessage !== undefined && platformWaitMessage === slowPlatformMessage
  useEffect(() => {
    if (!open || !platformWaitMessage) return
    const reminder = window.setTimeout(() => setSlowPlatformMessage(platformWaitMessage), 20_000)
    return () => window.clearTimeout(reminder)
  }, [open, platformWaitMessage])
  const historyLoading = open && historyLoadedIdentity !== identityCacheKey
  const busy = generating || synchronizing || requestLocked || historyLoading || toolExecuting
  const latestMessage = messages.at(-1)
  const recoveringRun = latestMessage?.role === 'user' && latestMessage.run?.status === 'running'
  const completedParts =
    latestMessage?.role === 'assistant' && latestMessage.run?.status === 'completed'
      ? latestMessage.parts
      : []
  const followUpJob = completedParts
    .filter(
      (part): part is typeof part & AgentToolPart => part.type === 'tool-navigate_to_job_detail'
    )
    .map(confirmedAgentJobName)
    .filter((jobName) => jobName !== undefined)
    .at(-1)
  const appliedCurrentForm =
    formRuntime &&
    formRuntime.account === queue &&
    completedParts.some(
      (part) =>
        part.type === 'tool-propose_form_patch' &&
        'state' in part &&
        part.state === 'output-available' &&
        isRecord(part.input) &&
        part.input.instanceId === formRuntime.instanceId &&
        isRecord(part.output) &&
        part.output.status === 'accepted'
    )
  const awaitingConfirmation = messages.some(
    (message) =>
      message.run?.status !== 'canceled' &&
      message.parts.some(
        (part) =>
          part.type.startsWith('tool-') &&
          (isPendingConfirmationToolPart(part as AgentToolPart) ||
            isAgentNavigationUnfinished(part))
      )
  )

  useEffect(() => {
    if (identity !== 'user' || !userID || !queue || !hasSelectedConversation) return
    const scope = { userId: userID, account: queue, conversationId: activeConversationID }
    setConversationScope(scope)
    return () => setConversationScope((current) => (current === scope ? undefined : current))
  }, [identity, userID, queue, activeConversationID, hasSelectedConversation, setConversationScope])

  useEffect(() => {
    if (!available || !open || userID === undefined) return
    let disposed = false
    const navigationSequence = navigationSequenceRef.current + 1
    navigationSequenceRef.current = navigationSequence
    setHistoryLoadedIdentity(undefined)
    void apiGetAgentConversations(identity)
      .then(async (response) => {
        if (disposed || navigationSequenceRef.current !== navigationSequence) return
        const loadedConversations = response.data
        const cachedConversationID =
          activeConversationCache.get(identityCacheKey) ?? createConversationID()
        const cachedConversation = loadedConversations.find(
          (conversation) => conversation.id === cachedConversationID
        )
        const loadedMessages = cachedConversation
          ? (await apiGetAgentConversationMessages(identity, cachedConversation.id)).data
          : []
        if (disposed || navigationSequenceRef.current !== navigationSequence) return
        activeConversationCache.set(identityCacheKey, cachedConversationID)
        setConversations(loadedConversations)
        setActiveConversationID(cachedConversationID)
        setMessages(loadedMessages)
        setInput('')
        setCancelled(false)
        setResponseOutcome(undefined)
        setEditingMessageID(undefined)
        setEditingText('')
        setHistoryLoadedIdentity(identityCacheKey)
      })
      .catch((loadError: Error) => {
        if (disposed || navigationSequenceRef.current !== navigationSequence) return
        setHistoryLoadedIdentity(identityCacheKey)
        toast.error(loadError.message)
      })
    return () => {
      disposed = true
    }
  }, [available, identity, identityCacheKey, open, setMessages, userID])

  useEffect(() => {
    if (!open || busy || !recoveringRun) return
    let pending = false
    let disposed = false
    const timer = window.setInterval(() => {
      if (pending) return
      pending = true
      void apiGetAgentConversationMessages(identity, activeConversationID)
        .then(({ data }) => {
          if (!disposed && activeConversationIDRef.current === activeConversationID)
            setMessages(data)
        })
        .catch(() => undefined)
        .finally(() => {
          pending = false
        })
    }, 2_500)
    return () => {
      disposed = true
      window.clearInterval(timer)
    }
  }, [activeConversationID, busy, identity, open, recoveringRun, setMessages])

  useEffect(() => {
    if (!open) return
    const viewport = viewportRef.current
    if (!viewport) return

    stickToBottomRef.current = true
    const trackPosition = () => {
      const distanceFromBottom = viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight
      stickToBottomRef.current = distanceFromBottom < bottomStickThreshold
    }
    viewport.addEventListener('scroll', trackPosition, { passive: true })
    const frame = requestAnimationFrame(() => {
      viewport.scrollTop = viewport.scrollHeight
    })
    return () => {
      cancelAnimationFrame(frame)
      viewport.removeEventListener('scroll', trackPosition)
    }
  }, [open])

  useEffect(() => {
    if (!open || !busy) return
    let frame: number
    const followStreamingOutput = () => {
      const viewport = viewportRef.current
      if (!viewport) return
      if (stickToBottomRef.current) viewport.scrollTop = viewport.scrollHeight
      frame = requestAnimationFrame(followStreamingOutput)
    }
    frame = requestAnimationFrame(followStreamingOutput)
    return () => cancelAnimationFrame(frame)
  }, [busy, open])

  useEffect(() => {
    const viewport = viewportRef.current
    if (!open || busy || !viewport || !stickToBottomRef.current) return
    const frame = requestAnimationFrame(() => {
      viewport.scrollTop = viewport.scrollHeight
    })
    return () => cancelAnimationFrame(frame)
  }, [busy, messages, open])

  const updateConversations = (updater: (current: AgentConversation[]) => AgentConversation[]) => {
    setConversations(updater)
  }

  const resetConversationView = (conversationID: string, nextMessages: UIMessage[]) => {
    if (userID !== undefined) activeConversationCache.set(identityCacheKey, conversationID)
    synchronizationSequenceRef.current += 1
    sendModeRef.current = 'append'
    activeRequestRef.current = undefined
    pendingFormActionRef.current = undefined
    liveCloneMessageRef.current = undefined
    setCloneDraft(undefined)
    continuationRef.current = undefined
    continuedNavigationRef.current.clear()
    interactionLockedRef.current = false
    setRequestLocked(false)
    pendingTitleRef.current = undefined
    setSynchronizing(false)
    setActiveConversationID(conversationID)
    setMessages(nextMessages)
    setInput('')
    setCancelled(false)
    setResponseOutcome(undefined)
    setEditingMessageID(undefined)
    setEditingText('')
    clearError()
    stickToBottomRef.current = true
  }

  const createNewConversation = () => {
    if (busy) return
    navigationSequenceRef.current += 1
    resetConversationView(createConversationID(), [])
  }

  const selectConversation = (conversation: AgentConversation) => {
    if (busy || conversation.id === activeConversationID) return
    const navigationSequence = navigationSequenceRef.current + 1
    navigationSequenceRef.current = navigationSequence
    void apiGetAgentConversationMessages(identity, conversation.id)
      .then((response) => {
        if (navigationSequenceRef.current !== navigationSequence) return
        resetConversationView(conversation.id, response.data)
      })
      .catch((loadError: Error) => toast.error(loadError.message))
  }

  const ensureActiveConversation = () => {
    updateConversations((current) => {
      if (current.some((conversation) => conversation.id === activeConversationID)) return current
      const now = Date.now()
      return [
        {
          id: activeConversationID,
          title: '',
          createdAt: now,
          updatedAt: now,
          customTitle: false,
        },
        ...current,
      ]
    })
  }

  const sendPrompt = (prompt: string) => {
    const text = prompt.trim()
    if (!text || busy || recoveringRun || awaitingConfirmation || interactionLockedRef.current)
      return
    interactionLockedRef.current = true
    setRequestLocked(true)
    navigationSequenceRef.current += 1
    const isFirstMessage = !messages.some((message) => message.role === 'user')
    ensureActiveConversation()
    if (isFirstMessage) {
      pendingTitleRef.current = { conversationID: activeConversationID, firstMessage: text }
    }
    stickToBottomRef.current = true
    clearError()
    setCancelled(false)
    setResponseOutcome(undefined)
    setInput('')
    sendModeRef.current = 'append'
    void sendMessage({ text })
  }

  const submit = (event: FormEvent) => {
    event.preventDefault()
    sendPrompt(input)
  }

  const resendEditedMessage = (event: FormEvent) => {
    event.preventDefault()
    const text = editingText.trim()
    const messageIndex = messages.findIndex((message) => message.id === editingMessageID)
    if (
      !text ||
      busy ||
      recoveringRun ||
      awaitingConfirmation ||
      interactionLockedRef.current ||
      messageIndex < 0
    )
      return
    interactionLockedRef.current = true
    setRequestLocked(true)

    const firstUserMessageIndex = messages.findIndex((message) => message.role === 'user')
    if (messageIndex === firstUserMessageIndex) {
      updateConversations((current) =>
        current.map((conversation) =>
          conversation.id === activeConversationID && !conversation.customTitle
            ? {
                ...conversation,
                title: t('craterAgent.newConversation'),
                updatedAt: Date.now(),
              }
            : conversation
        )
      )
      pendingTitleRef.current = { conversationID: activeConversationID, firstMessage: text }
    }
    stickToBottomRef.current = true
    clearError()
    setCancelled(false)
    setResponseOutcome(undefined)
    sendModeRef.current = 'replace'
    setMessages(messages.slice(0, messageIndex))
    setEditingMessageID(undefined)
    setEditingText('')
    void sendMessage({ text })
  }

  const renameConversation = (conversationID: string, title: string) => {
    void apiRenameAgentConversation(identity, conversationID, title)
      .then(() =>
        updateConversations((current) =>
          current.map((conversation) =>
            conversation.id === conversationID
              ? { ...conversation, title, customTitle: true, updatedAt: Date.now() }
              : conversation
          )
        )
      )
      .catch((renameError: Error) => toast.error(renameError.message))
  }

  const deleteConversation = (conversationID: string) => {
    void apiDeleteAgentConversation(identity, conversationID)
      .then(() => {
        updateConversations((current) =>
          current.filter((conversation) => conversation.id !== conversationID)
        )
        if (conversationID === activeConversationID) {
          navigationSequenceRef.current += 1
          resetConversationView(createConversationID(), [])
        }
      })
      .catch((deleteError: Error) => toast.error(deleteError.message))
  }

  const copyMessage = (text: string) => {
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

  const saveToolOutput = async (
    messageID: string,
    part: AgentToolPart,
    output: Record<string, unknown>
  ) => {
    const response = await apiSaveAgentToolOutput(identity, activeConversationID, {
      messageId: messageID,
      toolCallId: part.toolCallId,
      state: 'output-available',
      output,
      pageContext: currentPageContextRef.current(),
    })
    if (activeConversationIDRef.current !== activeConversationID) return
    if (typeof response.data === 'object' && response.data.message) {
      const saved = response.data.message
      setMessages((current) =>
        current.map((message) =>
          // Prefer the server's Run. Older write-back responses may omit it.
          message.id === saved.id ? { ...saved, run: saved.run ?? message.run } : message
        )
      )
      const savedOutput = response.data.output
      return isRecord(savedOutput)
        ? { ...savedOutput, claimed: response.data.claimed === true }
        : undefined
    }
    await addToolOutput({
      tool: part.type.slice('tool-'.length),
      toolCallId: part.toolCallId,
      output,
    })
    return output
  }

  const withToolAction = async <T,>(action: () => Promise<T>) => {
    if (toolExecutingRef.current || busy) throw new Error(t('craterAgent.toolFailed'))
    toolExecutingRef.current = true
    setToolExecuting(true)
    try {
      return await action()
    } finally {
      toolExecutingRef.current = false
      setToolExecuting(false)
    }
  }

  const ensureNavigationOrder = (messageID: string, part: AgentToolPart) => {
    const message = messages.find((candidate) => candidate.id === messageID)
    if (isAgentNavigationBlocked(message?.parts ?? [], part.toolCallId)) {
      throw new Error(t('craterAgent.navigationWaiting'))
    }
  }

  const navigateFromTool = async (messageID: string, part: AgentToolPart, path: string) => {
    return withToolAction(async () => {
      ensureNavigationOrder(messageID, part)
      if (!isAgentNavigationDestination(identity, path)) {
        throw new Error(t('craterAgent.navigationNotAllowed'))
      }
      const source = isRecord(part.input) ? part.input.cloneJobName : undefined
      if (typeof source === 'string') {
        const capabilityID = agentNavigationFormTarget(part.input, path)
        const scopedQueue = queueRef.current
        const scopedUser = userIdRef.current
        if (
          identity !== 'user' ||
          !capabilityID?.startsWith('job.') ||
          source.length > 253 ||
          !/^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$/.test(source)
        )
          throw new Error(t('craterAgent.navigationNotAllowed'))
        const { data: job } = await apiJobGetDetail(source)
        const dest = getNewJobLink(job.jobType)
        if (
          job.jobName !== source ||
          dest.to !== path ||
          ![
            JobType.Custom,
            JobType.Jupyter,
            JobType.WebIDE,
            JobType.Pytorch,
            JobType.Tensorflow,
          ].includes(job.jobType) ||
          queueRef.current !== scopedQueue ||
          userIdRef.current !== scopedUser ||
          activeConversationIDRef.current !== activeConversationID
        )
          throw new Error(t('craterAgent.formChanged'))
        if (part.state === 'input-available') {
          const saved = await saveToolOutput(messageID, part, {
            status: 'accepted',
            path,
            capabilityId: capabilityID,
            assistanceStatus: 'waiting',
          })
          if (
            saved?.status !== 'accepted' ||
            queueRef.current !== scopedQueue ||
            userIdRef.current !== scopedUser ||
            activeConversationIDRef.current !== activeConversationID
          ) {
            throw new Error(t('craterAgent.formChanged'))
          }
        }
        await navigate({ ...dest, search: { fromJob: source } })
        pendingFormActionRef.current = {
          messageID,
          toolCallID: part.toolCallId,
          path,
          capabilityID,
          automatic: true,
          startedAt: Date.now(),
          notified: false,
        }
        actionContextRef.current = undefined
        clearActionContext(undefined)
        return
      }
      const orderInput = part.input as { approvalOrderId?: unknown; editApprovalOrder?: unknown }
      const boardID = (part.input as { tensorboardId?: unknown }).tensorboardId
      const orderID = orderInput.approvalOrderId
      if (typeof orderID === 'number' && Number.isSafeInteger(orderID) && orderID > 0) {
        if (path === '/admin/more/orders' && identity === 'admin') {
          await navigate({
            to: '/admin/more/orders/$id',
            params: { id: String(orderID) },
            search: { tab: 'detail' },
          })
        } else if (path === '/portal/more/orders' && identity === 'user') {
          await navigate({
            to: '/portal/more/orders/$id',
            params: { id: String(orderID) },
            search: { edit: orderInput.editApprovalOrder === true ? true : undefined },
          })
        } else {
          throw new Error(t('craterAgent.navigationNotAllowed'))
        }
        await saveToolOutput(messageID, part, {
          status: 'accepted',
          path,
          approvalOrderId: orderID,
        })
        return
      }
      if (
        path === '/portal/jobs/tensorboard' &&
        typeof boardID === 'string' &&
        /^[a-f0-9]{8}$/.test(boardID)
      ) {
        await navigate({ to: '/portal/jobs/tensorboard', search: { panel: boardID } })
      } else if (
        path === '/portal/more/orders' &&
        agentNavigationFormTarget(part.input, path) === 'approval.job-request'
      ) {
        await navigate({ to: '/portal/more/orders', search: { requestLock: true } })
      } else {
        await navigate({ to: path })
      }
      if (needsAgentFormOptions(part.input, path)) {
        const target = agentNavigationFormTarget(part.input, path)
        if (!target) throw new Error(t('craterAgent.formChanged'))
        await saveToolOutput(messageID, part, {
          status: 'accepted',
          path,
          capabilityId: target,
          assistanceStatus: 'waiting',
        })
        pendingFormActionRef.current = {
          messageID,
          toolCallID: part.toolCallId,
          path,
          capabilityID: target,
          automatic: true,
          startedAt: Date.now(),
          notified: false,
        }
        actionContextRef.current = undefined
        clearActionContext(undefined)
        return
      }
      await saveToolOutput(messageID, part, { status: 'accepted', path })
    })
  }

  const navigateToJobDetailFromTool = async (
    messageID: string,
    part: AgentToolPart,
    jobName: string
  ) => {
    return withToolAction(async () => {
      ensureNavigationOrder(messageID, part)
      if (!jobName) throw new Error(t('craterAgent.navigationNotAllowed'))
      if (identity === 'admin') {
        await navigate({ to: '/admin/jobs/$name', params: { name: jobName } })
      } else {
        await navigate({ to: '/portal/jobs/detail/$name', params: { name: jobName } })
      }
      await saveToolOutput(messageID, part, { status: 'accepted', jobName })
    })
  }

  const applyFormPatch = async (
    messageID: string,
    part: AgentToolPart,
    patches: readonly AgentFormPatch[]
  ) => {
    return withToolAction(async () => {
      const proposal = part.input as
        | { instanceId?: string; capabilityId?: string; schemaVersion?: number }
        | undefined
      if (
        !formRuntime ||
        formRuntime.account !== queueRef.current ||
        proposal?.instanceId !== formRuntime.instanceId ||
        proposal?.capabilityId !== formRuntime.capability.id ||
        proposal.schemaVersion !== formRuntime.capability.schemaVersion
      ) {
        throw new Error(t('craterAgent.formChanged'))
      }
      const runtime = formRuntime
      const originatingQueue = queueRef.current
      const changedPaths = await runtime.apply(patches, async (paths) => {
        const saved = await saveToolOutput(messageID, part, {
          status: 'accepted',
          changedPaths: paths,
        })
        if (
          saved?.status !== 'accepted' ||
          queueRef.current !== originatingQueue ||
          formRuntimeRef.current?.instanceId !== runtime.instanceId
        ) {
          throw new Error(t('craterAgent.formChanged'))
        }
      })
      if (changedPaths.length === 0) throw new Error(t('craterAgent.formChanged'))
      toast.success(t('craterAgent.formApplied'))
      return changedPaths
    })
  }

  const prepareCurrentClone = async (messageID: string, part: AgentToolPart) => {
    await withToolAction(async () => {
      const runtime = formRuntimeRef.current
      const source = isRecord(part.input) ? part.input.cloneJobName : undefined
      const scopedUser = userIdRef.current
      const scopedAccount = queueRef.current
      if (
        !runtime?.submission ||
        !scopedUser ||
        !scopedAccount ||
        runtime.account !== scopedAccount ||
        runtime.submission.sourceJob !== source ||
        runtime.capability.route !== pathnameRef.current
      ) {
        throw new Error(t('craterAgent.formChanged'))
      }
      const prepared = await runtime.submission.prepare()
      if (!prepared) throw new Error(t('craterAgent.clone.validation'))
      if (
        formRuntimeRef.current !== runtime ||
        userIdRef.current !== scopedUser ||
        queueRef.current !== scopedAccount ||
        activeConversationIDRef.current !== activeConversationID
      ) {
        throw new Error(t('craterAgent.formChanged'))
      }
      const saved = await saveToolOutput(messageID, part, {
        status: 'accepted',
        submission: {
          phase: 'prepared',
          revision: prepared.revision,
          instanceId: runtime.instanceId,
          schemaVersion: runtime.capability.schemaVersion,
        },
      })
      if (readAgentSubmission(saved)?.revision !== prepared.revision)
        throw new Error(t('craterAgent.formChanged'))
      setCloneDraft({
        ...prepared,
        messageID,
        toolCallID: part.toolCallId,
        instanceId: runtime.instanceId,
        account: scopedAccount,
        userId: scopedUser,
        jobType: runtime.capability.title,
      })
    })
  }

  const confirmClone = async (messageID: string, part: AgentToolPart, draft: CloneDraft) => {
    const runtime = formRuntimeRef.current
    const sameDraftScope = () =>
      runtime &&
      formRuntimeRef.current === runtime &&
      runtime.instanceId === draft.instanceId &&
      activeConversationIDRef.current === activeConversationID &&
      queueRef.current === draft.account &&
      userIdRef.current === draft.userId
    if (!sameDraftScope() || !runtime?.submission?.matches(draft.revision)) {
      setCloneDraft(undefined)
      throw new Error(t('craterAgent.formChanged'))
    }
    await withToolAction(async () => {
      let claimed: AgentSubmissionRecord | undefined
      let phase: 'failed' | 'unknown' | undefined
      let errorCode: string | undefined
      try {
        const stale = () => new Error(t('craterAgent.formChanged'))
        const created = await runtime.submission?.submit(
          draft.revision,
          async (requestDigest) => {
            if (!sameDraftScope()) throw stale()
            const saved = await saveToolOutput(messageID, part, {
              status: 'accepted',
              submission: {
                phase: 'confirmed',
                revision: draft.revision,
                instanceId: runtime.instanceId,
                schemaVersion: runtime.capability.schemaVersion,
                requestDigest,
              },
            })
            const record = readAgentSubmission(saved)
            if (saved?.claimed !== true || record?.phase !== 'confirmed') throw stale()
            claimed = record
            if (!sameDraftScope()) throw stale()
            return {
              conversationId: activeConversationID,
              messageId: messageID,
              toolCallId: part.toolCallId,
              revision: draft.revision,
            }
          },
          stale
        )
        if (!claimed) throw new Error(t('craterAgent.formChanged'))
        if (created?.metadata.name !== claimed.jobName) phase = 'unknown'
      } catch (failure) {
        if (!claimed) {
          await synchronizeConversationRef.current(activeConversationID)
          throw failure
        }
        const status = isRecord(failure) ? failure.httpStatus : undefined
        phase =
          typeof status === 'number' && status >= 400 && status < 500 && status !== 408
            ? 'failed'
            : 'unknown'
        errorCode = getAgentSubmissionFeedback({ status: 'error', error: failure })?.code
      } finally {
        setCloneDraft(undefined)
      }
      if (phase && queueRef.current === draft.account && userIdRef.current === draft.userId) {
        await saveToolOutput(messageID, part, {
          status: 'accepted',
          submission: { phase, revision: draft.revision, errorCode },
        }).catch(() => undefined)
      }
      await synchronizeConversationRef.current(activeConversationID)
    })
  }

  const cloneActions = (
    messageID: string,
    part: AgentToolPart
  ): AgentCloneCardActions | undefined => {
    if (
      identity !== 'user' ||
      part.type !== 'tool-navigate_to_page' ||
      !isRecord(part.input) ||
      typeof part.input.cloneJobName !== 'string' ||
      typeof part.input.path !== 'string'
    )
      return undefined
    const { path, cloneJobName } = part.input
    const matchingForm = () =>
      pathnameRef.current === path &&
      formRuntimeRef.current?.account === queueRef.current &&
      formRuntimeRef.current?.submission?.sourceJob === cloneJobName
    const draft =
      cloneDraft?.messageID === messageID &&
      cloneDraft.toolCallID === part.toolCallId &&
      cloneDraft.userId === userID &&
      cloneDraft.account === queue &&
      formRuntime?.instanceId === cloneDraft.instanceId &&
      formRuntime.submission?.matches(cloneDraft.revision)
        ? cloneDraft
        : undefined
    return {
      draft,
      prepare: () =>
        part.state === 'output-available' &&
        matchingForm() &&
        formRuntimeRef.current?.submission?.loadStatus() === 'ready'
          ? prepareCurrentClone(messageID, part)
          : navigateFromTool(messageID, part, path),
      submit: () => (draft ? confirmClone(messageID, part, draft) : Promise.resolve()),
      edit: () => {
        if (matchingForm()) setOpen(false)
        else
          void navigateFromTool(messageID, part, path)
            .then(() => setOpen(false))
            .catch((failure: Error) => toast.error(failure.message))
      },
      reconcile: () =>
        withToolAction(async () => {
          const record = readAgentSubmission(part.output)
          if (!record?.revision) return
          const saved = await saveToolOutput(messageID, part, {
            status: 'accepted',
            submission: { phase: 'reconcile', revision: record.revision },
          })
          if (readAgentSubmission(saved)?.phase !== 'submitted') {
            toast.info(t('craterAgent.clone.unknown'))
          }
        }),
      view: (jobName) => {
        void navigate({ to: '/portal/jobs/detail/$name', params: { name: jobName } })
      },
      track: (jobName) => sendPrompt(t('craterAgent.followUp.jobStatusPrompt', { jobName })),
    }
  }

  const rejectTool = async (messageID: string, part: AgentToolPart) => {
    if (
      part.state === 'output-available' &&
      isRecord(part.input) &&
      typeof part.input.cloneJobName === 'string'
    ) {
      return withToolAction(async () => {
        await saveToolOutput(messageID, part, {
          status: 'accepted',
          submission: { phase: 'canceled', revision: readAgentSubmission(part.output)?.revision },
        })
        setCloneDraft(undefined)
      })
    }
    await withToolAction(() =>
      saveToolOutput(
        messageID,
        part,
        isAgentNavigationUnfinished(part) &&
          part.state === 'output-available' &&
          isRecord(part.input)
          ? { status: 'accepted', path: part.input.path, assistanceStatus: 'skipped' }
          : { status: 'rejected' }
      )
    )
  }

  const continueFormAction = async (messageID: string, part: AgentToolPart) => {
    const source =
      isRecord(part.input) && typeof part.input.sourceToolCallId === 'string'
        ? part.input.sourceToolCallId
        : part.toolCallId
    const navigation = messages
      .find((message) => message.id === messageID)
      ?.parts.find((candidate) => 'toolCallId' in candidate && candidate.toolCallId === source) as
      | AgentToolPart
      | undefined
    if (!navigation || !isRecord(navigation.input)) throw new Error(t('craterAgent.formChanged'))
    const path = String(navigation.input.path)
    const capabilityID = agentNavigationFormTarget(navigation.input, path)
    if (!capabilityID) throw new Error(t('craterAgent.formChanged'))
    if (typeof navigation.input.cloneJobName === 'string') {
      return navigateFromTool(messageID, navigation, path)
    }
    await withToolAction(async () => {
      ensureNavigationOrder(messageID, navigation)
      await navigate({ to: path })
      await formRuntimeRef.current?.retryOptions?.()
      continuedNavigationRef.current.clear()
      pendingFormActionRef.current = {
        messageID,
        toolCallID: source,
        path,
        capabilityID,
        automatic: true,
        startedAt: Date.now(),
        notified: false,
      }
    })
  }

  // Candidate queries may finish after the navigation or its initial wait timed out.
  // Resume only this action; never wait for or execute a later navigation card.
  pollFormActionRef.current = () => {
    if (!open || busy || interactionLockedRef.current || toolExecutingRef.current) return
    const last = messages.at(-1)
    if (last?.role !== 'assistant' || last.run?.status === 'canceled') return
    const clone = last.parts.find(
      (part) =>
        part.type === 'tool-navigate_to_page' &&
        'input' in part &&
        isRecord(part.input) &&
        typeof part.input.cloneJobName === 'string'
    ) as AgentToolPart | undefined
    if (
      clone &&
      identity === 'user' &&
      isRecord(clone.input) &&
      typeof clone.input.path === 'string'
    ) {
      const key = `clone:${last.id}:${clone.toolCallId}`
      const runOnce = (stage: string, action: () => Promise<unknown>) => {
        const keyForStage = `${key}:${stage}`
        if (continuedNavigationRef.current.has(keyForStage)) return
        continuedNavigationRef.current.add(keyForStage)
        void action().catch((failure: Error) => toast.error(failure.message))
      }
      if (clone.state === 'input-available' && liveCloneMessageRef.current === last.id) {
        const clonePath = clone.input.path
        runOnce('open', () => navigateFromTool(last.id, clone, clonePath))
        return
      }
      const runtime = formRuntimeRef.current
      if (
        isRecord(clone.output) &&
        clone.output.status === 'accepted' &&
        !readAgentSubmission(clone.output) &&
        runtime?.submission?.sourceJob === clone.input.cloneJobName &&
        runtime?.submission?.loadStatus() === 'ready' &&
        runtime.account === queueRef.current &&
        pathnameRef.current === clone.input.path
      ) {
        const proposal = last.parts.find(
          (part) =>
            part.type === 'tool-propose_form_patch' &&
            'input' in part &&
            isRecord(part.input) &&
            part.input.sourceToolCallId === clone.toolCallId
        ) as AgentToolPart | undefined
        if (
          clone.input.cloneEdit !== true ||
          (isRecord(proposal?.output) && proposal.output.status === 'accepted')
        ) {
          runOnce(`prepare:${runtime.instanceId}`, () => prepareCurrentClone(last.id, clone))
          return
        }
        if (proposal?.state === 'input-available' && isRecord(proposal.input)) {
          const patches = parsePatches(proposal.input.patches)
          runOnce(`apply:${proposal.toolCallId}`, () => applyFormPatch(last.id, proposal, patches))
          return
        }
      }
    }
    const navigation = last.parts.find(
      (part) =>
        isAgentNavigationUnfinished(part) && 'state' in part && part.state === 'output-available'
    ) as AgentToolPart | undefined
    if (!navigation || !isRecord(navigation.input) || !isRecord(navigation.output)) return
    const path = String(navigation.input.path)
    const capabilityID = agentNavigationFormTarget(navigation.input, path)
    if (!capabilityID) return
    let pending = pendingFormActionRef.current
    if (pending?.toolCallID !== navigation.toolCallId || pending.messageID !== last.id) {
      pending = {
        messageID: last.id,
        toolCallID: navigation.toolCallId,
        path,
        capabilityID,
        automatic: ['waiting', 'options-error'].includes(
          String(navigation.output.assistanceStatus)
        ),
        startedAt: Date.now(),
        notified: false,
      }
      pendingFormActionRef.current = pending
    }
    if (!pending.automatic) return
    const runtime = formRuntimeRef.current
    const matches = pathnameRef.current === path && runtime?.capability.id === capabilityID
    const cloneSource =
      typeof navigation.input.cloneJobName === 'string' ? navigation.input.cloneJobName : undefined
    const cloneStatus =
      cloneSource && runtime?.submission?.sourceJob === cloneSource
        ? runtime.submission.loadStatus()
        : undefined
    if (!matches || !runtime.optionsReady() || (cloneSource && cloneStatus !== 'ready')) {
      if (
        !pending.notified &&
        (cloneStatus === 'error' ||
          runtime?.optionsStatus?.() === 'error' ||
          Date.now() - pending.startedAt > 8_000)
      ) {
        pending.notified = true
        void withToolAction(() =>
          saveToolOutput(last.id, navigation, {
            status: 'accepted',
            path,
            capabilityId: capabilityID,
            assistanceStatus: 'options-error',
          })
        ).catch((failure: Error) => toast.error(failure.message))
      }
      return
    }
    const key = `${last.id}:${navigation.toolCallId}:${runtime.instanceId}`
    if (continuedNavigationRef.current.has(key)) return
    continuedNavigationRef.current.add(key)
    pending.automatic = false
    continuationRef.current = navigation.toolCallId
    interactionLockedRef.current = true
    setRequestLocked(true)
    clearError()
    setCancelled(false)
    setResponseOutcome(undefined)
    void sendMessage()
  }

  useEffect(() => {
    const timer = window.setInterval(() => pollFormActionRef.current(), 250)
    return () => window.clearInterval(timer)
  }, [])

  const handleOpenChange = (nextOpen: boolean) => {
    if (nextOpen) {
      stickToBottomRef.current = true
      setHistoryLoadedIdentity(undefined)
    }
    setOpen(nextOpen)
  }
  const historyActionLabel = historyOpen
    ? t('craterAgent.collapseHistory')
    : t('craterAgent.expandHistory')
  const sendActionLabel = generating ? t('craterAgent.stop') : t('craterAgent.send')

  return (
    <Sheet open={available && open} onOpenChange={handleOpenChange}>
      {available && floatingButtonEnabled && (
        <SheetTrigger asChild>
          <Button
            aria-label={t('craterAgent.open')}
            data-crater-agent-launcher=""
            className="fixed right-6 bottom-6 z-40 size-14 rounded-full shadow-xl"
            size="icon"
          >
            <BotIcon className="size-6" />
          </Button>
        </SheetTrigger>
      )}
      <SheetContent
        showCloseButton={false}
        className="w-auto max-w-[calc(100vw-1rem)]! gap-0 p-0"
        style={{ width: panelWidth }}
      >
        <ResizeHandle panelWidth={panelWidth} setPanelWidth={setPanelWidth} />
        <SheetHeader className="flex h-13 shrink-0 flex-row items-center justify-between gap-3 border-b px-4 py-0 text-left">
          <SheetTitle className="flex min-w-0 items-center gap-2 text-base">
            <BotIcon aria-hidden="true" className="text-primary size-4 shrink-0" />
            Crater-Agent
          </SheetTitle>
          <SheetDescription className="sr-only">{t('craterAgent.description')}</SheetDescription>
          <div className="text-muted-foreground flex items-center gap-1">
            <Tooltip>
              <TooltipTrigger asChild>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="size-8"
                  aria-label={historyActionLabel}
                  aria-expanded={historyOpen}
                  onClick={() => setHistoryOpen((current) => !current)}
                >
                  {historyOpen ? <PanelLeftCloseIcon /> : <PanelLeftOpenIcon />}
                </Button>
              </TooltipTrigger>
              <TooltipContent side="bottom">{historyActionLabel}</TooltipContent>
            </Tooltip>
            <Tooltip>
              <TooltipTrigger asChild>
                <SheetClose asChild>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    className="size-8"
                    aria-label={t('craterAgent.close')}
                  >
                    <XIcon />
                  </Button>
                </SheetClose>
              </TooltipTrigger>
              <TooltipContent side="bottom">{t('craterAgent.close')}</TooltipContent>
            </Tooltip>
          </div>
        </SheetHeader>
        <div className="flex min-h-0 flex-1 overflow-hidden">
          <div
            className={cn(
              'h-full shrink-0 overflow-hidden motion-safe:transition-[width] motion-safe:duration-200',
              historyOpen ? 'w-28 min-[400px]:w-36 sm:w-44' : 'w-0'
            )}
            inert={!historyOpen}
          >
            <ConversationSidebar
              conversations={conversations}
              activeConversationID={activeConversationID}
              busy={busy}
              onCreate={createNewConversation}
              onSelect={selectConversation}
              onRename={renameConversation}
              onDelete={deleteConversation}
              onCopyID={copyMessage}
            />
          </div>
          <section className="flex min-w-0 flex-1 flex-col">
            {actionContext && (
              <div className="bg-muted/50 flex items-start justify-between gap-3 border-b px-4 py-3">
                <div className="min-w-0">
                  <p className="text-sm font-semibold">{actionContext.title}</p>
                  <p className="text-muted-foreground mt-0.5 text-xs">{actionContext.prompt}</p>
                </div>
                <Button
                  type="button"
                  size="icon"
                  variant="ghost"
                  className="size-7 shrink-0"
                  aria-label={t('craterAgent.clearTask')}
                  onClick={() => clearActionContext(undefined)}
                >
                  <XIcon />
                </Button>
              </div>
            )}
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
                className={cn(
                  'mx-auto w-full max-w-3xl min-w-0 space-y-5',
                  showWelcome ? 'my-auto' : 'pr-1'
                )}
              >
                {showWelcome && (
                  <AgentWelcome
                    key={`${identityCacheKey}:${activeConversationID}`}
                    identity={identity}
                    accountKey={`${identityCacheKey}:${queue ?? 0}`}
                    pageRoute={location.pathname}
                    pageContext={currentPageContextRef.current()}
                    disabled={busy || awaitingConfirmation}
                    onSelectExample={(example) => {
                      setInput(example)
                      composerRef.current?.focus()
                    }}
                  />
                )}
                {messages.map((message) => {
                  const savedProgress = getSavedAgentProgress(message)
                  return (
                    <Fragment key={message.id}>
                      <ChatMessage
                        identity={identity}
                        message={message}
                        user={user}
                        busy={busy || recoveringRun}
                        progress={
                          savedProgress ??
                          (responseProgress?.messageID === message.id
                            ? responseProgress
                            : undefined)
                        }
                        editing={message.id === editingMessageID}
                        editingText={editingText}
                        onEditingTextChange={setEditingText}
                        onCopy={copyMessage}
                        onEdit={(messageID, text) => {
                          setEditingMessageID(messageID)
                          setEditingText(text)
                        }}
                        onCancelEdit={() => {
                          setEditingMessageID(undefined)
                          setEditingText('')
                        }}
                        onResend={resendEditedMessage}
                        runtime={formRuntime}
                        onNavigate={navigateFromTool}
                        onNavigateJob={navigateToJobDetailFromTool}
                        onApply={applyFormPatch}
                        onReject={rejectTool}
                        onContinue={continueFormAction}
                        cloneActions={cloneActions}
                      />
                      {message.role === 'user' && savedProgress && (
                        <AgentTurnProgress progress={savedProgress} />
                      )}
                    </Fragment>
                  )
                })}
                {!busy &&
                  !awaitingConfirmation &&
                  !input.trim() &&
                  (followUpJob || appliedCurrentForm) && (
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
                              sendPrompt(
                                t('craterAgent.followUp.jobLogsPrompt', { jobName: followUpJob })
                              )
                            }
                          >
                            {t('craterAgent.followUp.jobLogs')}
                          </Button>
                        </>
                      )}
                      {appliedCurrentForm && (
                        <Button
                          type="button"
                          size="sm"
                          variant="outline"
                          onClick={() => setOpen(false)}
                        >
                          {t('craterAgent.followUp.reviewForm')}
                        </Button>
                      )}
                    </div>
                  )}
                {responseProgress &&
                  !responseProgress.messageID &&
                  !getSavedAgentProgress(latestMessage) && (
                    <AgentTurnProgress progress={responseProgress} />
                  )}
                {error && <p className="text-destructive text-sm">{error.message}</p>}
              </div>
            </ScrollArea>
            <form
              className="mx-auto w-full max-w-3xl shrink-0 px-4 pt-2 pb-3 sm:px-5"
              onSubmit={submit}
            >
              {showPersonalModelLink && (
                <div
                  role="status"
                  className="text-muted-foreground mb-2 flex flex-wrap items-center justify-between gap-1 text-xs"
                >
                  <span>{t('craterAgent.platformModelSlow')}</span>
                  <Button
                    type="button"
                    variant="link"
                    className="h-auto p-0 text-xs"
                    onClick={() => {
                      handleOpenChange(false)
                      void navigate({ to: '/portal/more/user', hash: 'personal-llm' })
                    }}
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
                  placeholder={
                    awaitingConfirmation
                      ? t('craterAgent.confirmationRequiredPlaceholder')
                      : t('craterAgent.placeholder')
                  }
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
                    generating
                      ? cancelled
                      : busy || recoveringRun || awaitingConfirmation || input.trim().length === 0
                  }
                  aria-label={sendActionLabel}
                  title={sendActionLabel}
                  onClick={
                    generating
                      ? () => {
                          const request = activeRequestRef.current
                          if (request && !request.cancelPromise) {
                            request.cancelPromise = cancelActiveRun(
                              request.conversationID,
                              request.userMessageID
                            )
                          }
                          void stop()
                          setCancelled(true)
                        }
                      : undefined
                  }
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
                  awaitingConfirmation
                    ? 'text-blue-700 dark:text-blue-300'
                    : 'text-muted-foreground'
                )}
              >
                {awaitingConfirmation
                  ? t('craterAgent.confirmationRequired')
                  : t('craterAgent.disclaimer')}
              </p>
            </form>
          </section>
        </div>
      </SheetContent>
    </Sheet>
  )
}

function buildPageContext(
  actionContext: AgentActionContext | undefined,
  runtime: AgentFormRuntime | undefined,
  resourceContext: AgentResourceContext | undefined,
  pathname: string
): AgentPageContext | undefined {
  const currentRuntime =
    runtime && normalizedRoute(runtime.capability.route) === normalizedRoute(pathname)
      ? runtime
      : undefined
  const currentAction =
    actionContext && normalizedRoute(actionContext.route) === normalizedRoute(pathname)
      ? actionContext
      : undefined
  const currentPageResource =
    resourceContext && normalizedRoute(resourceContext.route) === normalizedRoute(pathname)
      ? resourceContext
      : undefined
  const currentActionResource =
    currentAction?.resource &&
    normalizedRoute(currentAction.resource.route) === normalizedRoute(pathname)
      ? currentAction.resource
      : undefined
  const currentResource = currentPageResource ?? currentActionResource
  if (!currentAction && !currentRuntime && !currentResource) return undefined

  const effectiveAction: AgentActionContext = currentAction ?? {
    action: currentResource ? 'diagnose-job' : 'assist-form',
    title: currentResource ? 'Job diagnosis' : currentRuntime!.capability.title,
    prompt: currentResource
      ? 'Diagnose the current Crater job using available read-only evidence.'
      : 'Assist with the currently open Crater form.',
    route: currentResource ? currentResource.route : currentRuntime!.capability.route,
    capabilityId: currentResource ? undefined : currentRuntime!.capability.id,
  }
  const compatibleRuntime =
    currentRuntime &&
    (!effectiveAction.capabilityId || currentRuntime.capability.id === effectiveAction.capabilityId)
      ? currentRuntime
      : undefined
  const currentValues = compatibleRuntime?.snapshot() ?? {}
  return {
    route: effectiveAction.route,
    action: effectiveAction.action,
    title: effectiveAction.title,
    prompt: effectiveAction.prompt,
    form: compatibleRuntime
      ? {
          capabilityId: compatibleRuntime.capability.id,
          instanceId: compatibleRuntime.instanceId,
          schemaVersion: compatibleRuntime.capability.schemaVersion,
          title: compatibleRuntime.capability.title,
          fields: compatibleRuntime.fields,
          currentValues,
          defaultValuePaths: compatibleRuntime.defaultValuePaths?.(currentValues),
          options: compatibleRuntime.options(),
          feedback: compatibleRuntime.feedback?.(),
        }
      : undefined,
    resource:
      effectiveAction.action === 'diagnose-job' && currentResource
        ? {
            kind: currentResource.kind,
            jobName: currentResource.jobName,
            status: currentResource.status,
            jobType: currentResource.jobType,
          }
        : undefined,
  }
}

function normalizedRoute(route: string) {
  return route.length > 1 ? route.replace(/\/+$/, '') : route
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

async function agentFetch(input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
  const response = await apiFetch(input, init).catch((error: unknown) => {
    if (error instanceof HTTPError) return error.response
    throw error
  })
  if (response.ok) return response

  const payload = (await response
    .clone()
    .json()
    .catch(() => null)) as { msg?: string; error?: string; code?: number } | null
  throw new AgentRequestError(
    payload?.msg || payload?.error || `AI service returned status ${response.status}`,
    response.status,
    payload?.code
  )
}

class AgentRequestError extends Error {
  constructor(
    message: string,
    readonly status: number,
    readonly code?: number
  ) {
    super(message)
    this.name = 'AgentRequestError'
  }
}

async function requestConversationTitle(
  identity: AgentIdentity,
  conversationID: string,
  firstMessage: string
) {
  const response = await agentFetch('/api/v1/agent/title', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      [agentIdentityHeader]: identity,
    },
    body: JSON.stringify({ conversationId: conversationID, firstMessage }),
  })
  const payload = (await response.json()) as { data?: { title?: string } }
  return payload.data?.title?.trim() ?? ''
}
