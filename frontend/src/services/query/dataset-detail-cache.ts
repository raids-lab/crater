import type { QueryClient } from '@tanstack/react-query'
import { HTTPError } from 'ky'

import {
  ERROR_INVALID_REQUEST,
  FORBIDDEN_ERROR_GROUP,
  NOT_FOUND_ERROR_GROUP,
  OK,
} from '../error_code.ts'

export const datasetDetailKey = (id: number) => ['data', 'detail', id] as const

type DatasetDetailResponse<T> = { code: number; msg: string; data: T[] }

function isUnavailableStatus(status: number) {
  return status === FORBIDDEN_ERROR_GROUP || status === NOT_FOUND_ERROR_GROUP
}

function isUnavailableCode(code?: number, message?: string) {
  return (
    (code !== undefined && isUnavailableStatus(Math.floor(code / 100))) ||
    // v1.4.5 returned this legacy error for a missing or inaccessible dataset.
    (code === ERROR_INVALID_REQUEST && message === 'this dataset not exist')
  )
}

export async function readDatasetDetail<T>(request: () => Promise<DatasetDetailResponse<T>>) {
  try {
    const response = await request()
    if (response.code === OK) return { data: response.data }
    if (!isUnavailableCode(response.code, response.msg)) throw new Error(response.msg)
  } catch (error) {
    if (!(error instanceof HTTPError)) throw error
    const { data } = error as HTTPError & { data?: { code?: number; msg?: string } }
    if (!isUnavailableStatus(error.response.status) && !isUnavailableCode(data?.code, data?.msg)) {
      throw error
    }
  }
  // A completed denial replaces any cached detail, even if a later refresh fails.
  return { data: [] as T[] }
}

export function shouldRetryDatasetDetail(failureCount: number, error: unknown) {
  if (error instanceof HTTPError && error.response.status === 400) {
    return false
  }
  if (error instanceof Error && error.name === 'AbortError') {
    return false
  }
  return failureCount < 3
}

export function invalidateDatasetDetails(queryClient: QueryClient, id: number) {
  const queryKey = datasetDetailKey(id)
  // Invalidation alone leaves initial and inactive reads running. Cancel their signals
  // and start the replacement in the same turn so an open editor can join it.
  void queryClient.cancelQueries({ queryKey })
  return queryClient.invalidateQueries({ queryKey })
}
