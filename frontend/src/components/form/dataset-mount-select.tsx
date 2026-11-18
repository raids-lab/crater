// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import Combobox from '@/components/form/combobox'
import DatasetItem from '@/components/form/dataset-item'

import type { IDataset } from '@/services/api/dataset'

import type { useDatasetMountCandidates } from '@/hooks/use-dataset-mount-candidates'

type DatasetMountSelectProps = ReturnType<typeof useDatasetMountCandidates> & {
  current: string
  disabled: boolean
  pageSize?: number
  onSelect: (dataset: IDataset) => void
  onMultiSelect: (datasets: IDataset[], parentPath: string) => void
}

export function DatasetMountSelect({
  current,
  disabled,
  pageSize,
  onSelect,
  onMultiSelect,
  scope,
  isCurrentScope,
  candidates,
  disabledValues,
}: DatasetMountSelectProps) {
  const { t } = useTranslation()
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
  const items = candidates.data
  const findSelectable = (value: string) =>
    disabledValues.includes(value)
      ? undefined
      : items.find((option) => option.value === value)?.detail

  return (
    <Combobox
      key={scope}
      items={items}
      current={current}
      disabled={disabled}
      useDialog
      pageSize={pageSize}
      disabledValues={disabledValues}
      renderLabel={(item) => <DatasetItem item={item} />}
      handleSelect={(value) => {
        if (disabled || !isCurrentScope()) return
        const item = findSelectable(value)
        if (item) onSelect(item)
      }}
      handleMultiSelect={(values, parentPath) => {
        if (disabled || !isCurrentScope()) return
        const selected = values.map(findSelectable)
        if (selected.length && selected.every((item) => item !== undefined)) {
          onMultiSelect(selected, parentPath)
        }
      }}
      formTitle={t('volumeMounts.dataTab')}
    />
  )
}
