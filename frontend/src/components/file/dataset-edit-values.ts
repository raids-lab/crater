import { type RefetchOptions, onlineManager } from '@tanstack/react-query'

import type { IDataset } from '@/services/api/dataset'

import type { DataFormSchema } from './data-create-form'

export async function loadDatasetEditValues(
  refetch: (options: RefetchOptions) => Promise<{ data?: IDataset[] }>,
  type: IDataset['type']
): Promise<DataFormSchema | undefined> {
  if (!onlineManager.isOnline()) return

  let unsubscribe: (() => void) | undefined
  const disconnected = new Promise<undefined>((resolve) => {
    unsubscribe = onlineManager.subscribe((online) => {
      if (!online) resolve(undefined)
    })
  })
  let result: { data?: IDataset[] } | undefined
  try {
    // End this attempt if the connection drops. The shared detail query can resume on reconnect.
    // The update endpoint writes the whole form, including fields the user did not touch.
    result = await Promise.race([disconnected, refetch({ throwOnError: true })])
  } finally {
    unsubscribe?.()
  }
  const dataset = result?.data?.[0]
  if (!dataset) return

  return {
    datasetName: dataset.name ?? '',
    describe: dataset.describe ?? '',
    url: dataset.url ?? '',
    type,
    tags: Array.isArray(dataset.extra.tag) ? dataset.extra.tag.map((value) => ({ value })) : [],
    weburl: dataset.extra.weburl ?? '',
    ispublic: true,
    readOnly: !dataset.extra.editable,
  }
}
