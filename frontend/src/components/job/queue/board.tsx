import { useQuery } from '@tanstack/react-query'
import { useAtomValue } from 'jotai'
import { ArrowUpNarrowWide, CircleAlert, Clock3, Columns2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'

import { queryJobQueue } from '@/services/query/job-queue'

import { atomUserContext, atomUserInfo } from '@/utils/store'

import { AdminQueue, CheckFilter } from './admin-queue'
import { JobTable, QueueObservedAt, StageLane } from './rows'

export function QueueBoard({
  admin = false,
  mine = false,
  onMineChange,
}: {
  admin?: boolean
  mine?: boolean
  onMineChange?: (value: boolean) => void
}) {
  const { t } = useTranslation()
  const user = useAtomValue(atomUserInfo)
  const account = useAtomValue(atomUserContext)
  const [mode, setMode] = useState('stage')
  const query = useQuery(queryJobQueue(user?.id, account?.queue, admin, mine))
  const data = query.data
  if (!data && query.isError)
    return (
      <div role="alert" className="flex items-center gap-3 py-8 text-sm">
        <CircleAlert className="size-4" />
        {t('queueBoard.loadError')}
        <Button variant="outline" size="sm" onClick={() => void query.refetch()}>
          {t('queueBoard.retry')}
        </Button>
      </div>
    )
  if (!data)
    return (
      <div
        aria-busy="true"
        aria-label={t('queueBoard.loading')}
        className="grid grid-cols-1 gap-4 md:grid-cols-2"
      >
        <Skeleton className="h-36" />
        <Skeleton className="h-36" />
      </div>
    )
  const rows = data.jobs
  const tableKey = `portal_job_queue_${account?.queue}_${mine ? 'mine' : 'all'}`
  return (
    <QueueObservedAt.Provider value={Date.parse(data.observedAt) || query.dataUpdatedAt}>
      <div className="space-y-4">
        {(!data.reasonsAvailable || query.isError) && (
          <p role="status" className="text-muted-foreground text-sm">
            {t(query.isError ? 'queueBoard.refreshError' : 'queueBoard.reasonError')}
          </p>
        )}
        {admin ? (
          <AdminQueue jobs={rows} reasonsAvailable={data.reasonsAvailable} query={query} />
        ) : (
          <>
            <div className="flex flex-wrap items-center gap-2">
              <ToggleGroup
                type="single"
                variant="outline"
                aria-label={t('queueBoard.display')}
                value={mode}
                onValueChange={(v) => {
                  if (v) setMode(v)
                }}
              >
                <ToggleGroupItem value="stage" className="gap-1.5 px-3">
                  <Columns2 />
                  {t('queueBoard.byStage')}
                </ToggleGroupItem>
                <ToggleGroupItem value="time" className="gap-1.5 px-3">
                  <Clock3 />
                  {t('queueBoard.byTime')}
                </ToggleGroupItem>
              </ToggleGroup>
              <CheckFilter checked={mine} onChange={(v) => onMineChange?.(v)}>
                {t('queueBoard.onlyMine')}
              </CheckFilter>
              <span className="text-muted-foreground ml-auto flex items-center gap-1.5 text-xs">
                <ArrowUpNarrowWide className="size-4" />
                {t('queueBoard.oldest')}
              </span>
            </div>
            {mode === 'time' ? (
              <JobTable
                key={tableKey}
                storageKey={tableKey}
                rows={rows}
                query={query}
                username={user?.name}
              />
            ) : (
              <div key={tableKey} className="grid items-start gap-4 @3xl/main:grid-cols-2">
                <StageLane
                  rows={rows.filter((j) => j.phase !== 'Inqueue')}
                  storageKey={tableKey + '_pending'}
                  query={query}
                  admitted={false}
                  username={user?.name}
                />
                <StageLane
                  rows={rows.filter((j) => j.phase === 'Inqueue')}
                  storageKey={tableKey + '_admitted'}
                  query={query}
                  admitted
                  username={user?.name}
                />
              </div>
            )}
          </>
        )}
      </div>
    </QueueObservedAt.Provider>
  )
}
