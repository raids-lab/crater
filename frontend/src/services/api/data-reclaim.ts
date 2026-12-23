import { apiV1Get, apiV1Post } from '@/services/client'
import { IResponse } from '@/services/types'

import type { IUserInfo } from './vcjob'

export interface ReclaimFilter {
  days: number
  category: '' | 'model' | 'dataset'
}

export interface ReclaimCandidate {
  datasetId: number
  downloadId?: number
  identity?: string
  batchId?: string
  state?: 'Queued' | 'Deleting' | 'CleanupFailed' | 'DownloadFailed'
  reason?: string
  detailDatasetId: number | null
  name: string
  userInfo?: IUserInfo
  category: 'model' | 'dataset'
  path: string
  version: string
  sizeBytes: number
  createdAt: string
  idleSince: string
  datasetIds: number[]
  associatedUsers?: IUserInfo[]
  associatedUserCount?: number
}

export interface ReclaimBatch {
  items: { id: number; path: string }[]
}

const base = 'admin/dataset/reclaim'

export const getReclaimCandidates = (filter: ReclaimFilter) => {
  const searchParams = new URLSearchParams({ days: String(filter.days) })
  if (filter.category) searchParams.set('category', filter.category)
  return apiV1Get<
    IResponse<{
      enabled: boolean
      storageUnavailable?: boolean
      items: ReclaimCandidate[]
      batchLimit: number
    }>
  >(`${base}/candidates`, {
    searchParams,
  })
}

export const queueReclaim = (
  filter: ReclaimFilter,
  selections: Pick<ReclaimCandidate, 'datasetId' | 'downloadId' | 'identity' | 'path' | 'version'>[]
) =>
  apiV1Post<IResponse<ReclaimBatch>>(`${base}/batches`, {
    filter: {
      ...filter,
    },
    selections,
    confirm: true,
  })

export const retryReclaim = (batchID: string, itemID: number) =>
  apiV1Post<IResponse<boolean>>(`${base}/batches/${batchID}/items/${itemID}/retry`)
