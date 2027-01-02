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
import { CancelledError, queryOptions } from '@tanstack/react-query'
import { getDefaultStore } from 'jotai'

import { apiAdminGetKaniko } from '@/services/api/admin/imagepack'
import { ImageInfoResponse, apiUserGetKaniko } from '@/services/api/imagepack'
import { JobType, apiJTaskImageList } from '@/services/api/vcjob'

import { atomUserContext } from '@/utils/store'

export const buildDetailKey = (name: string, isAdmin: boolean, account?: string) =>
  [
    'imagepack',
    'get',
    isAdmin ? 'admin' : 'user',
    isAdmin ? null : (account ?? null),
    name,
  ] as const

export const queryBuildDetail = (name: string, isAdmin: boolean, account?: string) =>
  queryOptions({
    queryKey: buildDetailKey(name, isAdmin, account),
    queryFn: async ({ signal }) => {
      if (isAdmin) return apiAdminGetKaniko(name)

      const store = getDefaultStore()
      const context = store.get(atomUserContext)
      // Account switching can refetch the old query before React observes the new key.
      if (!account || context?.queue !== account) throw new CancelledError({ revert: true })

      const response = await apiUserGetKaniko(name, signal)
      if (store.get(atomUserContext) !== context) throw new CancelledError({ revert: true })
      return response
    },
    select: (res) => res.data,
    enabled: !!name && (isAdmin || !!account),
    retry: false,
    staleTime: 0,
  })

export const queryBaseImages = (type: JobType = JobType.Jupyter) => {
  return queryOptions({
    queryKey: ['images', type],
    queryFn: () => apiJTaskImageList(type),
    select: (res) => {
      // /available is newest first. Keep that display row, but do not let its
      // architecture hint override another registration for the same reference.
      // Empty hints are selectable: the job handler resolves the current tag.
      const images = new Map<string, ImageInfoResponse>()
      for (const image of res.data.images) {
        if (!image?.imageLink || !image.userInfo) continue
        const archs = [...new Set(image.archs ?? [])].sort()
        const existing = images.get(image.imageLink)
        if (existing) {
          if (
            existing.archs.length !== archs.length ||
            archs.some((a, i) => a !== existing.archs[i])
          ) {
            existing.archs = []
          }
        } else {
          images.set(image.imageLink, { ...image, archs })
        }
      }
      return Array.from(images.values(), (image) => {
        const description = image.description || image.imageLink
        return {
          value: image.imageLink,
          label: `${description} (${image.imageLink}) [${image.userInfo.nickname} ${image.userInfo.username}]`,
          selectedLabel: description,
          detail: image,
          tags: image.tags,
        }
      })
    },
  })
}
