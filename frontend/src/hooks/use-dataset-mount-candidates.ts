// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { useQuery } from '@tanstack/react-query'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { apiGetDataset } from '@/services/api/dataset'
import { accountListQueryKey, accountListQueryOptions } from '@/services/query/account-list-scope'
import { datasetMountListKey } from '@/services/query/pagination-cache'

import { useAccountListScope } from '@/hooks/use-account-list-scope'

import { isBlockedResourcePath } from '@/utils/resource-path-policy'

export function useDatasetMountCandidates(blockedPaths: string[]) {
  const { t } = useTranslation()
  const { scope, isCurrentScope } = useAccountListScope()
  const candidates = useQuery({
    ...accountListQueryOptions(
      accountListQueryKey(datasetMountListKey, scope ?? ''),
      isCurrentScope,
      apiGetDataset
    ),
    enabled: !!scope,
    select: ({ data }) =>
      data.map((item) => {
        const type = t(`dataView.sourceType.${item.type}`)
        const selectedLabel = `${item.name} · #${item.id}`
        return {
          value: String(item.id),
          label: `${selectedLabel} ${type} ${item.extra.tag?.join(', ') ?? ''} ${item.userInfo.nickname} ${item.userInfo.username}`,
          selectedLabel,
          detail: item,
        }
      }),
  })

  const disabledValues = useMemo(
    () =>
      candidates.data
        ?.filter(({ detail }) => isBlockedResourcePath(detail.url, blockedPaths))
        .map(({ value }) => value) ?? [],
    [blockedPaths, candidates.data]
  )

  return { scope, isCurrentScope, candidates, disabledValues }
}
