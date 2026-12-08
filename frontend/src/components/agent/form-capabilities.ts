import type { AgentFormCapability } from '@/components/agent/agent-context'

import type { AgentChatMessage, AgentIdentity } from '@/services/api/agent'

import {
  agentSubmissionState,
  isAgentConfirmationTool,
  isRecord,
  readAgentSubmission,
} from './agent-tool-status'
import catalog from './form-capabilities.json'

export const agentFormCapabilities = Object.fromEntries(
  Object.entries(catalog.forms).map(([key, form]) => [key, { ...form, schemaVersion: 1 }])
) as Record<keyof typeof catalog.forms, AgentFormCapability & { inPlaceOnly?: boolean }>

const navigationForms = Object.values(agentFormCapabilities).filter((form) => !form.inPlaceOnly)

export function isAgentFormDestination(path: string): boolean {
  return navigationForms.some((capability) => capability.route === path)
}

export function needsAgentFormOptions(input: unknown, path: string): boolean {
  return (
    isAgentFormDestination(path) &&
    typeof input === 'object' &&
    input !== null &&
    !Array.isArray(input) &&
    'assistForm' in input &&
    input.assistForm === true
  )
}

export function agentNavigationFormTarget(input: unknown, path: string): string | undefined {
  if (!needsAgentFormOptions(input, path)) return undefined
  const candidates = navigationForms.filter((capability) => capability.route === path)
  const requested = (input as { capabilityId?: unknown }).capabilityId
  if (typeof requested === 'string')
    return candidates.find((candidate) => candidate.id === requested)?.id
  return candidates.length === 1 ? candidates[0]?.id : undefined
}

export function isAgentNavigationBlocked(
  parts: readonly {
    type: string
    toolCallId?: string
    state?: string
    input?: unknown
    output?: unknown
  }[],
  toolCallID: string
): boolean {
  const index = parts.findIndex((part) => part.toolCallId === toolCallID)
  if (index < 0) return true
  if (!isNavigationPart(parts[index]?.type)) return false
  return parts.slice(0, index).some(isAgentNavigationUnfinished)
}

export function isAgentNavigationUnfinished(part: {
  type?: string
  state?: string
  input?: unknown
  output?: unknown
}) {
  if (!isNavigationPart(part.type)) return false
  if (part.state === 'input-available') return true
  if (part.state !== 'output-available') return false
  const submission = agentSubmissionState(readAgentSubmission(part.output)?.phase)
  if (submission) return submission.needsDecision === true
  const input = part.input as { assistForm?: boolean; path?: string } | undefined
  const output = part.output as { status?: string; assistanceStatus?: string } | undefined
  return (
    needsAgentFormOptions(input, input?.path ?? '') &&
    output?.status === 'accepted' &&
    output.assistanceStatus !== 'completed' &&
    output.assistanceStatus !== 'skipped'
  )
}

export function isAgentCloneNavigation(part: { type: string; input?: unknown }) {
  return (
    part.type === 'tool-navigate_to_page' &&
    isRecord(part.input) &&
    typeof part.input.cloneJobName === 'string'
  )
}

export function agentMessageNeedsConfirmation(message: AgentChatMessage) {
  if (message.run?.status === 'canceled') return false
  // Clone consent is bound to its own form and account. It can stay in history
  // while the user sends a new turn or works in another account.
  return message.parts.some((part) => {
    if (!('state' in part) || !isAgentConfirmationTool(part.type)) return false
    if (isAgentCloneNavigation(part)) return false
    if (part.type === 'tool-propose_form_patch' && isRecord(part.input)) {
      const source = part.input.sourceToolCallId
      if (
        typeof source === 'string' &&
        message.parts.some(
          (candidate) =>
            'toolCallId' in candidate &&
            candidate.toolCallId === source &&
            isAgentCloneNavigation(candidate)
        )
      )
        return false
    }
    return part.state === 'input-available' || isAgentNavigationUnfinished(part)
  })
}

function isNavigationPart(type: string | undefined) {
  return type === 'tool-navigate_to_page' || type === 'tool-navigate_to_job_detail'
}

export const agentUserNavigationDestinations = [
  ...new Set([...catalog.navigation.user, ...navigationForms.map((form) => form.route)]),
]

export const agentAdminNavigationDestinations = catalog.navigation.admin

export function isAgentNavigationDestination(identity: AgentIdentity, path: string): boolean {
  const destinations =
    identity === 'admin' ? agentAdminNavigationDestinations : agentUserNavigationDestinations
  return destinations.includes(path)
}
