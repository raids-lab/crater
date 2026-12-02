import type { QueryClient } from '@tanstack/react-query'
import { HTTPError } from 'ky'

export const datasetDetailKey = (id: number) => ['data', 'detail', id] as const

export function shouldRetryDatasetDetail(failureCount: number, error: unknown) {
  if (error instanceof HTTPError && [400, 403, 404].includes(error.response.status)) {
    return false
  }
  return failureCount < 3
}

export function invalidateDatasetDetails(queryClient: QueryClient, id: number) {
  const queryKey = datasetDetailKey(id)
  const inFlight = queryClient.getQueryCache().findAll({
    queryKey,
    type: 'inactive',
    fetchStatus: 'fetching',
  })

  // A pre-save read can finish after navigation and mark its old result fresh again.
  // Let its loader finish, then refresh that view if it has since been opened.
  return Promise.all([
    queryClient.invalidateQueries({ queryKey }),
    ...inFlight.map((query) =>
      query.promise?.then(
        () => queryClient.invalidateQueries({ queryKey: query.queryKey, exact: true }),
        () => undefined
      )
    ),
  ])
}
