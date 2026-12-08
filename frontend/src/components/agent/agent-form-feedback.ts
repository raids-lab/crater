import type { AgentFormFeedback } from '@/components/agent/agent-context'

import { ERROR_JOB_ADMISSION_FAILED, ERROR_USER_BANNED } from '@/services/error_code'
import type { IErrorResponse } from '@/services/types'

import { isJobCreateBillingBlocked } from '@/hooks/use-job-create-billing-block'

export interface AgentSubmissionState {
  status: 'idle' | 'pending' | 'error' | 'success'
  error: unknown
}

function firstFieldErrorType(error: unknown): string | undefined {
  if (!error || typeof error !== 'object') return undefined
  if ('type' in error && typeof error.type === 'string') return error.type
  for (const child of Object.values(error)) {
    const type = firstFieldErrorType(child)
    if (type) return type
  }
}

const standardFieldCodes: Record<string, string> = {
  required: 'required',
  too_small: 'below_minimum',
  too_big: 'above_maximum',
  invalid_type: 'invalid_type',
  invalid_format: 'invalid_format',
  invalid_string: 'invalid_format',
  invalid_value: 'invalid_option',
  invalid_enum_value: 'invalid_option',
}

export function getAgentFieldErrorCode(path: string, error: unknown): string | undefined {
  const type = firstFieldErrorType(error)
  if (!type) return undefined
  if (type === 'custom') {
    if (path === 'tensorboardLogDir') return 'absolute_path'
    if (path === 'nodeSelector.nodes') return 'node_required'
  }
  return Object.prototype.hasOwnProperty.call(standardFieldCodes, type)
    ? standardFieldCodes[type]
    : 'invalid_field'
}

export function getAgentSubmissionFeedback(
  state?: AgentSubmissionState
): AgentFormFeedback['submission'] {
  switch (state?.status) {
    case 'pending':
      return { status: 'pending' }
    case 'success':
      return { status: 'succeeded' }
    case 'error': {
      const error = state.error as { data?: IErrorResponse; httpStatus?: number } | null
      const backendCode = error?.data?.code
      let code = 'request_failed'
      if (isJobCreateBillingBlocked(state.error)) code = 'billing_blocked'
      else if (backendCode === ERROR_JOB_ADMISSION_FAILED) code = 'admission_failed'
      else if (backendCode === ERROR_USER_BANNED || error?.httpStatus === 403) {
        code = 'permission_denied'
      } else if (error?.httpStatus === 400) code = 'invalid_request'
      return {
        status: 'failed',
        code,
        backendCode:
          backendCode !== undefined &&
          Number.isSafeInteger(backendCode) &&
          backendCode > 0 &&
          backendCode <= 999_999
            ? backendCode
            : undefined,
      }
    }
    default:
      return undefined
  }
}
