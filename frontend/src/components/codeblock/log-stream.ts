/**
 * Copyright 2026 The Crater Project Team, RAIDS-Lab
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

export const DEFAULT_TAIL_LINES = 500
export const MAX_STREAM_LINES = 5000
export const MAX_STREAM_CHARS = 2 * 1024 * 1024
export const STREAM_FLUSH_INTERVAL_MS = 100
export const STREAM_YIELD_BUDGET_MS = 16
const DECODE_SLICE_BYTES = 16 * 1024
// The server splits exceptionally long lines into at most 6 MiB per Base64 frame.
const MAX_ENCODED_FRAME = 8 * 1024 * 1024

const utf8Decoder = new TextDecoder('utf-8')

export function decodeBase64ToUtf8(base64: string): string {
  const binaryString = atob(base64)
  const bytes = new Uint8Array(binaryString.length)
  for (let i = 0; i < binaryString.length; i++) {
    bytes[i] = binaryString.charCodeAt(i)
  }
  return utf8Decoder.decode(bytes)
}

export function buildLogStreamUrl(
  namespace: string,
  podName: string,
  containerName: string,
  options: {
    timestamps: boolean
    tailLines?: number
  }
): string {
  const baseUrl = `v1/namespaces/${namespace}/pods/${podName}/containers/${containerName}/log/stream`
  const params = new URLSearchParams({
    timestamps: options.timestamps.toString(),
  })
  const tailLines = options.tailLines ?? DEFAULT_TAIL_LINES
  const limit = Number.isSafeInteger(tailLines) && tailLines > 0 ? tailLines : DEFAULT_TAIL_LINES
  params.set('tailLines', Math.min(limit, MAX_STREAM_LINES).toString())
  return `${baseUrl}?${params}`
}

export interface LogStreamBufferOptions {
  maxLines?: number
  maxChars?: number
}

/**
 * Bounded O(1)-amortized ring-like buffer for streaming log lines.
 * Caps both line count and total character length so long-running or
 * high-throughput streams cannot exhaust browser memory or freeze layout.
 */
export class LogStreamBuffer {
  private readonly maxLines: number
  private readonly maxChars: number
  private lines: string[] = []
  private head = 0
  private totalChars = 0
  private dirty = false
  private cachedText = ''

  constructor(options: LogStreamBufferOptions = {}) {
    this.maxLines = Math.max(1, options.maxLines ?? MAX_STREAM_LINES)
    this.maxChars = Math.max(1, options.maxChars ?? MAX_STREAM_CHARS)
  }

  get lineCount(): number {
    return this.lines.length - this.head
  }

  get charCount(): number {
    return this.totalChars
  }

  append(newLines: readonly string[]): boolean {
    if (newLines.length === 0) {
      return false
    }

    // Fast path: if a single batch already exceeds maxLines, discard prior lines
    // and only process the trailing window.
    const startIndex = newLines.length >= this.maxLines ? newLines.length - this.maxLines : 0
    if (newLines.length >= this.maxLines) {
      this.lines = []
      this.head = 0
      this.totalChars = 0
    }

    for (let i = startIndex; i < newLines.length; i++) {
      let line = newLines[i]
      if (line.length > this.maxChars) {
        line = line.slice(-this.maxChars)
        if (line.charCodeAt(0) >= 0xdc00 && line.charCodeAt(0) <= 0xdfff) line = line.slice(1)
      }
      this.lines.push(line)
      this.totalChars += line.length
    }

    this.evictOverflow()
    this.dirty = true
    return true
  }

  getText(): string {
    if (!this.dirty) {
      return this.cachedText
    }
    this.cachedText = this.lines.join('')
    this.dirty = false
    return this.cachedText
  }

  clear(): void {
    this.lines = []
    this.head = 0
    this.totalChars = 0
    this.cachedText = ''
    this.dirty = false
  }

  private evictOverflow(): void {
    while (
      this.lines.length - this.head > this.maxLines ||
      (this.totalChars > this.maxChars && this.lines.length - this.head > 1)
    ) {
      this.totalChars -= this.lines[this.head].length
      this.lines[this.head] = ''
      this.head++
    }

    if (this.head >= 1024 && this.head * 2 >= this.lines.length) {
      this.lines = this.lines.slice(this.head)
      this.head = 0
    }
  }
}

