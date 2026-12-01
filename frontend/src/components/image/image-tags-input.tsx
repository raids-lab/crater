// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { useQuery } from '@tanstack/react-query'
import type { FieldPath, FieldValues, UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import { TagsInput } from '@/components/form/tags-input'

import { FetchAllUniqueImageTagObjects, ImageDefaultTags } from '@/services/api/imagepack'
import { accountListQueryKey, accountListQueryOptions } from '@/services/query/account-list-scope'

import { useAccountListScope } from '@/hooks/use-account-list-scope'

export function ImageTagsInput<T extends FieldValues>({
  form,
  tagsPath,
}: {
  form: UseFormReturn<T>
  tagsPath: FieldPath<T>
}) {
  const { t } = useTranslation()
  const { scope, isCurrentScope } = useAccountListScope()
  const suggestions = useQuery({
    ...accountListQueryOptions(
      accountListQueryKey(['allImageTags'], scope ?? ''),
      isCurrentScope,
      FetchAllUniqueImageTagObjects
    ),
    enabled: !!scope,
  })

  return (
    <div className="space-y-2">
      <TagsInput
        form={form}
        tagsPath={tagsPath}
        label={t('tagsInput.imageLabel')}
        description={t('tagsInput.imageDescription')}
        customTags={suggestions.isSuccess ? suggestions.data : ImageDefaultTags}
      />
      {suggestions.isError && (
        <div role="alert" className="flex items-center gap-2 text-sm">
          <span>{t('tagsInput.suggestionsLoadError')}</span>
          <Button
            type="button"
            size="sm"
            variant="outline"
            disabled={suggestions.isFetching}
            onClick={() => void suggestions.refetch()}
          >
            {t('dataList.retry')}
          </Button>
        </div>
      )}
    </div>
  )
}
