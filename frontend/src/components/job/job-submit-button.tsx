import { zodResolver } from '@hookform/resolvers/zod'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { CirclePlus } from 'lucide-react'
import { useFormContext, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import type { z } from 'zod'

import { Button } from '@/components/ui/button'

import LoadableButton from '@/components/button/loadable-button'

import { queryJobCreationRestrictions } from '@/services/query/job'

import type { ForwardsSchema } from '@/utils/form'

// Manual submission, clone preview and confirmation all run the form resolver.
export function useJobFormResolver(schema: z.ZodType<{ forwards: ForwardsSchema }>) {
  const queryClient = useQueryClient()
  const { t } = useTranslation()
  return zodResolver(
    schema.superRefine(async ({ forwards }, ctx) => {
      if (!forwards.length) return
      const settings = await queryClient
        .fetchQuery({ ...queryJobCreationRestrictions, staleTime: 0 })
        .catch(() => undefined)
      if (settings?.disableCustomIngress === false) return
      ctx.addIssue({
        code: 'custom',
        path: ['forwards'],
        message: t(
          settings
            ? 'systemConfig.jobCreation.ingressDisabled'
            : 'systemConfig.jobCreation.loadError'
        ),
      })
    })
  )
}

interface JobSubmitButtonProps {
  isLoading: boolean
  isLoadingText?: string
  disabled?: boolean
}

export function JobSubmitButton({ isLoading, isLoadingText, disabled }: JobSubmitButtonProps) {
  const { t } = useTranslation()
  const { data: restrictions } = useQuery(queryJobCreationRestrictions)
  const { control, setValue } = useFormContext<{ forwards: ForwardsSchema }>()
  const forwards = useWatch({ control, name: 'forwards' })

  // Imported templates can include forwards even on forms without a forwarding editor.
  if (restrictions?.disableCustomIngress && forwards?.length) {
    return (
      <div className="flex flex-wrap items-center gap-2 text-sm" role="alert">
        {t('systemConfig.jobCreation.ingressDisabled')}
        <Button
          type="button"
          variant="outline"
          disabled={isLoading || disabled}
          onClick={() => setValue('forwards', [], { shouldDirty: true, shouldValidate: true })}
        >
          {t('systemConfig.jobCreation.removeForwards')}
        </Button>
      </div>
    )
  }

  return (
    <LoadableButton
      isLoading={isLoading}
      disabled={disabled}
      isLoadingText={isLoadingText ?? t('resourceLimit.submitting')}
      type="submit"
    >
      <CirclePlus className="size-4" />
      {t('resourceLimit.submitJob')}
    </LoadableButton>
  )
}
