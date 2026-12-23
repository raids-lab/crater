// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { HTTPError } from 'ky'

import type { PodDiagnostic, PodIdentity } from '@/services/api/tool'
import { getApiErrorData } from '@/services/client'

export interface PodTarget extends PodIdentity {
  name: string
}

export function getHttpStatus(error: unknown) {
  if (
    error &&
    typeof error === 'object' &&
    'httpStatus' in error &&
    typeof error.httpStatus === 'number'
  )
    return error.httpStatus
  return error instanceof HTTPError ? error.response.status : undefined
}

export function podFailure(error: unknown) {
  if (error && typeof error === 'object' && 'name' in error && error.name === 'AbortError')
    return 'aborted'
  const status = getHttpStatus(error)
  const code = getApiErrorData(error)?.code
  if (status === 401 || status === 403) return 'denied'
  if (status === 404) return code === 40403 ? 'notFound' : 'unavailable'
  if (status === 400 && code === 40004) return 'invalid'
  if (status === 409 && code === 40902) return 'identityMismatch'
  if (status === 409 && code === 40910) return 'adopting'
  if (status === 429 && code === 42901) {
    const data: unknown = getApiErrorData(error)?.data
    if (data && typeof data === 'object' && !Array.isArray(data) && 'reason' in data) {
      if (data.reason === 'PDB_BLOCKED') return 'pdbBlocked'
      if (data.reason === 'API_THROTTLED') return 'throttled'
    }
  }
  if (!status || status >= 500) return 'unconfirmed'
  return 'failed'
}

type PodFailure = ReturnType<typeof podFailure>
export interface DescribeState {
  snapshot?: PodDiagnostic
  failure?: PodFailure
  stopped: boolean
  failures: number
  delay: number
}

export const initialDescribe: DescribeState = { stopped: false, failures: 0, delay: 3000 }

export function nextDescribe(
  previous: DescribeState,
  result: PodDiagnostic | PodFailure
): DescribeState {
  if (typeof result !== 'string') return { ...initialDescribe, snapshot: result }
  if (result === 'aborted') return previous
  const stopped = ['denied', 'notFound', 'unavailable', 'invalid', 'identityMismatch'].includes(
    result
  )
  const base = [3000, 6000, 12000, 30000][Math.min(previous.failures, 3)]
  return {
    snapshot: result === 'denied' || result === 'identityMismatch' ? undefined : previous.snapshot,
    failure: result,
    stopped,
    failures: previous.failures + 1,
    delay: Math.round(base * (0.85 + Math.random() * 0.3)),
  }
}

export function canPublish(
  signal: AbortSignal,
  generation: number,
  current: number,
  isCurrentScope: () => boolean
) {
  return !signal.aborted && generation === current && isCurrentScope()
}
