/**
 * Copyright 2025 RAIDS Lab
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
import {
  type RemoteTableParams,
  buildRemoteSearchParams,
} from '@/components/query-table/remote-state'

import { apiV1Delete, apiV1Get, apiV1Post, apiV1Put } from '@/services/client'
import { IResponse } from '@/services/types'
import type { IPage } from '@/services/types'

import { IUserInfo, type JobLockDuration } from './vcjob'

export interface ApprovedJobLock {
  isPermanent: boolean
  durationMinutes?: number
  lockedUntil: string
}

export interface LargeFileUpload {
  fileName: string
  sizeBytes: number
  targetDir: string
  sha256?: string
}

export interface FileUploadSession {
  id: number
  status: 'Waiting' | 'Queued' | 'Uploading' | 'Verifying' | 'Completed'
  failureReason?: 'IntegrityFailed' | 'PublishFailed' | 'VerificationTimedOut'
  confirmedBytes: number
}

export interface FileUploadTask
  extends Pick<LargeFileUpload, 'fileName' | 'sizeBytes' | 'targetDir'> {
  id: number
  status: ApprovalOrder['status']
  createdAt: string
  uploadSession?: FileUploadSession
}

export interface FileUploadEvent {
  id: number
  kind: string
  confirmedBytes: number
  createdAt: string
}

export interface Content {
  approvalorderTypeID: number
  approvalorderReason: string
  approvalorderExtensionHours: number
  approvedLock?: ApprovedJobLock
  largeFileUpload?: LargeFileUpload
}

export interface ApprovalOrder {
  withdrawn?: boolean
  editable?: boolean
  id: number
  name: string
  type: string
  status: 'Pending' | 'Queued' | 'Approved' | 'Rejected' | 'Canceled'
  content: Content
  uploadSession?: FileUploadSession
  reviewNotes: string
  creatorID: number
  creator: IUserInfo
  reviewer: IUserInfo
  createdAt: string
}

export interface ApprovalOrderSummary {
  totalPending: number
  pendingJobDelay: number
  pendingDataset: number
  updatedAt: string
}
export interface ApprovalOrderReq {
  name: string
  type: string
  status: string
  approvalorderTypeID: number
  approvalorderReason: string
  approvalorderExtensionHours: number
  reviewerID?: number
  reviewNotes?: string
}

export const isLiveUploadOrder = (order?: ApprovalOrder) =>
  order?.type === 'large-file-upload' &&
  (order.status === 'Queued' ||
    order.status === 'Pending' ||
    (!!order.uploadSession && order.uploadSession.status !== 'Completed'))

export interface ApprovalOrderReviewReq {
  status: 'Approved' | 'Rejected' | 'Canceled'
  reviewNotes?: string
}

export const apiGetApprovalOrderPage = (
  params: RemoteTableParams,
  admin = false,
  signal?: AbortSignal
) => {
  return apiV1Get<IResponse<IPage<ApprovalOrder>>>(
    admin ? 'admin/approvalorder' : 'approvalorder',
    {
      searchParams: buildRemoteSearchParams(params),
      signal,
    }
  )
}
export const apiGetApprovalOrderSummary = (signal?: AbortSignal) => {
  return apiV1Get<IResponse<ApprovalOrderSummary>>('admin/approvalorder/summary', { signal })
}
export const fileUploadTasksQueryKey = ['portal', 'file-upload-tasks'] as const

export const listMyFileUploadTasks = (params: RemoteTableParams, signal?: AbortSignal) =>
  apiV1Get<IResponse<IPage<FileUploadTask>>>('approvalorder/uploads', {
    searchParams: buildRemoteSearchParams(params),
    signal,
  })

export const getFileUploadEvents = (id: number) =>
  apiV1Get<IResponse<FileUploadEvent[]>>(`approvalorder/${id}/upload-events`)
export const deleteApprovalOrder = (id: number) => {
  return apiV1Delete<IResponse<ApprovalOrder>>(`approvalorder/${id}`)
}
export const createApprovalOrder = (data: ApprovalOrderReq) => {
  return apiV1Post<IResponse<string>>('approvalorder', data)
}
export const createLargeFileUploadOrder = (
  largeFileUpload: LargeFileUpload & { sha256: string },
  reason: string
) =>
  apiV1Post<IResponse<{ id: number; status: 'Pending' | 'Queued' }>>('approvalorder', {
    type: 'large-file-upload',
    largeFileUpload,
    approvalOrderReason: reason,
  })
export const updateApprovalOrder = (id: number, data: ApprovalOrderReq) => {
  return apiV1Put<IResponse<ApprovalOrder>>(`approvalorder/${id}`, data)
}
export const reviewApprovalOrder = (id: number, data: ApprovalOrderReviewReq) => {
  return apiV1Put<IResponse<string>>(`admin/approvalorder/${id}/review`, data)
}
export const adminApproveJobOrder = (id: number, lock: JobLockDuration) =>
  apiV1Put<IResponse<{ message: string; lockMessage: string; approvedLock: ApprovedJobLock }>>(
    `admin/approvalorder/${id}/approve-and-lock`,
    { lock }
  )
export const listJobApprovalOrders = (jobName: string, includeWithdrawn = false) => {
  return apiV1Get<IResponse<ApprovalOrder[]>>(`approvalorder/name/${encodeURIComponent(jobName)}`, {
    searchParams: includeWithdrawn ? { type: 'job', includeWithdrawn: 'true' } : { type: 'job' },
  })
}
export const getApprovalOrder = (id: number) => {
  return apiV1Get<IResponse<ApprovalOrder>>(`approvalorder/${id}`)
}
export const adminGetApprovalOrder = (id: number) => {
  return apiV1Get<IResponse<ApprovalOrder>>(`admin/approvalorder/${id}`)
}
