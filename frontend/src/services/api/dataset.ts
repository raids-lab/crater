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

import { apiClient, apiRequest, apiV1Delete, apiV1Get, apiV1Post } from '@/services/client'
import { OK } from '@/services/error_code'
import { IPage, IResponse } from '@/services/types'

import { IUserAttributes } from './admin/user'
import { IUserInfo } from './vcjob'

export interface Extra {
  tag: string[]
  weburl: string
  editable: boolean
}

export interface IDataset {
  id: number
  name: string
  url: string
  describe: string
  createdAt: string
  updatedAt: string
  sourceUpdatedAt?: string
  type: 'model' | 'dataset' | 'sharefile'
  mountCount: number
  sizeBytes: number
  downloadCount: number
  likes: number
  source: string
  organization: string
  organizationUrl: string
  displayName: string
  readme: string
  license: string
  task: string
  library: string
  modelType: string
  parameterCount: number
  sourcePrivate: boolean
  sourceGated: boolean
  loginRequired: boolean
  sourceCreatedAt?: string
  extra: Extra
  userInfo: IUserInfo
}

export interface DatasetListParams {
  page: number
  pageSize: number
  search: string
  owner: 'all' | 'mine' | 'others'
  sort: 'createdAt' | '-createdAt' | 'updatedAt' | '-updatedAt' | 'mountCount' | '-mountCount'
  type: IDataset['type'] | ''
}

export interface UserDataset {
  datasetID: number
  userIDs: number[]
}

export interface QueueDataset {
  queueIDs: number[]
  datasetID: number
}

export interface DatasetReq {
  describe: string
  name: string
  url: string
  type: string
  tags: string[]
  weburl: string
  ispublic: boolean
  editable: boolean
}

export interface DatasetRenameReq {
  datasetID: number
  name: string
}

export interface UserDatasetResp {
  id: number
  name: string
  isowner: boolean
}
export interface QueueDatasetGetResp {
  id: number
  name: string
}

export interface cancelSharedUserResp {
  datasetID: number
  userID: number
}
export interface cancelSharedQueueResp {
  datasetID: number
  queueID: number
}
export const apiGetDataset = (signal?: AbortSignal, type: DatasetListParams['type'] = '') =>
  // Mount selection and local model grouping both need the complete authorized collection.
  apiV1Get<IResponse<IDataset[]>>('dataset/mydataset', {
    searchParams: { sort: '-createdAt', type },
    signal,
  })

export const apiGetDatasetPaged = (params: DatasetListParams, signal?: AbortSignal) => {
  const searchParams = new URLSearchParams({
    page: String(params.page),
    page_size: String(params.pageSize),
    owner: params.owner,
    sort: params.sort,
    type: params.type,
  })
  const search = params.search.trim()
  if (search) {
    searchParams.set('search', search)
  }

  return apiV1Get<IResponse<IPage<IDataset>>>('dataset/mydataset', {
    searchParams,
    signal,
  })
}

//因为table表单的query必须要返回数组，实际上数组里只有一个数据集的数据
export const apiGetDatasetByID = (datasetID: number, signal: AbortSignal) =>
  apiRequest(
    () => apiClient.get(`v1/dataset/detail/${datasetID}`, { signal }).json<IResponse<IDataset[]>>(),
    undefined,
    'caller'
  )

export const apiAdminGetDatasetPaged = (params: RemoteTableParams, signal?: AbortSignal) =>
  apiV1Get<IResponse<IPage<IDataset>>>('admin/dataset/alldataset', {
    searchParams: buildRemoteSearchParams(params),
    signal,
  })

export const apiShareDatasetwithUser = (ud: UserDataset) =>
  apiV1Post<IResponse<string>>('dataset/share/user', ud)

export const apiShareDatasetwithQueue = (qd: QueueDataset) =>
  apiV1Post<IResponse<string>>('dataset/share/queue', qd)

export const apiDatasetCreate = (dataset: DatasetReq) =>
  apiV1Post<IResponse<string>>('dataset/create', dataset)

export const apiDatasetDelete = (datasetID: number) =>
  apiV1Delete<IResponse<string>>(`dataset/delete/${datasetID}`)

export const apiDatasetRename = (drr: DatasetRenameReq) =>
  apiV1Post<IResponse<string>>('dataset/rename', drr)

export const apiAdminShareDatasetwithUser = (ud: UserDataset) =>
  apiV1Post<IResponse<string>>('admin/dataset/share/user', ud)

export const apiAdminShareDatasetwithQueue = (qd: QueueDataset) =>
  apiV1Post<IResponse<string>>('admin/dataset/share/queue', qd)

export const apiListUsersNotInDataset = (datasetID: number, signal?: AbortSignal) =>
  apiV1Get<IResponse<IUserAttributes[]>>(`dataset/${datasetID}/usersNotIn`, { signal })

export const apiListQueuesNotInDataset = (datasetID: number, signal?: AbortSignal) =>
  apiV1Get<IResponse<QueueDatasetGetResp[]>>(`dataset/${datasetID}/queuesNotIn`, { signal })
export const apiListUsersInDataset = (datasetID: number, signal?: AbortSignal) =>
  apiV1Get<IResponse<UserDatasetResp[]>>(`dataset/${datasetID}/usersIn`, { signal })

export const apiListQueuesInDataset = (datasetID: number, signal?: AbortSignal) =>
  apiV1Get<IResponse<QueueDatasetGetResp[]>>(`dataset/${datasetID}/queuesIn`, { signal })

export const apiCancelShareWithUser = (CSU: cancelSharedUserResp) =>
  apiV1Post<IResponse<string>>('dataset/cancelshare/user', CSU)

export const apiCancelShareWithQueue = (CSQ: cancelSharedQueueResp) =>
  apiV1Post<IResponse<string>>('dataset/cancelshare/queue', CSQ)

export const apiAdminCancelShareWithUser = (CSU: cancelSharedUserResp) =>
  apiV1Post<IResponse<string>>('admin/dataset/cancelshare/user', CSU)

export const apiAdminCancelShareWithQueue = (CSQ: cancelSharedQueueResp) =>
  apiV1Post<IResponse<string>>('admin/dataset/cancelshare/queue', CSQ)

interface DatasetUpdateReq {
  datasetID: number
  describe: string
  name: string
  selectedUrl?: string
  tags: string[]
  weburl: string
}

export const apiDatasetUpdate = async (dataset: DatasetUpdateReq) => {
  const response = await apiRequest(
    () => apiClient.post('v1/dataset/update', { json: dataset }).json<IResponse<string>>(),
    undefined,
    'caller'
  )
  if (response.code !== OK) throw new Error(response.msg)
  return response
}

export interface ResourcePathPolicy {
  blockedPaths: string[]
}
export const apiGetResourcePathPolicy = () =>
  apiV1Get<IResponse<ResourcePathPolicy>>('dataset/path-policy')
