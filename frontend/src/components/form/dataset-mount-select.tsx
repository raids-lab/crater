// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import Combobox from '@/components/form/combobox'
import DatasetItem from '@/components/form/dataset-item'

import { type IDataset, apiGetDataset } from '@/services/api/dataset'
import { accountListQueryKey, accountListQueryOptions } from '@/services/query/account-list-scope'
import { datasetMountListKey } from '@/services/query/pagination-cache'

import { useAccountListScope } from '@/hooks/use-account-list-scope'

type DatasetMountSelectProps = {
  current: string
  disabled: boolean
  onSelect: (dataset: IDataset) => void
}

export function DatasetMountSelect({ current, disabled, onSelect }: DatasetMountSelectProps) {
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

  if (candidates.isError) {
    return (
      <div role="alert" className="flex items-center gap-2 text-sm">
        <span>{t('dataList.loadError')}</span>
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={candidates.isFetching}
          onClick={() => void candidates.refetch()}
        >
          {t('dataList.retry')}
        </Button>
      </div>
    )
  }
  if (candidates.isPending) {
    return (
      <p role="status" className="text-muted-foreground text-sm">
        {t('common.loading')}
      </p>
    )
  }
  if (candidates.data.length === 0) {
    return (
      <p role="status" className="text-muted-foreground text-sm">
        {t('volumeMounts.noCandidates')}
      </p>
    )
  }
  return (
    <Combobox
      key={scope}
      items={candidates.data}
      current={current}
      disabled={disabled}
      useDialog
      renderLabel={(item) => <DatasetItem item={item} />}
      handleSelect={(value) => {
        const item = candidates.data.find((option) => option.value === value)
        if (item && isCurrentScope()) onSelect(item.detail)
      }}
      formTitle={t('volumeMounts.dataTab')}
    />
  )
}
