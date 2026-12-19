import { useFormContext, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { BillingPricePreview } from '@/components/custom/billing-price-preview'

import { quoteResourceRequest } from '@/utils/billing'
import type { TaskSchema } from '@/utils/form'

export function DistributedJobBillingPreview({ leadRole }: { leadRole: 'master' | 'ps' }) {
  const { t } = useTranslation()
  const { control } = useFormContext<{ ps: TaskSchema; worker: TaskSchema }>()
  const [leadResources, leadReplicas, workerResources, workerReplicas] = useWatch({
    control,
    name: ['ps.resource', 'ps.replicas', 'worker.resource', 'worker.replicas'],
  })

  return (
    <BillingPricePreview
      className="lg:col-span-3"
      entries={[
        {
          ...quoteResourceRequest(leadResources),
          label: t(`billing.quote.role.${leadRole}`),
          multiplier: leadReplicas ?? NaN,
        },
        {
          ...quoteResourceRequest(workerResources),
          label: t('billing.quote.role.worker'),
          multiplier: workerReplicas ?? NaN,
        },
      ]}
    />
  )
}
