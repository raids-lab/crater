import { sha256 } from '@noble/hashes/sha2'
import { bytesToHex } from '@noble/hashes/utils'

import { apiClient } from '@/services/client'
import type { IResponse } from '@/services/types'

import type { FileUploadSession } from './approvalorder'

type UploadState = FileUploadSession & { chunkSize: number }

const uploadPath = (id: number) => `ss/resumable-upload/${id}`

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
