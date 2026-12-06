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

import {
  type ApprovalOrder,
  createApprovalOrder,
  updateApprovalOrder,
} from '@/services/api/approvalorder'
import { invalidateApprovalOrderLists } from '@/services/query/pagination-cache'

const nameSchema = z
  .string()
  .trim()
  .min(1)
  .max(253)
  .regex(/^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$/)
const draftSchema = z.object({
  jobName: z.string().trim().min(1).max(256),
  hours: z.number().int().min(0).max(8_760),
  reason: z.string().trim().min(1).max(500),
})

type Draft = z.infer<typeof draftSchema>
const jobHoursSchema = draftSchema.shape.hours.min(1)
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
    constraints: numberFieldConstraints(jobHoursSchema, 'craterAgent.fieldGuide.hours'),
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
  const jobOrder = !order || order.type === 'job'
  const form = useForm<Draft>({
    resolver: zodResolver(
      jobOrder ? draftSchema.extend({ jobName: nameSchema, hours: jobHoursSchema }) : draftSchema
    ),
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
      const payload = {
        name: order?.name ?? draft.jobName,
        type: order?.type ?? 'job',
        status: 'Pending',
        approvalorderTypeID: order?.content.approvalorderTypeID ?? 1,
        approvalorderReason: draft.reason,
        approvalorderExtensionHours: draft.hours,
      }
      if (order) {
        await updateApprovalOrder(order.id, payload)
      } else {
        await createApprovalOrder(payload)
      }
      void invalidateApprovalOrderLists(queryClient)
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
                min={jobHoursSchema.minValue ?? undefined}
                max={jobHoursSchema.maxValue ?? undefined}
              />
              <p className="text-muted-foreground text-xs">{t(hoursGuide)}</p>
            </label>
          )}
          <label className="block space-y-1 text-sm">
            <span>{t('craterAgent.approval.reason')}</span>
            <Textarea {...form.register('reason')} maxLength={500} />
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
