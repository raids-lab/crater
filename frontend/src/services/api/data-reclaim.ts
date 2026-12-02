import { apiV1Get, apiV1Post } from '@/services/client'
import { IResponse } from '@/services/types'

import type { IUserInfo } from './vcjob'

export interface ReclaimFilter {
  days: number
  category: '' | 'model' | 'dataset'
  createdBefore: string
}

export interface ReclaimCandidate {
  datasetId: number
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

export interface ReclaimBatchHeader {
  id: string
  userId: number
  createdAt: string
  operator: IUserInfo | null
}

export interface ReclaimBatchPage {
  items: ReclaimBatchHeader[]
  nextCursor?: string
}

export interface ReclaimBatch extends ReclaimBatchHeader {
  skippedCount?: number
  items: {
    id: number
    detailDatasetId?: number
    name: string
    sizeBytes: number
    ownerId?: number
    owner: IUserInfo | null
    path: string
    state: 'Queued' | 'Deleting' | 'Deleted' | 'Skipped' | 'CleanupFailed'
    reason?: string
    attempts: number
    nextAttemptAt?: string
  }[]
}

const base = 'admin/dataset/reclaim'

export const getReclaimCandidates = (filter: ReclaimFilter) => {
  const searchParams = new URLSearchParams({ days: String(filter.days) })
  if (filter.category) searchParams.set('category', filter.category)
  if (filter.createdBefore) searchParams.set('createdBefore', filter.createdBefore)
  return apiV1Get<IResponse<{ enabled: boolean; items: ReclaimCandidate[]; batchLimit: number }>>(
    `${base}/candidates`,
    {
      searchParams,
    }
  )
}

export const getReclaimBatches = (before: string) =>
  apiV1Get<IResponse<ReclaimBatchPage>>(`${base}/batches`, { searchParams: { before } })

export const getReclaimBatch = (batchID: string) =>
  apiV1Get<IResponse<ReclaimBatch>>(`${base}/batches/${batchID}`)

export const queueReclaim = (
  filter: ReclaimFilter,
  selections: Pick<ReclaimCandidate, 'datasetId' | 'path' | 'version'>[]
) =>
  apiV1Post<IResponse<ReclaimBatch>>(`${base}/batches`, {
    filter: {
      ...filter,
      createdBefore: filter.createdBefore ? `${filter.createdBefore}T00:00:00Z` : null,
    },
    selections,
    confirm: true,
  })

export const retryReclaim = (batchID: string, itemID: number) =>
  apiV1Post<IResponse<boolean>>(`${base}/batches/${batchID}/items/${itemID}/retry`)
