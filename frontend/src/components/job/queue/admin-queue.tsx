import type { UseQueryResult } from '@tanstack/react-query'
import { ArrowDown } from 'lucide-react'
import { type ReactNode, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Card } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'

import type { QueueJob, QueueSnapshot } from '@/services/api/job-queue'

import { cn } from '@/lib/utils'

import { JobTable, useQueueClock } from './rows'

const quotaReason = 'QueueQuotaExceeded'

export function CheckFilter({
  checked,
  onChange,
  children,
}: {
  checked: boolean
  onChange: (value: boolean) => void
  children: ReactNode
}) {
  return (
    <label className="hover:bg-accent/60 has-[button:focus-visible]:ring-ring/50 has-[button[data-state=checked]]:border-primary/40 has-[button[data-state=checked]]:bg-primary/5 inline-flex h-9 cursor-pointer items-center gap-2 rounded-md border px-3 text-sm shadow-xs has-[button:focus-visible]:ring-[3px]">
      <Checkbox checked={checked} onCheckedChange={(v) => onChange(v === true)} />
      {children}
    </label>
  )
}

function accountTotals(jobs: QueueJob[]) {
  const grouped = new Map<
    number,
    { id: number; name: string; pending: number; admitted: number; quota: number; oldest: string }
  >()
  for (const job of jobs) {
    const row = grouped.get(job.accountId) ?? {
      id: job.accountId,
      name: job.account,
      pending: 0,
      admitted: 0,
      quota: 0,
      oldest: job.createdAt,
    }
    if (job.phase === 'Inqueue') row.admitted++
    else row.pending++
    if (job.reason === quotaReason) row.quota++
    // The API returns jobs oldest first, including across accounts.
    grouped.set(row.id, row)
  }
  return Array.from(grouped.values())
}

export function AdminQueue({
  jobs,
  reasonsAvailable,
  query,
}: {
  jobs: QueueJob[]
  reasonsAvailable: boolean
  query: UseQueryResult<QueueSnapshot>
}) {
  const { t } = useTranslation()
  const time = useQueueClock()
  const [account, setAccount] = useState<number>()
  const [quotaOnly, setQuotaOnly] = useState(false)
  const groups = useMemo(() => accountTotals(jobs), [jobs])
  const group = groups.find((g) => g.id === account)
  const rows = jobs.filter(
    (j) => (!group || j.accountId === group.id) && (!quotaOnly || j.reason === quotaReason)
  )
  const tableKey = `admin_job_queue_${group?.id ?? 'all'}_${quotaOnly ? 'quota' : 'all'}`
  const numeric = 'text-right tabular-nums'
  return (
    <div className="space-y-6">
      <section className="space-y-3">
        <h2 className="text-base font-semibold">{t('queueBoard.accountSummary')}</h2>
        <Card className="overflow-hidden rounded-md p-0 shadow-xs">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="text-muted-foreground px-4">
                  {t('queueBoard.account')}
                </TableHead>
                {['pending', 'admitted', 'quotaShort'].map((k) => (
                  <TableHead key={k} className={cn('text-muted-foreground px-4', numeric)}>
                    {t('queueBoard.' + k)}
                  </TableHead>
                ))}
                <TableHead
                  className={cn('text-muted-foreground px-4', numeric)}
                  aria-sort="descending"
                >
                  {t('queueBoard.longest')} <ArrowDown className="inline size-3" />
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {groups.map((g) => {
                const selected = group?.id === g.id
                return (
                  <TableRow
                    key={g.id}
                    data-state={selected ? 'selected' : undefined}
                    className="cursor-pointer"
                    onClick={() => setAccount(selected ? undefined : g.id)}
                  >
                    <TableCell className="px-4">
                      <button
                        type="button"
                        className={cn(
                          'font-medium hover:underline',
                          selected ? 'text-primary' : 'text-foreground'
                        )}
                        aria-pressed={selected}
                        onClick={(event) => {
                          event.stopPropagation()
                          setAccount(selected ? undefined : g.id)
                        }}
                      >
                        {g.name || g.id}
                      </button>
                    </TableCell>
                    <TableCell className={cn('px-4', numeric)}>{g.pending}</TableCell>
                    <TableCell className={cn('px-4', numeric)}>{g.admitted}</TableCell>
                    <TableCell
                      className={cn(
                        'px-4',
                        numeric,
                        reasonsAvailable && g.quota > 0 && 'text-highlight-orange'
                      )}
                    >
                      {reasonsAvailable ? g.quota : '—'}
                    </TableCell>
                    <TableCell className={cn('px-4 font-medium', numeric)}>
                      {time.elapsed(g.oldest)}
                    </TableCell>
                  </TableRow>
                )
              })}
              {!groups.length && (
                <TableRow>
                  <TableCell colSpan={5} className="text-muted-foreground h-20 text-center">
                    {t('queueBoard.emptyAccounts')}
                  </TableCell>
                </TableRow>
              )}
            </TableBody>
          </Table>
        </Card>
      </section>
      <section className="space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 className="flex items-baseline gap-2 text-base font-semibold">
            {t('queueBoard.details')}
            <span className="text-muted-foreground text-sm font-normal tabular-nums">
              {rows.length}
            </span>
          </h2>
          <div className="flex flex-wrap items-center gap-2">
            <Select
              value={group ? String(group.id) : 'all'}
              onValueChange={(value) => setAccount(value === 'all' ? undefined : Number(value))}
            >
              <SelectTrigger
                className="bg-background min-w-36"
                aria-label={t('queueBoard.account')}
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent align="end">
                <SelectItem value="all">{t('queueBoard.allAccounts')}</SelectItem>
                {groups.map((g) => (
                  <SelectItem key={g.id} value={String(g.id)}>
                    {g.name || g.id}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <CheckFilter checked={quotaOnly} onChange={setQuotaOnly}>
              {t('queueBoard.quotaOnly')}
            </CheckFilter>
          </div>
        </div>
        <JobTable key={tableKey} storageKey={tableKey} rows={rows} query={query} admin />
      </section>
    </div>
  )
}
