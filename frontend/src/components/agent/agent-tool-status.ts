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
import type { AgentToolStatus } from '@/services/api/agent'

export function isAgentConfirmationTool(type: string) {
  return (
    type === 'tool-navigate_to_page' ||
    type === 'tool-navigate_to_job_detail' ||
    type === 'tool-propose_form_patch'
  )
}

export type AgentSubmissionPhase =
  | 'prepared'
  | 'confirmed'
  | 'submitting'
  | 'submitted'
  | 'failed'
  | 'unknown'
  | 'canceled'

export interface AgentSubmissionRecord {
  phase: AgentSubmissionPhase
  revision?: string
  instanceId?: string
  schemaVersion?: number
  jobName?: string
  errorCode?: string
}

const submissionStates: Record<
  AgentSubmissionPhase,
  {
    status: AgentToolStatus
    needsDecision?: boolean
    canReconcile?: boolean
  }
> = {
  prepared: { status: 'awaitingConfirmation', needsDecision: true },
  confirmed: { status: 'waiting', needsDecision: true },
  submitting: { status: 'waiting', canReconcile: true },
  submitted: { status: 'success' },
  failed: { status: 'error' },
  unknown: { status: 'unavailable', canReconcile: true },
  canceled: { status: 'canceled' },
}

export function agentSubmissionState(phase?: AgentSubmissionPhase) {
  return phase ? submissionStates[phase] : undefined
}

export function readAgentSubmission(output: unknown): AgentSubmissionRecord | undefined {
  if (!output || typeof output !== 'object' || !('submission' in output)) return
  const record = output.submission
  if (
    !record ||
    typeof record !== 'object' ||
    !('phase' in record) ||
    typeof record.phase !== 'string' ||
    !Object.prototype.hasOwnProperty.call(submissionStates, record.phase)
  )
    return
  return record as AgentSubmissionRecord
}

export function resolveToolStatus(
  state: string,
  output: unknown,
  actionError?: string
): AgentToolStatus {
  if (actionError || state === 'output-error') return 'error'
  if (state === 'output-denied') return 'canceled'
  if (state === 'output-available' && isRecord(output)) {
    const actionStatus = resolveActionStatus(output)
    if (actionStatus) return actionStatus
    const assistanceStatus = output.assistanceStatus
    if (assistanceStatus === 'failed' || assistanceStatus === 'options-error') return 'error'
    if (assistanceStatus === 'canceled') return 'canceled'
    if (['waiting', 'running', 'proposed'].includes(String(assistanceStatus))) return 'waiting'
  }
  return state === 'output-available' ? resolveAvailableToolStatus(output) : 'waiting'
}

export function resolveToolGroupStatus(statuses: readonly AgentToolStatus[]): AgentToolStatus {
  if (statuses.includes('waiting')) return 'waiting'
  if (
    statuses.includes('partial') ||
    (statuses.includes('success') &&
      statuses.some((status) => ['error', 'unavailable', 'skipped', 'unknown'].includes(status)))
  ) {
    return 'partial'
  }
  for (const status of ['error', 'unavailable', 'unknown', 'skipped', 'canceled'] as const) {
    if (statuses.includes(status)) return status
  }
  return 'success'
}

export function resolveAvailableToolStatus(output: unknown): AgentToolStatus {
  if (output == null) return 'unavailable'
  if (!isRecord(output)) return 'success'

  const actionStatus = resolveActionStatus(output)
  if (actionStatus) return actionStatus
  if (output.status === 'error') return 'error'
  if (output.status === 'partial-error') {
    const succeeded = output.succeeded
    return typeof succeeded === 'number' && Number.isInteger(succeeded) && succeeded > 0
      ? 'partial'
      : 'error'
  }
  if (output.status === 'superseded') return 'superseded'
  if (output.status === 'rejected') return 'canceled'

  const { executionStatus, dataAvailability } = output
  if (executionStatus === 'failed') return 'error'
  if (executionStatus === 'skipped') return 'skipped'
  if (executionStatus && executionStatus !== 'executed' && executionStatus !== 'reused') {
    return 'unknown'
  }
  if (dataAvailability === 'complete') return 'success'
  if (dataAvailability === 'partial' || dataAvailability === 'unavailable') {
    return dataAvailability
  }
  if (executionStatus || dataAvailability) return 'unknown'

  if (output.status === 'partial' || output.status === 'unavailable') return output.status
  return output.truncated === true ? resolveLegacyTruncationStatus(output) : 'success'
}

function resolveActionStatus(output: Record<string, unknown>): AgentToolStatus | undefined {
  const submission = agentSubmissionState(readAgentSubmission(output)?.phase)
  if (submission) return submission.status
  switch (output.application) {
    case 'pending':
      return 'waiting'
    case 'applied':
      return 'success'
    case 'failed':
      return 'error'
    case 'canceled':
      return 'canceled'
  }
}

type TruncationStatus = 'partial' | 'unavailable' | 'unknown'

// Keep in sync with auditLegacyTruncationStatus through the shared fixtures.
function resolveLegacyTruncationStatus(output: Record<string, unknown>): TruncationStatus {
  let status: TruncationStatus = 'unavailable'
  for (const [name, value] of Object.entries(output)) {
    let fieldStatus: TruncationStatus
    switch (name) {
      case 'truncated':
      case 'notice':
      case 'total':
      case 'omitted':
      case 'observedAt':
      case 'status':
      case 'requested':
      case 'succeeded':
      case 'failed':
        continue
      case 'items':
      case 'findings':
      case 'warnings':
      case 'events':
      case 'terminations':
        fieldStatus = Array.isArray(value) ? retainedStatus(value.length) : 'unknown'
        break
      case 'job':
        fieldStatus = isRecord(value) ? retainedStatus(Object.keys(value).length) : 'unknown'
        break
      case 'results':
        fieldStatus = resolveRetainedBatchStatus(value)
        break
      default:
        fieldStatus = 'unknown'
    }
    if (fieldStatus === 'partial') return 'partial'
    if (fieldStatus === 'unknown') status = 'unknown'
  }
  return status
}

function resolveRetainedBatchStatus(value: unknown): TruncationStatus {
  if (!Array.isArray(value)) return 'unknown'
  let status: TruncationStatus = 'unavailable'
  for (const result of value) {
    if (!isRecord(result)) {
      status = 'unknown'
      continue
    }
    if (result.data == null) continue
    if (!isRecord(result.data)) {
      status = 'unknown'
    } else if (Object.keys(result.data).length > 0) {
      return 'partial'
    }
  }
  return status
}

function retainedStatus(count: number): TruncationStatus {
  return count > 0 ? 'partial' : 'unavailable'
}

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}
