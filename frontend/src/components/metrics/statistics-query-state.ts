export interface StatisticsQueryState {
  data: unknown
  isPending: boolean
  isError: boolean
  isFetching: boolean
}

export function statisticsQueryStatus(query: StatisticsQueryState) {
  if (query.isPending) return 'loading'
  if (query.isError) return query.data === undefined ? 'unavailable' : 'stale'
  return query.isFetching ? 'refreshing' : 'ready'
}
