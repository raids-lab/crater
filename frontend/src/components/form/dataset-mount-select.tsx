// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { useTranslation } from 'react-i18next'

import Combobox from '@/components/form/combobox'
import DatasetItem from '@/components/form/dataset-item'
import { ListQueryField } from '@/components/form/list-query-field'

import type { IDataset } from '@/services/api/dataset'

import type { useDatasetMountCandidates } from '@/hooks/use-dataset-mount-candidates'

type DatasetMountSelectProps = ReturnType<typeof useDatasetMountCandidates> & {
  current: string
  disabled: boolean
  onSelect: (dataset: IDataset) => void
  onMultiSelect: (datasets: IDataset[], parentPath: string) => void
}

export function DatasetMountSelect({
  current,
  disabled,
  onSelect,
  onMultiSelect,
  scope,
  isCurrentScope,
  candidates,
  disabledValues,
}: DatasetMountSelectProps) {
  const { t } = useTranslation()
  if (!candidates.isSuccess) return <ListQueryField query={candidates}>{null}</ListQueryField>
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
