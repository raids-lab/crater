import { queryOptions } from '@tanstack/react-query'

import { apiGetDatasetByID } from '../api/dataset'
import { accountListQueryOptions } from './account-list-scope'
import {
  datasetDetailKey,
  readDatasetDetail,
  shouldRetryDatasetDetail,
} from './dataset-detail-cache'

export const queryDatasetDetail = (
  id: number,
  role: 'admin' | 'user',
  scope: string,
  isCurrentScope: () => boolean
) =>
  queryOptions({
    ...accountListQueryOptions([...datasetDetailKey(id), role, scope], isCurrentScope, (signal) =>
      readDatasetDetail(() => apiGetDatasetByID(id, signal))
    ),
    select: (response) => response.data,
    refetchOnMount: 'always',
    retry: shouldRetryDatasetDetail,
  })
