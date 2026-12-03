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
  // Invalidation leaves inactive reads and active initial loads running.
  // Let their loaders finish, then invalidate again so their old results do not stay fresh.
  const invalidateAfterRead = queryClient
    .getQueryCache()
    .findAll({
      queryKey,
      fetchStatus: 'fetching',
      predicate: (query) => !query.isActive() || query.state.data === undefined,
    })
    .map((query) =>
      query.promise?.then(
        () =>
          queryClient.invalidateQueries(
            { queryKey: query.queryKey, exact: true },
            { cancelRefetch: false }
          ),
        () => undefined
      )
    )

  return Promise.all([queryClient.invalidateQueries({ queryKey }), ...invalidateAfterRead])
}
