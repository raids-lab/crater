import { useQueryClient } from '@tanstack/react-query'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { createApprovalOrder, listJobApprovalOrders } from '@/services/api/approvalorder'
import { invalidateApprovalOrderLists } from '@/services/query/pagination-cache'

import { useAuth } from '@/hooks/use-auth'

export const jobLockReasonMaxLength = 500
export const approvalOrderHoursSchema = z.number().int().min(0).max(8_760)
export const jobLockHoursSchema = approvalOrderHoursSchema.min(1)
export const jobLockRequestSchema = z.object({
  jobName: z
    .string()
    .trim()
    .min(1)
    .max(253)
    .regex(/^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$/),
  hours: jobLockHoursSchema,
  reason: z.string().trim().min(1).max(jobLockReasonMaxLength),
})

type JobLockRequest = z.infer<typeof jobLockRequestSchema>

export function useJobLockRequest() {
  const { t } = useTranslation()
  const { user } = useAuth()
  const queryClient = useQueryClient()
  const submitting = useRef(false)
  const [isSubmitting, setIsSubmitting] = useState(false)

  const submitJobLock = async (request: JobLockRequest) => {
    if (submitting.current) return false
    const { jobName, hours, reason } = jobLockRequestSchema.parse(request)
    submitting.current = true
    setIsSubmitting(true)

    try {
      let similarPending = false
      try {
        const { data } = await listJobApprovalOrders(jobName)
        similarPending = (data ?? []).some(
          (order) =>
            order.creatorID === user?.id &&
            order.type === 'job' &&
            order.status === 'Pending' &&
            order.content?.approvalorderReason?.includes(reason)
        )
      } catch {
        // The existing create endpoint still validates the request if the advisory lookup fails.
        // eslint-disable-next-line no-console
        console.warn('Could not check for similar pending job lock requests')
      }
      if (similarPending && !window.confirm(t('jobLock.similarPending'))) return false

      await createApprovalOrder({
        name: jobName,
        type: 'job',
        status: 'Pending',
        approvalorderTypeID: 1,
        approvalorderReason: reason,
        approvalorderExtensionHours: hours,
      })
      void invalidateApprovalOrderLists(queryClient)
      return true
    } finally {
      submitting.current = false
      setIsSubmitting(false)
    }
  }

  return { isSubmitting, submitJobLock }
}
