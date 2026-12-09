import { type RefetchOptions, isCancelledError, onlineManager } from '@tanstack/react-query'

import type { IDataset } from '@/services/api/dataset'

import type { DatasetFieldsValues } from './dataset-form-schema'

type DatasetDetailResult = { data?: IDataset[] }
type GetDetailQuery = () =>
  | { readonly promise: Promise<DatasetDetailResult> | undefined }
  | undefined

async function readCurrentDetail(
  refetch: (options: RefetchOptions) => Promise<DatasetDetailResult>,
  getQuery?: GetDetailQuery
): Promise<IDataset | undefined> {
  if (getQuery && !getQuery()) return

  let response = refetch({ cancelRefetch: true, throwOnError: true })
  let request = getQuery?.()?.promise
  for (;;) {
    try {
      const { data } = await response
      return !getQuery || getQuery() ? data?.[0] : undefined
    } catch (error) {
      const currentQuery = getQuery?.()
      if (getQuery && !currentQuery) return
      if (!isCancelledError(error)) throw error

      // A save can replace this read. Await its actual query promise, even if it already settled.
      const replacement = currentQuery?.promise
      if (!replacement || replacement === request) return
      request = replacement
      response = replacement
    }
  }
}

export async function loadDatasetEditValues(
  refetch: (options: RefetchOptions) => Promise<DatasetDetailResult>,
  getQuery?: GetDetailQuery
): Promise<DatasetFieldsValues | undefined> {
  if (!onlineManager.isOnline()) return

  let unsubscribe: (() => void) | undefined
  const disconnected = new Promise<undefined>((resolve) => {
    unsubscribe = onlineManager.subscribe((online) => {
      if (!online) resolve(undefined)
    })
  })
  let dataset: IDataset | undefined
  try {
    // End this attempt if the connection drops. The shared detail query can resume on reconnect.
    // The update endpoint writes the whole form, including fields the user did not touch.
    dataset = await Promise.race([disconnected, readCurrentDetail(refetch, getQuery)])
  } finally {
    unsubscribe?.()
  }
  if (!dataset) return

  return {
    datasetName: dataset.name ?? '',
    describe: dataset.describe ?? '',
    url: dataset.url ?? '',
    tags: Array.isArray(dataset.extra.tag) ? dataset.extra.tag.map((value) => ({ value })) : [],
    weburl: dataset.extra.weburl ?? '',
  }
}
