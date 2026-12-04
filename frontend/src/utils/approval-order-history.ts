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
import type { TFunction } from 'i18next'

import type { ApprovalOrder, ApprovedJobLock } from '@/services/api/approvalorder'

export function compareApprovalOrderCreation(a: ApprovalOrder, b: ApprovalOrder) {
  return Date.parse(a.createdAt) - Date.parse(b.createdAt) || a.id - b.id
}

export function summarizeJobApprovalOrders(orders: ApprovalOrder[], current: ApprovalOrder) {
  const jobOrders = orders.filter((order) => order.type === 'job' && order.name === current.name)
  if (!jobOrders.some((order) => order.id === current.id)) return undefined

  let previousRequests = 0
  let previousRequestedHours = 0
  let previousApprovals = 0
  let previousApprovedMinutes: number | undefined
  let previousPermanentLocks = 0
  let previousUnrecordedLocks = 0

  for (const order of jobOrders) {
    if (compareApprovalOrderCreation(order, current) >= 0) continue

    previousRequests++
    previousRequestedHours += order.content?.approvalorderExtensionHours ?? 0
    if (order.status !== 'Approved') continue

    previousApprovals++
    const lock = order.content?.approvedLock
    if (lock?.isPermanent) {
      previousPermanentLocks++
    } else if (lock?.durationMinutes != null) {
      previousApprovedMinutes = (previousApprovedMinutes ?? 0) + lock.durationMinutes
    } else {
      previousUnrecordedLocks++
    }
  }

  return {
    attempt: previousRequests + 1,
    previousRequests,
    previousRequestedHours,
    previousApprovals,
    previousApprovedMinutes,
    previousPermanentLocks,
    previousUnrecordedLocks,
  }
}

export function formatApprovalDuration(t: TFunction, totalMinutes: number) {
  const hours = Math.floor(totalMinutes / 60)
  const minutes = totalMinutes % 60
  if (hours === 0) return t('ApprovalOrderTable.detail.durationMinutes', { minutes })
  if (minutes === 0) return t('ApprovalOrderTable.detail.durationHours', { hours })
  return t('ApprovalOrderTable.detail.durationHoursMinutes', { hours, minutes })
}

export function formatApprovedLockDuration(t: TFunction, lock?: ApprovedJobLock) {
  if (lock?.isPermanent) return t('ApprovalOrderTable.detail.approvedLockPermanent')
  if (lock?.durationMinutes != null) return formatApprovalDuration(t, lock.durationMinutes)
  return undefined
}

export function formatApprovalTimestamp(timestamp: string | null | undefined, language: string) {
  const time = Date.parse(timestamp ?? '')
  if (!Number.isFinite(time) || timestamp?.startsWith('0001-01-01')) return undefined
  return new Intl.DateTimeFormat(language, { dateStyle: 'medium', timeStyle: 'short' }).format(time)
}
