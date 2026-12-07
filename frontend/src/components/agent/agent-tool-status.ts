import type { AgentToolStatus } from '@/services/api/agent'

export function resolveAvailableToolStatus(output: unknown): AgentToolStatus {
  if (output == null) return 'unavailable'
  if (!isRecord(output)) return 'success'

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

  return output.truncated === true ? resolveLegacyTruncationStatus(output) : 'success'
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

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}
