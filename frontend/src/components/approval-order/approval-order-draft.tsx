import { zodResolver } from '@hookform/resolvers/zod'
import { useQueryClient } from '@tanstack/react-query'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'

import { agentFormCapabilities } from '@/components/agent/form-capabilities'
import { numberFieldConstraints } from '@/components/agent/job-form-guidance'
import {
  defineAgentFormFields,
  useAgentFormCapability,
} from '@/components/agent/use-agent-form-capability'

import { type ApprovalOrder, updateApprovalOrder } from '@/services/api/approvalorder'
import { invalidateApprovalOrderLists } from '@/services/query/pagination-cache'

import {
  approvalOrderHoursSchema,
  jobLockHoursSchema,
  jobLockReasonMaxLength,
  jobLockRequestSchema,
  useJobLockRequest,
} from './use-job-lock-request'

const datasetDraftSchema = jobLockRequestSchema.extend({
  jobName: z.string().trim().min(1).max(256),
  hours: approvalOrderHoursSchema,
})

type Draft = z.infer<typeof jobLockRequestSchema>
const hoursGuide = 'craterAgent.fieldGuide.approvalHours'
const reasonGuide = 'craterAgent.fieldGuide.approvalReason'

const fields = defineAgentFormFields<Draft>()([
  {
    path: 'jobName',
    label: 'craterAgent.approval.jobName',
    valueType: 'string',
    includeCurrentValue: true,
  },
  {
    path: 'hours',
    label: 'craterAgent.approval.hours',
    valueType: 'number',
    includeCurrentValue: true,
    usageGuide: hoursGuide,
    constraints: numberFieldConstraints(jobLockHoursSchema, 'craterAgent.fieldGuide.hours'),
  },
  {
    path: 'reason',
    label: 'craterAgent.approval.reason',
    valueType: 'string',
    includeCurrentValue: true,
    usageGuide: reasonGuide,
  },
])
const jobEditFields = fields.filter((field) => field.path !== 'jobName')
const datasetEditFields = fields.filter((field) => field.path === 'reason')

export function ApprovalOrderDraft({
  order,
  onClose,
  onSaved,
}: {
  order?: ApprovalOrder
  onClose: () => void
  onSaved?: () => void
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { submitJobLock } = useJobLockRequest()
  const jobOrder = !order || order.type === 'job'
  const form = useForm<Draft>({
    resolver: zodResolver(jobOrder ? jobLockRequestSchema : datasetDraftSchema),
    defaultValues: {
      jobName: order?.name ?? '',
      hours: order?.content?.approvalorderExtensionHours ?? 0,
      reason: order?.content?.approvalorderReason ?? '',
    },
    mode: 'onChange',
  })
  useAgentFormCapability({
    form,
    capability: order
      ? agentFormCapabilities.approvalOrderEdit
      : agentFormCapabilities.approvalJobRequest,
    fields: order ? (jobOrder ? jobEditFields : datasetEditFields) : fields,
  })
  const { isSubmitting, isValid } = form.formState

  const submit = form.handleSubmit(async (draft) => {
    try {
      if (order) {
        await updateApprovalOrder(order.id, {
          name: order.name,
          type: order.type,
          status: 'Pending',
          approvalorderTypeID: order.content.approvalorderTypeID ?? 1,
          approvalorderReason: draft.reason,
          approvalorderExtensionHours: draft.hours,
        })
        void invalidateApprovalOrderLists(queryClient)
      } else if (!(await submitJobLock(draft))) {
        return
      }
      toast.success(t(order ? 'craterAgent.approval.updated' : 'jobLock.requestCreated'))
      onSaved?.()
      onClose()
    } catch {
      toast.error(t('craterAgent.approval.saveFailed'))
    }
  })

  return (
    <Card className="my-3">
      <CardHeader>
        <CardTitle>{t(order ? 'craterAgent.approval.edit' : 'craterAgent.approval.new')}</CardTitle>
      </CardHeader>
      <CardContent>
        <form onSubmit={submit} className="space-y-3">
          <label className="block space-y-1 text-sm">
            <span>
              {t(jobOrder ? 'craterAgent.approval.jobName' : 'ApprovalOrderTable.column.name')}
            </span>
            <Input {...form.register('jobName')} readOnly={!!order} maxLength={256} />
          </label>
          {jobOrder && (
            <label className="block space-y-1 text-sm">
              <span>{t('craterAgent.approval.hours')}</span>
              <Input
                {...form.register('hours', { valueAsNumber: true })}
                type="number"
                min={jobLockHoursSchema.minValue ?? undefined}
                max={jobLockHoursSchema.maxValue ?? undefined}
              />
              <p className="text-muted-foreground text-xs">{t(hoursGuide)}</p>
            </label>
          )}
          <label className="block space-y-1 text-sm">
            <span>{t('craterAgent.approval.reason')}</span>
            <Textarea {...form.register('reason')} maxLength={jobLockReasonMaxLength} />
            <p className="text-muted-foreground text-xs">{t(reasonGuide)}</p>
          </label>
          <div className="flex gap-2">
            <Button type="submit" disabled={!isValid || isSubmitting}>
              {t(order ? 'common.save' : 'craterAgent.approval.submit')}
            </Button>
            <Button type="button" variant="outline" onClick={onClose} disabled={isSubmitting}>
              {t('common.cancel')}
            </Button>
          </div>
        </form>
      </CardContent>
    </Card>
  )
}
