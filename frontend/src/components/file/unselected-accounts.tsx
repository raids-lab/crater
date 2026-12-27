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
// i18n-processed-v1.1.0
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { DialogClose, DialogFooter } from '@/components/ui/dialog'

import { QueueDataset, apiListQueuesNotInDataset } from '@/services/api/dataset'
import {
  accountListQueryOptions,
  assertAccountListScope,
} from '@/services/query/account-list-scope'
import {
  datasetShareKey,
  invalidateDatasetLists,
  invalidateDatasetSharing,
} from '@/services/query/pagination-cache'
import { IResponse } from '@/services/types'

import SelectBox from '../custom/select-box'

interface QueueSelectProps {
  datasetId: number
  datasetType: string
  scope: string
  isCurrentScope: () => boolean
  apiShareDatasetwithQueue: (qd: QueueDataset) => Promise<IResponse<string>>
}

export default function ShareWithAccounts({
  datasetId,
  datasetType,
  scope,
  isCurrentScope,
  apiShareDatasetwithQueue,
}: QueueSelectProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [queueIds, setQueueIds] = useState<string[]>([])

  const { data: queueList } = useQuery({
    ...accountListQueryOptions(
      [...datasetShareKey(datasetId, 'account'), 'candidates', scope],
      isCurrentScope,
      (signal) => apiListQueuesNotInDataset(datasetId, signal)
    ),
    select: (res) => {
      return res.data.map((queue) => {
        return {
          value: queue.id.toString(),
          label: queue.name,
        }
      })
    },
  })

  const { mutate: shareWithQueue } = useMutation({
    mutationFn: (datasetId: number) => {
      assertAccountListScope(isCurrentScope)
      return apiShareDatasetwithQueue({
        datasetID: datasetId,
        queueIDs: queueIds.map((queue) => parseInt(queue)),
      })
    },
    onSuccess: () => {
      if (isCurrentScope()) toast.success(t('shareDatasetToQueueDialog.success'))
      void Promise.all([
        invalidateDatasetLists(queryClient, datasetType),
        invalidateDatasetSharing(queryClient, datasetId, 'account'),
      ])
      setQueueIds([])
    },
  })

  return (
    <>
      <div className="w-full">
        <SelectBox
          options={queueList ?? []}
          value={queueIds}
          inputPlaceholder={t('shareDatasetToQueueDialog.select.inputPlaceholder')}
          placeholder={t('shareDatasetToQueueDialog.select.placeholder')}
          onChange={setQueueIds}
        />
      </div>
      <DialogFooter>
        <DialogClose asChild>
          <Button variant="outline">{t('shareDatasetToQueueDialog.cancel')}</Button>
        </DialogClose>
        <DialogClose asChild>
          <Button variant="default" onClick={() => shareWithQueue(datasetId)}>
            {t('shareDatasetToQueueDialog.share')}
          </Button>
        </DialogClose>
      </DialogFooter>
    </>
  )
}
