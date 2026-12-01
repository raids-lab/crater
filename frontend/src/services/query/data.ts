import { queryOptions } from '@tanstack/react-query'

import { apiAdminGetDatasetByID, apiGetDatasetByID } from '../api/dataset'
import { datasetDetailKey } from './dataset-detail-cache'

export const queryDataByID = (id: number) =>
  queryOptions({
    queryKey: [...datasetDetailKey(id), 'user'],
    queryFn: () => apiGetDatasetByID(id),
    select: (res) => res.data,
  })

export const queryAdminDataByID = (id: number) =>
  queryOptions({
    queryKey: [...datasetDetailKey(id), 'admin'],
    queryFn: () => apiAdminGetDatasetByID(id),
    select: (res) => res.data,
  })
