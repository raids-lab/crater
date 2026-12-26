import { useQueryClient } from '@tanstack/react-query'
import { useNavigate, useRouter } from '@tanstack/react-router'
import { useAtomValue, useSetAtom, useStore } from 'jotai'
import { useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { type AgentIdentity, apiSaveAgentToolOutput } from '@/services/api/agent'
import { queryJobCreationRestrictions } from '@/services/query/job'

import { atomAgentActionContext, atomAgentFormRevision, atomAgentFormRuntime } from '@/utils/store'

import {
  type AgentConversationScope,
  type AgentFormPatch,
  type AgentFormRuntime,
  type AgentPageContext,
  sameAgentScope,
} from './agent-context'
import { matchesAgentForm } from './agent-page-context'
import { type AgentToolPart, parsePatches } from './agent-tool-card'
import { isRecord, readAgentSubmission } from './agent-tool-status'
import {
  agentFormCapabilities,
  agentNavigationFormTarget,
  isAgentNavigationBlocked,
  isAgentNavigationDestination,
  isAgentNavigationUnfinished,
  needsAgentFormOptions,
} from './form-capabilities'
import type { AgentChatController } from './use-agent-chat'
import type { AgentConversationController } from './use-agent-conversation'
import { cloneTarget, useAgentJobClone } from './use-agent-job-clone'

type PendingFormAction = {
  messageID: string
  toolCallID: string
  scope?: AgentConversationScope
  automatic: boolean
  startedAt: number
  notified: boolean
}

interface AgentActionsOptions {
  identity: AgentIdentity
  open: boolean
  pathname: string
  formRuntime?: AgentFormRuntime
  conversation: AgentConversationController
  chat: AgentChatController
  currentScope: () => AgentConversationScope | undefined
  pageContext: () => AgentPageContext | undefined
  closePanel: () => void
  sendPrompt: (prompt: string) => void
}

export function useAgentActions({
  identity,
  open,
  pathname,
  formRuntime,
  conversation,
  chat,
  currentScope,
  pageContext,
  closePanel,
  sendPrompt,
}: AgentActionsOptions) {
  const { t } = useTranslation()
  const { messages, busy } = chat
  const account = currentScope()?.account
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const router = useRouter()
  const store = useStore()
  const clearActionContext = useSetAtom(atomAgentActionContext)
  const formRevision = useAtomValue(atomAgentFormRevision)
  const pendingFormActionRef = useRef<PendingFormAction | undefined>(undefined)
  const checkFormActionRef = useRef<() => number | undefined>(() => undefined)
  const readForm = () => store.get(atomAgentFormRuntime)
  const readPathname = () => router.state.location.pathname

  const saveToolOutput = async (
    messageID: string,
    part: AgentToolPart,
    output: Record<string, unknown>
  ) => {
    const activeConversationID = conversation.currentID()
    const response = await apiSaveAgentToolOutput(
      identity,
      activeConversationID,
      {
        messageId: messageID,
        toolCallId: part.toolCallId,
        state: 'output-available',
        output,
        pageContext: pageContext(),
      },
      // Allow the clone operation to receive its durable receipt after a slow commit.
      cloneTarget(part) || 'application' in output ? 30_000 : undefined
    )
    if (!conversation.isCurrent(activeConversationID)) return
    if (typeof response.data === 'object' && response.data.message) {
      const saved = response.data.message
      chat.mergeToolMessage(saved)
      const savedOutput = response.data.output
      return isRecord(savedOutput)
        ? { ...savedOutput, claimed: response.data.claimed === true }
        : undefined
    }
    await chat.addToolOutput({
      tool: part.type.slice('tool-'.length),
      toolCallId: part.toolCallId,
      output,
    })
    return output
  }

  const withToolAction = async <T>(action: () => Promise<T>) => {
    const release = chat.lock()
    if (!release) throw new Error(t('craterAgent.toolFailed'))
    try {
      return await action()
    } finally {
      release()
    }
  }

  const ensureNavigationOrder = (messageID: string, part: AgentToolPart) => {
    const message = messages.find((candidate) => candidate.id === messageID)
    if (isAgentNavigationBlocked(message?.parts ?? [], part.toolCallId)) {
      throw new Error(t('craterAgent.navigationWaiting'))
    }
  }

  const canNavigate = async (messageID: string, part: AgentToolPart, path: string) => {
    ensureNavigationOrder(messageID, part)
    if (path !== agentFormCapabilities.webIDEJob.route) return true
    const scope = currentScope()
    const { disableWebIDE } = await queryClient.fetchQuery({
      ...queryJobCreationRestrictions,
      staleTime: 0,
    })
    if (!scope || !sameAgentScope(scope, currentScope()))
      throw new Error(t('craterAgent.formChanged'))
    if (!disableWebIDE) return true
    await rejectTool(messageID, part)
    toast.error(t('systemConfig.jobCreation.webIDEDisabled'))
    return false
  }

  const queueFormAction = (messageID: string, toolCallID: string) => {
    pendingFormActionRef.current = {
      messageID,
      toolCallID,
      scope: currentScope(),
      automatic: true,
      startedAt: Date.now(),
      notified: false,
    }
    clearActionContext(undefined)
  }

  const jobClone = useAgentJobClone({
    identity,
    messages,
    scope: currentScope,
    form: readForm,
    pathname: readPathname,
    navigate,
    canNavigate,
    save: saveToolOutput,
    runAction: withToolAction,
    synchronize: chat.synchronize,
    queueEdits: queueFormAction,
    sendPrompt: chat.sendPrompt,
    clearPending: (toolCallId) => {
      if (pendingFormActionRef.current?.toolCallID === toolCallId)
        pendingFormActionRef.current.automatic = false
    },
    hidePanel: closePanel,
    track: (jobName) => sendPrompt(t('craterAgent.followUp.jobStatusPrompt', { jobName })),
  })

  const navigateFromTool = async (messageID: string, part: AgentToolPart, path: string) => {
    const target = cloneTarget(part)
    if (target) {
      await jobClone.openForm(messageID, part, target)
      return
    }
    return withToolAction(async () => {
      if (!isAgentNavigationDestination(identity, path)) {
        throw new Error(t('craterAgent.navigationNotAllowed'))
      }
      if (!(await canNavigate(messageID, part, path))) return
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
        queueFormAction(messageID, part.toolCallId)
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
      const runtime = readForm()
      const scope = currentScope()
      const input = part.input
      if (
        !runtime ||
        !scope ||
        runtime.account !== scope.account ||
        !isRecord(input) ||
        input.instanceId !== runtime.instanceId ||
        input.capabilityId !== runtime.capability.id ||
        input.schemaVersion !== runtime.capability.schemaVersion
      )
        throw new Error(t('craterAgent.formChanged'))
      const clone = messages
        .find(({ id }) => id === messageID)
        ?.parts.some(
          (candidate) =>
            'toolCallId' in candidate &&
            candidate.toolCallId === input.sourceToolCallId &&
            cloneTarget(candidate)
        )
      const sameForm = () =>
        readForm()?.instanceId === runtime.instanceId && sameAgentScope(scope, currentScope())
      let consented = false
      try {
        const changedPaths = await runtime.apply(
          patches,
          async (paths) => {
            const saved = await saveToolOutput(messageID, part, {
              status: 'accepted',
              changedPaths: paths,
              application: clone ? 'pending' : undefined,
            })
            consented = saved?.application === 'pending'
            if (saved?.status !== 'accepted' || (clone && !consented) || !sameForm()) {
              throw new Error(t('craterAgent.formChanged'))
            }
          },
          clone ? part.toolCallId : undefined
        )
        if (!changedPaths.length || !sameForm()) throw new Error(t('craterAgent.formChanged'))
        if (clone) {
          const recordApplication = () =>
            saveToolOutput(messageID, part, { status: 'accepted', application: 'applied' })
          let saved
          try {
            saved = await recordApplication()
          } catch (error) {
            if (!sameForm() || !runtime.hasAppliedPatch(part.toolCallId)) throw error
            // Repeating the application receipt never changes the form.
            saved = await recordApplication()
          }
          if (saved?.application !== 'applied') throw new Error(t('craterAgent.formChanged'))
        }
        toast.success(t('craterAgent.formApplied'))
        return changedPaths
      } catch (error) {
        if (consented && sameForm()) {
          if (runtime.hasAppliedPatch(part.toolCallId)) {
            await chat.synchronize(scope.conversationId)
          } else {
            await saveToolOutput(messageID, part, {
              status: 'accepted',
              application: 'failed',
            }).catch(() => {})
          }
        }
        throw error
      }
    })
  }

  const rejectTool = async (messageID: string, part: AgentToolPart) => {
    if (cloneTarget(part) && part.state === 'output-available') {
      return jobClone.cancel(messageID, part)
    }
    await saveToolOutput(
      messageID,
      part,
      isAgentNavigationUnfinished(part) && part.state === 'output-available' && isRecord(part.input)
        ? { status: 'accepted', path: part.input.path, assistanceStatus: 'skipped' }
        : { status: 'rejected' }
    )
    if (pendingFormActionRef.current?.toolCallID === part.toolCallId) {
      pendingFormActionRef.current = undefined
    }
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
    const clone = jobClone.actions(messageID, navigation)
    if (clone) return clone.retryEdits()
    await withToolAction(async () => {
      if (!(await canNavigate(messageID, navigation, path))) return
      const scope = currentScope()
      await navigate({ to: path })
      if (scope && !sameAgentScope(scope, currentScope()))
        throw new Error(t('craterAgent.formChanged'))
      const runtime = readForm()
      if (
        matchesAgentForm(runtime, readPathname(), path, capabilityID) &&
        runtime.account === scope?.account
      ) {
        await runtime.retryOptions?.()
      }
      if (scope && !sameAgentScope(scope, currentScope()))
        throw new Error(t('craterAgent.formChanged'))
      queueFormAction(messageID, source)
    })
  }

  // Candidate queries may finish after the navigation or its initial wait timed out.
  // Resume only this action; never wait for or execute a later navigation card.
  checkFormActionRef.current = (): number | undefined => {
    if (!open || busy || chat.isLocked()) return
    const last = messages.at(-1)
    if (last?.role !== 'assistant' || last.run?.status === 'canceled') return
    if (
      jobClone.advance(last, chat.liveReply === last.id, (patch) =>
        applyFormPatch(
          last.id,
          patch,
          parsePatches(isRecord(patch.input) ? patch.input.patches : undefined)
        )
      )
    )
      return
    const pendingRequest = pendingFormActionRef.current
    const navigation = last.parts.find((part) => {
      if (!('toolCallId' in part) || part.state !== 'output-available') return false
      const target = cloneTarget(part)
      if (
        pendingRequest?.automatic &&
        pendingRequest.messageID === last.id &&
        pendingRequest.toolCallID === part.toolCallId
      )
        return true
      return (!target || target.edit) && isAgentNavigationUnfinished(part)
    }) as AgentToolPart | undefined
    if (!navigation || !isRecord(navigation.input) || !isRecord(navigation.output)) return
    const path = String(navigation.input.path)
    const capabilityID = agentNavigationFormTarget(navigation.input, path)
    if (!capabilityID) return
    let pending = pendingFormActionRef.current
    if (pending?.toolCallID !== navigation.toolCallId || pending.messageID !== last.id) {
      pending = {
        messageID: last.id,
        toolCallID: navigation.toolCallId,
        scope: currentScope(),
        automatic: ['waiting', 'options-error'].includes(
          String(navigation.output.assistanceStatus)
        ),
        startedAt: Date.now(),
        notified: false,
      }
      pendingFormActionRef.current = pending
    }
    if (!pending.automatic || (pending.scope && !sameAgentScope(pending.scope, currentScope())))
      return
    const phase = readAgentSubmission(navigation.output)?.phase
    if (phase && phase !== 'prepared') return
    const runtime = readForm()
    const matches =
      matchesAgentForm(runtime, readPathname(), path, capabilityID) &&
      runtime.account === currentScope()?.account
    const cloneSource = cloneTarget(navigation)?.source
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
      return pending.notified ? undefined : Math.max(1, 8_001 - (Date.now() - pending.startedAt))
    }
    if (chat.continueForm(navigation.toolCallId)) pending.automatic = false
  }

  useEffect(() => {
    const delay = checkFormActionRef.current()
    if (delay === undefined) return
    const timer = window.setTimeout(() => checkFormActionRef.current(), delay)
    return () => window.clearTimeout(timer)
  }, [open, busy, messages, formRuntime, formRevision, pathname, account])

  return {
    navigateFromTool,
    navigateToJobDetailFromTool,
    applyFormPatch,
    rejectTool: (messageID: string, part: AgentToolPart) =>
      withToolAction(() => rejectTool(messageID, part)),
    continueFormAction,
    cloneActions: jobClone.actions,
    reset: () => {
      pendingFormActionRef.current = undefined
      jobClone.clear()
    },
  }
}

export type AgentActionsController = ReturnType<typeof useAgentActions>
