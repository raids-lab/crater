import { queryOptions } from '@tanstack/react-query'

import {
  type DatasetDetailErrorHandling,
  apiAdminGetDatasetByID,
  apiGetDatasetByID,
} from '../api/dataset'
import { datasetDetailKey } from './dataset-detail-cache'

export const queryDataByID = (id: number, errorHandling?: DatasetDetailErrorHandling) =>
  queryOptions({
    queryKey: [...datasetDetailKey(id), 'user'],
    meta: { errorHandling },
    queryFn: ({ meta }) =>
      apiGetDatasetByID(id, meta?.errorHandling === 'caller' ? 'caller' : 'global'),
    select: (res) => res.data,
  })

export const queryAdminDataByID = (id: number, errorHandling?: DatasetDetailErrorHandling) =>
  queryOptions({
    queryKey: [...datasetDetailKey(id), 'admin'],
    meta: { errorHandling },
    queryFn: ({ meta }) =>
      apiAdminGetDatasetByID(id, meta?.errorHandling === 'caller' ? 'caller' : 'global'),
    select: (res) => res.data,
  })
