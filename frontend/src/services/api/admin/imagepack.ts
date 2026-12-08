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

import { apiV1Get, apiV1Post } from '@/services/client'
import { IPage, IResponse } from '@/services/types'

import {
  ImageBuildRemovalAction,
  ImageInfoResponse,
  KanikoDetailResponse,
  KanikoInfoResponse,
  UpdateDescription,
} from '../imagepack'

export const apiAdminImagePublicStatusChange = async (id: number) => {
  const response = await apiV1Post<IResponse<string>>('admin/images/change', id)
  return response.data
}

export const apiAdminListImagePage = (params: RemoteTableParams, signal?: AbortSignal) =>
  apiV1Get<IResponse<IPage<ImageInfoResponse>>>('admin/images/image', {
    searchParams: buildRemoteSearchParams(params),
    signal,
  })

export const apiAdminDeleteKanikoList = (idList: number[], action: ImageBuildRemovalAction) =>
  apiV1Post<IResponse<string>>('admin/images/remove', {
    idList,
    action,
  })

export const apiAdminListKanikoPage = (params: RemoteTableParams, signal?: AbortSignal) =>
  apiV1Get<IResponse<IPage<KanikoInfoResponse>>>('admin/images/kaniko', {
    searchParams: buildRemoteSearchParams(params),
    signal,
  })

export const apiAdminDeleteImageList = (idList: number[]) =>
  apiV1Post<IResponse<string>>('admin/images/deleteimage', {
    idList,
  })

export const apiAdminChangeImagePublicStatus = (id: number) =>
  apiV1Post<IResponse<string>>(`admin/images/change/${id}`)

export const apiAdminChangeImageDescription = (data: UpdateDescription) =>
  apiV1Post<IResponse<string>>('admin/images/description', data)

export const apiAdminGetKaniko = (name: string, signal?: AbortSignal) =>
  apiV1Get<IResponse<KanikoDetailResponse>>(
    `admin/images/getbyname?name=${encodeURIComponent(name)}`,
    { signal },
    'caller'
  )
