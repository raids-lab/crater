/**
 * Copyright 2026 The Crater Project Team, RAIDS-Lab
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
import type { useNavigate } from '@tanstack/react-router'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { getNewJobLink } from '@/components/job/new-job-button'

import type { AgentChatMessage, AgentIdentity } from '@/services/api/agent'
import { JobType, apiJobGetDetail } from '@/services/api/vcjob'

import { type AgentConversationScope, type AgentFormRuntime, sameAgentScope } from './agent-context'
import type { PreparedAgentSubmission } from './agent-form-submission'
import { agentMessageText } from './agent-message-content'
import { matchesAgentForm } from './agent-page-context'
import type { AgentToolPart } from './agent-tool-card'
import { readAgentSubmission } from './agent-tool-status'
import { agentNavigationFormTarget } from './form-capabilities'

export function cloneTarget(part: AgentToolPart) {
  if (part.type !== 'tool-navigate_to_page' || !part.input || typeof part.input !== 'object') return
  const { cloneJobName, cloneEdit, path } = part.input as {
    cloneJobName?: unknown
    cloneEdit?: unknown
    path?: unknown
  }
  if (typeof cloneJobName !== 'string' || typeof path !== 'string') return
  const capabilityId = agentNavigationFormTarget(part.input, path)
  if (capabilityId) return { source: cloneJobName, path, capabilityId, edit: cloneEdit === true }
}

type CloneTarget = NonNullable<ReturnType<typeof cloneTarget>>
type CloneReadiness = 'open' | 'loading' | 'load-error' | 'waiting-edit' | 'ready'

export interface AgentCloneCardActions {
  readiness: CloneReadiness
  draft?: PreparedAgentSubmission & { account: string; jobType: string }
  prepare: (keepCurrent?: boolean) => Promise<void>
  retryEdits: () => Promise<void>
  submit: () => Promise<void>
  edit: () => Promise<void>
  reconcile: () => Promise<void>
  view: (jobName: string) => void
  track: (jobName: string) => void
}

interface CloneDraft extends NonNullable<AgentCloneCardActions['draft']> {
  conversationId: string
  messageId: string
  toolCallId: string
  instanceId: string
  userId: number
}

interface CloneOptions {
  identity: AgentIdentity
  messages: AgentChatMessage[]
  scope: () => AgentConversationScope | undefined
  form: () => AgentFormRuntime | undefined
  pathname: () => string
  navigate: ReturnType<typeof useNavigate>
  canNavigate: (messageId: string, part: AgentToolPart, path: string) => Promise<boolean>
  save: (
    messageId: string,
    part: AgentToolPart,
    output: Record<string, unknown>
  ) => Promise<Record<string, unknown> | undefined>
  runAction: <T>(action: () => Promise<T>) => Promise<T>
  synchronize: (conversationId: string) => Promise<AgentChatMessage[] | undefined>
  queueEdits: (messageId: string, toolCallId: string) => void
  sendPrompt: (prompt: string) => boolean
  clearPending: (toolCallId: string) => void
  hidePanel: () => void
  track: (jobName: string) => void
}

export function relatedClonePatch(parts: AgentChatMessage['parts'], navigationId: string) {
  return [...parts]
    .reverse()
    .find(
      (part) =>
        part.type === 'tool-propose_form_patch' &&
        'input' in part &&
        part.input &&
        typeof part.input === 'object' &&
        'sourceToolCallId' in part.input &&
        part.input.sourceToolCallId === navigationId
    ) as AgentToolPart | undefined
}

function patchInstance(patch?: AgentToolPart) {
  const input = patch?.input
  return input && typeof input === 'object' && 'instanceId' in input ? input.instanceId : undefined
}

export function useAgentJobClone(options: CloneOptions) {
  const { t } = useTranslation()
  const [draft, setDraft] = useState<CloneDraft>()
  const autoAttempts = useRef(new Set<string>())
  const stale = () => new Error(t('craterAgent.formChanged'))

  function matchingForm(target: CloneTarget) {
    const runtime = options.form()
    if (
      !matchesAgentForm(runtime, options.pathname(), target.path, target.capabilityId) ||
      !runtime?.submission ||
      runtime.submission.sourceJob !== target.source ||
      runtime.account !== options.scope()?.account
    )
      return
    return { runtime, submission: runtime.submission }
  }

  function currentPatch(messageId: string, part: AgentToolPart, runtime: AgentFormRuntime) {
    const message = options.messages.find(({ id }) => id === messageId)
    const patch = relatedClonePatch(message?.parts ?? [], part.toolCallId)
    return patchInstance(patch) === runtime.instanceId ? patch : undefined
  }

  function appliedPatch(messageId: string, part: AgentToolPart, runtime: AgentFormRuntime) {
    const patch = currentPatch(messageId, part, runtime)
    const output = patch?.output
    return patch &&
      output &&
      typeof output === 'object' &&
      'application' in output &&
      output.application === 'applied' &&
      runtime.hasAppliedPatch(patch.toolCallId)
      ? patch.toolCallId
      : undefined
  }

  async function savedCloneOutput(
    scope: AgentConversationScope,
    messageId: string,
    part: AgentToolPart
  ) {
    const messages = await options.synchronize(scope.conversationId).catch(() => undefined)
    const stored = messages
      ?.find(({ id }) => id === messageId)
      ?.parts.find(
        (candidate) => 'toolCallId' in candidate && candidate.toolCallId === part.toolCallId
      )
    const output = stored && 'output' in stored ? stored.output : undefined
    return output && typeof output === 'object' ? (output as Record<string, unknown>) : undefined
  }

  async function openForm(
    messageId: string,
    part: AgentToolPart,
    target: CloneTarget,
    edit = target.edit
  ) {
    return options.runAction(async () => {
      const scope = options.scope()
      if (
        !scope ||
        options.identity !== 'user' ||
        target.source.length > 253 ||
        !/^[a-z0-9](?:[-a-z0-9.]*[a-z0-9])?$/.test(target.source)
      ) {
        throw new Error(t('craterAgent.navigationNotAllowed'))
      }
      if (!(await options.canNavigate(messageId, part, target.path))) return false
      const { data: job } = await apiJobGetDetail(target.source)
      const destination = getNewJobLink(job.jobType)
      if (
        job.jobName !== target.source ||
        destination.to !== target.path ||
        ![
          JobType.Custom,
          JobType.Jupyter,
          JobType.WebIDE,
          JobType.Pytorch,
          JobType.Tensorflow,
        ].includes(job.jobType) ||
        !sameAgentScope(scope, options.scope())
      ) {
        throw stale()
      }
      if (part.state === 'input-available') {
        const saved = await options
          .save(messageId, part, {
            status: 'accepted',
            path: target.path,
            capabilityId: target.capabilityId,
            assistanceStatus: 'waiting',
          })
          .catch(() => savedCloneOutput(scope, messageId, part))
        if (saved?.status !== 'accepted' || !sameAgentScope(scope, options.scope())) throw stale()
      }
      await options.navigate({ ...destination, search: { fromJob: target.source } })
      if (!sameAgentScope(scope, options.scope())) return false
      if (edit) options.queueEdits(messageId, part.toolCallId)
      return true
    })
  }

  async function prepare(
    messageId: string,
    part: AgentToolPart,
    target: CloneTarget,
    keepCurrent: boolean
  ) {
    return options.runAction(async () => {
      const scope = options.scope()
      const form = matchingForm(target)
      if (!scope || !form || form.submission.loadStatus() !== 'ready') throw stale()
      const { runtime, submission } = form
      const patchToolCallId =
        target.edit && !keepCurrent ? appliedPatch(messageId, part, runtime) : undefined
      if (target.edit && !keepCurrent && !patchToolCallId) {
        throw new Error(t('craterAgent.clone.waitingEdit'))
      }
      const previousRevision = readAgentSubmission(part.output)?.revision
      const plan = await submission.prepare()
      if (!plan) throw new Error(t('craterAgent.clone.validation'))
      if (
        !sameAgentScope(scope, options.scope()) ||
        matchingForm(target)?.runtime !== runtime ||
        !submission.matches(plan.revision) ||
        (patchToolCallId && !runtime.hasAppliedPatch(patchToolCallId))
      ) {
        throw stale()
      }
      const saved = await options.save(messageId, part, {
        status: 'accepted',
        submission: {
          phase: 'prepared',
          revision: plan.revision,
          previousRevision,
          patchToolCallId,
          keepCurrent,
          instanceId: runtime.instanceId,
          schemaVersion: runtime.capability.schemaVersion,
        },
      })
      if (readAgentSubmission(saved)?.revision !== plan.revision) throw stale()
      options.clearPending(part.toolCallId)
      setDraft({
        ...plan,
        ...scope,
        messageId,
        toolCallId: part.toolCallId,
        instanceId: runtime.instanceId,
        jobType: runtime.capability.title,
      })
    })
  }

  async function confirm(
    messageId: string,
    part: AgentToolPart,
    target: CloneTarget,
    plan: CloneDraft
  ) {
    return options.runAction(async () => {
      const form = matchingForm(target)
      if (!form || form.runtime.instanceId !== plan.instanceId) throw stale()
      const { runtime, submission } = form
      const check = () => {
        if (
          !sameAgentScope(plan, options.scope()) ||
          matchingForm(target)?.runtime !== runtime ||
          !submission.matches(plan.revision)
        )
          throw stale()
      }
      let confirmationRequested = false
      try {
        check()
        await submission.submit(
          plan.revision,
          async (requestDigest) => {
            check()
            confirmationRequested = true
            let receipt
            try {
              const saved = await options.save(messageId, part, {
                status: 'accepted',
                submission: {
                  phase: 'confirmed',
                  revision: plan.revision,
                  instanceId: runtime.instanceId,
                  schemaVersion: runtime.capability.schemaVersion,
                  requestDigest,
                },
              })
              if (saved?.claimed !== true) throw stale()
              receipt = readAgentSubmission(saved)
            } catch {
              check()
              receipt = readAgentSubmission(await savedCloneOutput(plan, messageId, part))
            }
            // At this point no create request has been sent. A reread can
            // recover a lost consent response for this still-current form.
            if (receipt?.phase !== 'confirmed' || receipt.revision !== plan.revision) {
              throw new Error(t('craterAgent.clone.confirmationUnverified'))
            }
            check()
            return {
              conversationId: plan.conversationId,
              messageId,
              toolCallId: part.toolCallId,
              revision: plan.revision,
            }
          },
          stale
        )
        if (!confirmationRequested) throw new Error(t('craterAgent.clone.validation'))
      } finally {
        setDraft(undefined)
        if (confirmationRequested && sameAgentScope(plan, options.scope()))
          await options.synchronize(plan.conversationId).catch(() => undefined)
      }
    })
  }

  function actions(messageId: string, part: AgentToolPart): AgentCloneCardActions | undefined {
    const target = cloneTarget(part)
    if (!target || options.identity !== 'user') return
    const form = matchingForm(target)
    const status = form?.submission.loadStatus()
    const readiness = !form
      ? 'open'
      : status === 'error'
        ? 'load-error'
        : status === 'loading'
          ? 'loading'
          : target.edit && !appliedPatch(messageId, part, form.runtime)
            ? 'waiting-edit'
            : 'ready'
    const current =
      draft?.messageId === messageId &&
      draft.toolCallId === part.toolCallId &&
      sameAgentScope(draft, options.scope()) &&
      form?.runtime.instanceId === draft.instanceId &&
      form.submission.matches(draft.revision)
        ? draft
        : undefined
    return {
      readiness,
      draft: current,
      prepare: async (keepCurrent = false) => {
        if (!form) {
          await openForm(messageId, part, target)
          return
        }
        if (status === 'error') {
          form.submission.retryLoad()
          return
        }
        return prepare(messageId, part, target, keepCurrent)
      },
      retryEdits: async () => {
        const isLatest = options.messages.at(-1)?.id === messageId
        const scope = options.scope()
        if (!scope) throw stale()
        if (form) {
          await options.runAction(async () => {
            await form.runtime.retryOptions?.()
            if (
              !sameAgentScope(scope, options.scope()) ||
              matchingForm(target)?.runtime !== form.runtime
            ) {
              throw stale()
            }
            if (isLatest) options.queueEdits(messageId, part.toolCallId)
          })
        } else if (!(await openForm(messageId, part, target, isLatest && target.edit))) return
        if (isLatest) return

        // Only the latest assistant message can continue a tool action.
        // Start a new turn after the form action releases the chat lock.
        if (!sameAgentScope(scope, options.scope())) throw stale()
        const index = options.messages.findIndex(({ id }) => id === messageId)
        if (index < 0) throw stale()
        const original = options.messages
          .slice(0, index)
          .reverse()
          .find(({ role }) => role === 'user')
        const request = original && agentMessageText(original).trim()
        if (!request) throw stale()
        const prompt = t('craterAgent.clone.regeneratePrompt', { jobName: target.source, request })
        if (!options.sendPrompt(prompt)) throw new Error(t('craterAgent.toolFailed'))
      },
      submit: () => (current ? confirm(messageId, part, target, current) : Promise.reject(stale())),
      edit: async () => {
        if (!form && !(await openForm(messageId, part, target, false))) return
        options.hidePanel()
      },
      reconcile: () =>
        options.runAction(async () => {
          const revision = readAgentSubmission(part.output)?.revision
          if (!revision) return
          const saved = await options.save(messageId, part, {
            status: 'accepted',
            submission: { phase: 'reconcile', revision },
          })
          const phase = readAgentSubmission(saved)?.phase
          if (phase === 'unknown') toast.info(t('craterAgent.clone.unknown'))
        }),
      view: (name) => {
        void options.navigate({ to: '/portal/jobs/detail/$name', params: { name } })
      },
      track: options.track,
    }
  }

  async function cancel(messageId: string, part: AgentToolPart) {
    const saved = await options.save(messageId, part, {
      status: 'accepted',
      submission: { phase: 'canceled', revision: readAgentSubmission(part.output)?.revision },
    })
    if (readAgentSubmission(saved)?.phase !== 'canceled') throw stale()
    options.clearPending(part.toolCallId)
    setDraft(undefined)
  }

  function advance(
    message: AgentChatMessage,
    live: boolean,
    apply: (patch: AgentToolPart) => Promise<unknown>
  ) {
    if (options.identity !== 'user') return false
    const part = message.parts.find((part) => 'toolCallId' in part && cloneTarget(part)) as
      | AgentToolPart
      | undefined
    const target = part && cloneTarget(part)
    if (!part || !target || readAgentSubmission(part.output)) return false
    const runOnce = (stage: string, act: () => Promise<unknown>) => {
      const key = `${message.id}:${part.toolCallId}:${stage}`
      if (autoAttempts.current.has(key)) return false
      autoAttempts.current.add(key)
      void act().catch((error: Error) => toast.error(error.message))
      return true
    }
    if (part.state === 'input-available' && live) {
      return runOnce('open', () => openForm(message.id, part, target))
    }
    const form = matchingForm(target)
    const output = part.output
    if (
      part.state !== 'output-available' ||
      !output ||
      typeof output !== 'object' ||
      !('status' in output) ||
      output.status !== 'accepted' ||
      form?.submission.loadStatus() !== 'ready'
    )
      return false
    if (!target.edit || appliedPatch(message.id, part, form.runtime)) {
      return runOnce(`prepare:${form.runtime.instanceId}`, () =>
        prepare(message.id, part, target, false)
      )
    }
    const patch = currentPatch(message.id, part, form.runtime)
    if (patch?.state === 'input-available') return runOnce(patch.toolCallId, () => apply(patch))
    return false
  }

  return {
    actions,
    openForm,
    cancel,
    advance,
    clear: () => {
      setDraft(undefined)
      autoAttempts.current.clear()
    },
  }
}
