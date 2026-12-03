import { useQuery } from '@tanstack/react-query'
import { useAtomValue } from 'jotai'
import { ArrowRight, Clock } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import { getJobPhaseLabel } from '@/components/badge/job-phase-badge'
import { JobNameCell } from '@/components/label/job-name-label'
import { StatList } from '@/components/metrics/stat-list'

import type { QueueJob } from '@/services/api/job-queue'
import { JobDisplayPhase, JobPhase } from '@/services/api/vcjob'
import { queryJobQueue } from '@/services/query/job-queue'

import { atomUserContext, atomUserInfo } from '@/utils/store'

import { QueueObservedAt, QueueReason, useQueueClock } from '../queue/rows'
import { OverviewPanel, PanelPlaceholder } from './overview-panels'

function OldestJobs({ rows, username }: { rows: QueueJob[]; username?: string }) {
  const { t } = useTranslation()
  const clock = useQueueClock()
  return (
    <div className="border-t pt-4">
      <div className="text-muted-foreground flex justify-between gap-2 pb-1 text-xs">
        <span>{t('overviewDashboard.oldestJobs')}</span>
        <span>{t('queueBoard.wait')}</span>
      </div>
      <ul className="divide-y">
        {rows.map((job) => {
          const admitted = job.phase === 'Inqueue'
          const { icon } = getJobPhaseLabel(admitted ? JobDisplayPhase.Inqueue : JobPhase.Pending)
          return (
            <li key={job.jobName} className="flex items-start justify-between gap-3 py-2 text-sm">
              <div className="min-w-0 space-y-0.5">
                <JobNameCell
                  jobInfo={{ name: job.name || job.jobName, jobName: job.jobName }}
                  linkable={job.userInfo.username === username}
                  nameClassName="max-w-full"
                />
                <div className="text-muted-foreground flex min-w-0 flex-wrap items-center gap-x-1.5 text-xs">
                  <span className="flex items-center gap-1 [&_svg]:size-3" aria-hidden>
                    {icon}
                  </span>
                  <span>{t(admitted ? 'queueBoard.admitted' : 'queueBoard.pending')}</span>
                  {job.reason && (
                    <>
                      <span aria-hidden>·</span>
                      <QueueReason job={job} />
                    </>
                  )}
                </div>
              </div>
              <span className="shrink-0 font-medium tabular-nums">
                {clock.elapsed(job.createdAt)}
              </span>
            </li>
          )
        })}
      </ul>
    </div>
  )
}

export function AccountQueuePanel({ onOpen }: { onOpen: () => void }) {
  const { t } = useTranslation()
  const user = useAtomValue(atomUserInfo)
  const account = useAtomValue(atomUserContext)
  const query = useQuery(queryJobQueue(user?.id, account?.queue))
  const rows = query.data?.jobs ?? []
  const admitted = rows.filter((job) => job.phase === 'Inqueue').length
  const own = rows.filter((job) => job.userInfo.username === user?.name).length
  return (
    <OverviewPanel
      title={t('queueBoard.accountQueue')}
      icon={Clock}
      description={t('overviewDashboard.accountQueueHint')}
      action={
        <Button variant="ghost" size="sm" onClick={onOpen}>
          {t('queueBoard.viewQueue')}
          <ArrowRight />
        </Button>
      }
    >
      {query.data ? (
        <div className="space-y-4">
          <StatList
            items={[
              { key: 'pending', label: t('queueBoard.pending'), value: rows.length - admitted },
              { key: 'admitted', label: t('queueBoard.admitted'), value: admitted },
              { key: 'mine', label: t('overviewDashboard.myJobs'), value: own },
            ]}
          />
          {rows.length > 0 ? (
            <QueueObservedAt.Provider
              value={Date.parse(query.data.observedAt) || query.dataUpdatedAt}
            >
              <OldestJobs rows={rows.slice(0, 3)} username={user?.name} />
            </QueueObservedAt.Provider>
          ) : (
            <p className="text-muted-foreground border-t pt-4 text-sm">
              {t('overviewDashboard.noQueue')}
            </p>
          )}
        </div>
      ) : (
        <PanelPlaceholder
          loading={query.isPending}
          error={query.isError}
          empty={t('overviewDashboard.noQueue')}
        />
      )}
    </OverviewPanel>
  )
}
