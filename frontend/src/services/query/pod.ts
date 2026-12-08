// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { HTTPError, TimeoutError } from 'ky'

// A 404 can be temporary while the workload is still creating its Pods.
export function canRetryPodRead(error: unknown) {
  if (error instanceof HTTPError) {
    const { status } = error.response
    return status === 404 || status === 408 || status === 429 || status >= 500
  }
  return error instanceof TypeError || error instanceof TimeoutError
}