export interface LogStreamFramingOptions {
  onDecodeError?: (error: unknown, rawLine: string) => void
}

/**
 * Decodes chunked newline-delimited Base64 log streams into UTF-8 log lines,
 * preserving incomplete lines across ReadableStream chunk boundaries.
 */
export class LogStreamFramingDecoder {
  private readonly chunkDecoder = new TextDecoder('utf-8')
  private readonly onDecodeError?: (error: unknown, rawLine: string) => void
  private remainder = ''
  private skipping = false

  constructor(options: LogStreamFramingOptions = {}) {
    this.onDecodeError = options.onDecodeError
  }

  push(chunk: Uint8Array): string[] {
    return this.decodeLines(this.chunkDecoder.decode(chunk, { stream: true }))
  }

  flush(): string[] {
    return this.decodeLines(this.chunkDecoder.decode() + '\n')
  }

  private decodeLines(chunk: string): string[] {
    const decoded: string[] = []
    // Search only new bytes. Rescanning the whole remainder is quadratic on long lines.
    const parts = chunk.split('\n')
    for (let i = 0; i < parts.length; i++) {
      const complete = i < parts.length - 1
      if (!this.skipping && this.remainder.length + parts[i].length > MAX_ENCODED_FRAME) {
        this.onDecodeError?.(new RangeError('Log frame too large'), '')
        this.remainder = ''
        this.skipping = true
      }
      if (this.skipping) {
        if (complete) this.skipping = false
        continue
      }
      this.remainder += parts[i]
      if (!complete) break
      const rawLine = this.remainder
      this.remainder = ''
      const trimmed = rawLine.trim()
      if (!trimmed) {
        continue
      }
      try {
        decoded.push(decodeBase64ToUtf8(trimmed))
      } catch (error) {
        this.onDecodeError?.(error, rawLine)
      }
    }
    return decoded
  }
}

/** Each reader owns its timer and decoder. No queued work survives cancellation. */
export async function readLogStream(
  reader: ReadableStreamDefaultReader<Uint8Array>,
  signal: AbortSignal,
  publish: (text: string) => void,
  onDecodeError?: (error: unknown) => void
) {
  const decoder = new LogStreamFramingDecoder({ onDecodeError })
  const buffer = new LogStreamBuffer()
  let timer: ReturnType<typeof setTimeout> | undefined
  let lastFlush = -Infinity
  const flush = () => {
    clearTimeout(timer)
    timer = undefined
    if (!signal.aborted) {
      lastFlush = performance.now()
      publish(buffer.getText())
    }
  }
  const cancel = () => {
    clearTimeout(timer)
    void reader.cancel().catch(() => {})
  }
  signal.addEventListener('abort', cancel, { once: true })
  try {
    if (signal.aborted) return cancel()
    let sliceStart = performance.now()
    while (!signal.aborted) {
      const { value, done } = await reader.read()
      if (signal.aborted) return
      if (done) {
        if (buffer.append(decoder.flush()) || timer !== undefined) flush()
        return
      }
      // A single read can contain a whole history burst. Yield inside it as well.
      for (let offset = 0; offset < value.length; offset += DECODE_SLICE_BYTES) {
        const chunk = value.subarray(offset, offset + DECODE_SLICE_BYTES)
        if (buffer.append(decoder.push(chunk))) {
          const delay = STREAM_FLUSH_INTERVAL_MS - (performance.now() - lastFlush)
          if (delay <= 0) flush()
          else timer ??= setTimeout(flush, delay)
        }
        if (performance.now() - sliceStart >= STREAM_YIELD_BUDGET_MS) {
          await new Promise<void>((resolve) => setTimeout(resolve, 0))
          if (signal.aborted) return
          sliceStart = performance.now()
        }
      }
    }
  } finally {
    signal.removeEventListener('abort', cancel)
    if (!signal.aborted) cancel()
    reader.releaseLock()
  }
}
