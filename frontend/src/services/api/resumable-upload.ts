import { sha256 } from '@noble/hashes/sha2'
import { bytesToHex } from '@noble/hashes/utils'

import { apiClient } from '@/services/client'
import type { IResponse } from '@/services/types'

import type { FileUploadSession } from './approvalorder'

type UploadState = FileUploadSession & { chunkSize: number }

const uploadPath = (id: number) => `ss/resumable-upload/${id}`

const postQueueAction = (id: number, action: 'start' | 'pause', signal?: AbortSignal) =>
  apiClient.post(`${uploadPath(id)}/${action}`, { signal, retry: 0 }).json<IResponse<UploadState>>()

export const pauseUpload = (id: number) => postQueueAction(id, 'pause')

const waitForQueueUpdate = (signal: AbortSignal) =>
  new Promise<void>((resolve, reject) => {
    const stop = () => {
      window.clearTimeout(timer)
      reject(signal.reason)
    }
    const timer = window.setTimeout(() => {
      signal.removeEventListener('abort', stop)
      resolve()
    }, 2_000)
    if (signal.aborted) stop()
    else signal.addEventListener('abort', stop, { once: true })
  })

export async function waitForUploadSlot(
  id: number,
  signal: AbortSignal,
  onUpdate: (state: UploadState) => void
) {
  while (true) {
    const { data } = await postQueueAction(id, 'start', signal)
    onUpdate(data)
    if (data.status !== 'Queued') return data
    await waitForQueueUpdate(signal)
  }
}

// Each chunk renews on commit. The heartbeat covers time spent sending through a
// buffering proxy and never turns a paused or expired session back into an upload.
export function keepUploadLease(id: number) {
  const controller = new AbortController()
  let timer: number
  const schedule = () => {
    timer = window.setTimeout(() => {
      void apiClient
        .post(`${uploadPath(id)}/heartbeat`, { signal: controller.signal, retry: 0 })
        .catch(() => undefined)
        .finally(() => {
          if (!controller.signal.aborted) schedule()
        })
    }, 20_000)
  }
  schedule()
  return () => {
    controller.abort()
    window.clearTimeout(timer)
  }
}

export const getUploadState = (id: number, signal: AbortSignal) =>
  apiClient.get(uploadPath(id), { signal, retry: 0 }).json<IResponse<UploadState>>()

export const uploadFileChunk = (id: number, offset: number, chunk: Blob, signal: AbortSignal) =>
  apiClient
    .post(`${uploadPath(id)}/chunk`, {
      searchParams: { offset },
      body: chunk,
      headers: { 'Content-Type': 'application/octet-stream' },
      signal,
      retry: 0,
      timeout: false,
    })
    .json<IResponse<UploadState>>()

export const finishUpload = (id: number, signal: AbortSignal) =>
  apiClient
    .post(`${uploadPath(id)}/complete`, { signal, retry: 0, timeout: false })
    .json<IResponse<UploadState>>()

export async function hashUploadFile(
  file: File,
  onProgress: (percent: number) => void,
  signal?: AbortSignal
) {
  const digest = sha256.create()
  const readSize = 4 * 1024 * 1024
  for (let offset = 0; offset < file.size; offset += readSize) {
    signal?.throwIfAborted()
    const end = Math.min(file.size, offset + readSize)
    const bytes = await file.slice(offset, end).arrayBuffer()
    signal?.throwIfAborted()
    digest.update(new Uint8Array(bytes))
    onProgress(Math.floor((100 * end) / file.size))
  }
  signal?.throwIfAborted()
  return bytesToHex(digest.digest())
}
