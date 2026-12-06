import {
  type QueryState,
  type RefetchOptions,
  isCancelledError,
  onlineManager,
} from '@tanstack/react-query'

import type { IDataset } from '@/services/api/dataset'

import type { DataFormSchema } from './data-create-form'

type DatasetDetailResult = { data?: IDataset[] }
type GetDetailState = () => QueryState<DatasetDetailResult> | undefined

async function readCurrentDetail(
  refetch: (options: RefetchOptions) => Promise<DatasetDetailResult>,
  getState?: GetDetailState
): Promise<DatasetDetailResult | undefined> {
  let cancelRefetch = true
  for (;;) {
    const before = getState?.()
    if (getState && !before) return
    try {
      const result = await refetch({ cancelRefetch, throwOnError: true })
      if (!getState || getState()) return result
      return
    } catch (error) {
      const current = getState?.()
      if (getState && !current) return
      if (!isCancelledError(error)) throw error
      if (!before || !current) return
      if (current.fetchStatus !== 'idle') {
        // The save started a fresh read. Join it without cancelling it again.
        cancelRefetch = false
        continue
      }
      // A replacement can settle before cancellation reaches this editor. Only use
      // a newer result so cancelling without a replacement never opens stale data.
      if (current.error && current.errorUpdateCount > before.errorUpdateCount) {
        throw current.error
      }
      if (current.dataUpdateCount > before.dataUpdateCount) return current.data
      return
    }
  }
}

export async function loadDatasetEditValues(
  refetch: (options: RefetchOptions) => Promise<DatasetDetailResult>,
  type: IDataset['type'],
  getState?: GetDetailState
): Promise<DataFormSchema | undefined> {
  if (!onlineManager.isOnline()) return

  let unsubscribe: (() => void) | undefined
  const disconnected = new Promise<undefined>((resolve) => {
    unsubscribe = onlineManager.subscribe((online) => {
      if (!online) resolve(undefined)
    })
  })
  let result: DatasetDetailResult | undefined
  try {
    // End this attempt if the connection drops. The shared detail query can resume on reconnect.
    // The update endpoint writes the whole form, including fields the user did not touch.
    result = await Promise.race([disconnected, readCurrentDetail(refetch, getState)])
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
