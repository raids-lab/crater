import { useTranslation } from 'react-i18next'

import type { CleanupActions } from '@/services/api/vcjob'

export default function CleanupActionList({ actions }: { actions: CleanupActions }) {
  const { t } = useTranslation()
  const confirmed = [
    { key: 'deleted', jobs: actions.deleted },
    { key: 'reminded', jobs: actions.reminded },
  ]
  const issues = [
    { key: 'skipped', entries: actions.skipped },
    { key: 'failed', entries: actions.failed },
  ]

  return (
    <>
      {confirmed.map(({ key, jobs }) =>
        jobs?.length ? (
          <div key={key} className="min-w-0 space-y-1.5">
            <h3 className="text-sm font-medium">{t(`cronJob.record.table.${key}`)}</h3>
            <ul className="max-h-48 overflow-y-auto rounded-md border px-3 py-2 font-mono text-sm break-all">
              {jobs.map((name) => (
                <li key={name}>{name}</li>
              ))}
            </ul>
          </div>
        ) : null
      )}
      {issues.map(({ key, entries }) =>
        entries?.length ? (
          <div key={key} className="min-w-0 space-y-1.5">
            <h3 className="text-sm font-medium">{t(`cronPolicy.actions.${key}`)}</h3>
            <ul className="max-h-48 space-y-1 overflow-y-auto rounded-md border px-3 py-2 text-sm">
              {entries.map(({ job, reason, stage }) => (
                <li key={`${job}-${stage}-${reason}`} className="wrap-anywhere">
                  {job && <span className="mr-2 font-mono">{job}</span>}
                  <span className="text-muted-foreground">
                    {t(`cronPolicy.actionStage.${stage}`, { defaultValue: stage })}
                    {' · '}
                  </span>
                  {t(`cronPolicy.actionReason.${reason}`, { defaultValue: reason })}
                </li>
              ))}
            </ul>
          </div>
        ) : null
      )}
    </>
  )
}
