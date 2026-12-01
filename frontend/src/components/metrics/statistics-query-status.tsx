import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import LoadingCircleIcon from '@/components/icon/loading-circle-icon'

import { type StatisticsQueryState, statisticsQueryStatus } from './statistics-query-state'

interface StatisticsQueryStatusProps {
  query: StatisticsQueryState & { refetch: () => Promise<unknown> }
}

export function StatisticsQueryStatus({ query }: StatisticsQueryStatusProps) {
  const { t } = useTranslation()
  const status = statisticsQueryStatus(query)
  if (status === 'ready') return null

  if (status === 'loading' || status === 'refreshing') {
    return (
      <div className="text-muted-foreground flex items-center gap-2 text-sm" role="status">
        <LoadingCircleIcon className="m-0 size-4" />
        {t(status === 'loading' ? 'common.loading' : 'statistics.refreshing')}
      </div>
    )
  }

  return (
    <div className="text-destructive flex flex-wrap items-center gap-2 text-sm" role="alert">
      <span>{t(status === 'stale' ? 'statistics.refreshError' : 'statistics.loadError')}</span>
      <Button
        type="button"
        variant="outline"
        size="sm"
        disabled={query.isFetching}
        onClick={() => void query.refetch()}
      >
        {t('dataList.retry')}
      </Button>
    </div>
  )
}
