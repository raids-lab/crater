/**
 * Copyright 2026 The Crater Project Team, RAIDS-Lab
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
import { ClipboardList, LockKeyhole } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'

import type { ApprovalOrder } from '@/services/api/approvalorder'
import { type IJupyterDetail, JobStatus } from '@/services/api/vcjob'

import {
  formatApprovalDuration,
  formatApprovalTimestamp,
  summarizeJobApprovalOrders,
} from '@/utils/approval-order-history'

interface JobApprovalSummaryProps {
  order: ApprovalOrder
  orders?: ApprovalOrder[]
  historyLoading: boolean
  job?: IJupyterDetail
  jobLoading: boolean
  jobStatus: JobStatus
}

export function JobApprovalSummary({
  order,
  orders,
  historyLoading,
  job,
  jobLoading,
  jobStatus,
}: JobApprovalSummaryProps) {
  const { t, i18n } = useTranslation()
  const summary = orders && summarizeJobApprovalOrders(orders, order)
  const requestedHours = order.content?.approvalorderExtensionHours ?? 0
  const currentDuration = t('ApprovalOrderTable.detail.durationHours', { hours: requestedHours })
  const priorMetrics = summary && [
    {
      title: t('ApprovalOrderTable.history.previousRequestCount'),
      value: t('ApprovalOrderTable.history.orderCount', { count: summary.previousRequests }),
    },
    {
      title: t('ApprovalOrderTable.history.previousRequestedDuration'),
      value: t('ApprovalOrderTable.detail.durationHours', {
        hours: summary.previousRequestedHours,
      }),
    },
    {
      title: t('ApprovalOrderTable.history.previousApprovalCount'),
      value: t('ApprovalOrderTable.history.orderCount', { count: summary.previousApprovals }),
    },
    {
      title: t('ApprovalOrderTable.history.recordedApprovedDuration'),
      value:
        summary.previousApprovedMinutes != null
          ? formatApprovalDuration(t, summary.previousApprovedMinutes)
          : summary.previousUnrecordedLocks > 0
            ? t('ApprovalOrderTable.history.unrecorded')
            : '—',
    },
  ]

  let currentLock = t('ApprovalOrderTable.history.currentLockUnavailable')
  if (jobLoading) {
    currentLock = t('ApprovalOrderTable.history.loading')
  } else if (job && (jobStatus === JobStatus.Terminated || jobStatus === JobStatus.MetadataOnly)) {
    currentLock = t('ApprovalOrderTable.history.jobEnded')
  } else if (job?.permanentLocked) {
    currentLock = t('ApprovalOrderTable.detail.approvedLockPermanent')
  } else if (job?.locked) {
    const until = formatApprovalTimestamp(job.lockedTimestamp, i18n.language)
    if (until) currentLock = t('ApprovalOrderTable.history.lockedUntil', { time: until })
  } else if (job) {
    currentLock = t('ApprovalOrderTable.history.unlocked')
  }

  return (
    <Card className="gap-0 overflow-hidden py-0 md:col-span-2">
      <CardHeader className="flex flex-col gap-3 px-5 py-4 sm:flex-row sm:items-center sm:justify-between">
        <div className="flex min-w-0 items-center gap-3">
          <span className="bg-primary/10 text-primary flex size-9 shrink-0 items-center justify-center rounded-lg">
            <ClipboardList className="size-4" aria-hidden="true" />
          </span>
          <div className="space-y-1">
            <CardTitle className="text-base leading-snug">
              {t('ApprovalOrderTable.history.summaryTitle')}
            </CardTitle>
            <p className="text-muted-foreground text-sm">
              {summary
                ? t('ApprovalOrderTable.history.currentRequest', {
                    attempt: summary.attempt,
                    duration: currentDuration,
                  })
                : t('ApprovalOrderTable.history.requestWithoutAttempt', {
                    duration: currentDuration,
                  })}
            </p>
          </div>
        </div>
        <div className="bg-muted/70 flex items-center gap-2.5 rounded-lg px-3.5 py-2.5">
          <LockKeyhole className="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
          <dl>
            <dt className="text-muted-foreground text-xs">
              {t('ApprovalOrderTable.history.currentLock')}
            </dt>
            <dd className="text-sm font-semibold tabular-nums">{currentLock}</dd>
          </dl>
        </div>
      </CardHeader>
      <CardContent className="bg-muted/20 border-t px-5 py-3">
        {priorMetrics ? (
          <dl className="grid grid-cols-2 gap-x-4 gap-y-3 md:grid-cols-4">
            {priorMetrics.map(({ title, value }) => (
              <div key={title} className="space-y-1">
                <dt className="text-muted-foreground text-xs">{title}</dt>
                <dd className="text-sm font-semibold tabular-nums">{value}</dd>
              </div>
            ))}
          </dl>
        ) : (
          <p className="text-muted-foreground text-sm">
            {t(
              historyLoading
                ? 'ApprovalOrderTable.history.loading'
                : 'ApprovalOrderTable.history.unavailable'
            )}
          </p>
        )}
        {summary?.previousPermanentLocks ? (
          <p className="text-muted-foreground mt-2 text-xs">
            {t('ApprovalOrderTable.history.previousPermanent', {
              count: summary.previousPermanentLocks,
            })}
          </p>
        ) : null}
        {summary?.previousUnrecordedLocks ? (
          <p className="text-muted-foreground mt-2 text-xs">
            {t('ApprovalOrderTable.history.previousUnrecorded', {
              count: summary.previousUnrecordedLocks,
            })}
          </p>
        ) : null}
      </CardContent>
    </Card>
  )
}
