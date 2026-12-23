// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import assert from 'node:assert/strict'
import test from 'node:test'

import {
  DEFAULT_TAIL_LINES,
  LogStreamBuffer,
  LogStreamFramingDecoder,
  MAX_STREAM_CHARS,
  MAX_STREAM_LINES,
  STREAM_FLUSH_INTERVAL_MS,
  buildLogStreamUrl,
  decodeBase64ToUtf8,
  readLogStream,
} from '../src/components/codeblock/log-stream.ts'

const encodeLine = (text) => Buffer.from(text, 'utf8').toString('base64')

test('buildLogStreamUrl includes tailLines by default and caps at MAX_STREAM_LINES', () => {
  const defaultUrl = buildLogStreamUrl('crater-workspace', 'qwen3-pod', 'vllm', {
    timestamps: false,
  })
  assert.equal(
    defaultUrl,
    `v1/namespaces/crater-workspace/pods/qwen3-pod/containers/vllm/log/stream?timestamps=false&tailLines=${DEFAULT_TAIL_LINES}`
  )

  const cappedUrl = buildLogStreamUrl('crater-workspace', 'qwen3-pod', 'vllm', {
    timestamps: true,
    tailLines: MAX_STREAM_LINES * 4,
  })
  assert.equal(
    cappedUrl,
    `v1/namespaces/crater-workspace/pods/qwen3-pod/containers/vllm/log/stream?timestamps=true&tailLines=${MAX_STREAM_LINES}`
  )
})

test('decodeBase64ToUtf8 decodes ASCII and multi-byte UTF-8 text', () => {
  const original = 'INFO: 10.10.36.5 - "GET /health HTTP/1.1" 200 OK · 中文日志\n'
  assert.equal(decodeBase64ToUtf8(encodeLine(original)), original)
})

test('invalid UI tail limits cannot accidentally request the entire history', () => {
  for (const tailLines of [-1, 0, NaN, Infinity, 0.5]) {
    const url = buildLogStreamUrl('ns', 'pod', 'container', { timestamps: false, tailLines })
    assert.equal(new URL(url, 'https://example.invalid').searchParams.get('tailLines'), '500')
  }
})

test('an unterminated oversized frame is rejected once and the next valid frame survives', () => {
  const errors = []
  const decoder = new LogStreamFramingDecoder({ onDecodeError: (err) => errors.push(err) })
  const chunk = new TextEncoder().encode('A'.repeat(64 * 1024))
  for (let i = 0; i < 160; i++) assert.deepEqual(decoder.push(chunk), [])
  assert.equal(errors.length, 1)
  assert.deepEqual(decoder.push(new TextEncoder().encode('\n' + encodeLine('ok\n') + '\n')), [
    'ok\n',
  ])
  assert.deepEqual(decoder.flush(), [])
})

test('LogStreamBuffer caps line count and character budget while preserving newest lines', () => {
  const buf = new LogStreamBuffer({ maxLines: 3, maxChars: 20 })
  buf.append(['line1\n', 'line2\n', 'line3\n', 'line4\n'])
  assert.equal(buf.lineCount, 3)
  assert.equal(buf.getText(), 'line2\nline3\nline4\n')

  // Enforce maxChars even when lineCount <= maxLines
  buf.append(['123456789012345\n'])
  assert.ok(buf.charCount <= 20)
  assert.equal(buf.getText(), '123456789012345\n')

  // Oversized single line is truncated to trailing maxChars
  buf.append(['abcdefghijklmnopqrstuvwxyz'])
  assert.equal(buf.lineCount, 1)
  assert.equal(buf.getText(), 'ghijklmnopqrstuvwxyz')

  buf.clear()
  assert.equal(buf.lineCount, 0)
  assert.equal(buf.charCount, 0)
  assert.equal(buf.getText(), '')
})

test('LogStreamBuffer handles large bursts efficiently in bounded memory', () => {
  const buf = new LogStreamBuffer({ maxLines: 500 })
  const batch = Array.from({ length: 50000 }, (_, i) => `INFO: line-${i}\n`)
  const start = performance.now()
  buf.append(batch)
  const text = buf.getText()
  const elapsedMs = performance.now() - start

  assert.equal(buf.lineCount, 500)
  assert.ok(text.startsWith('INFO: line-49500\n'))
  assert.ok(text.endsWith('INFO: line-49999\n'))
  assert.ok(elapsedMs < 500, `expected fast burst append, took ${elapsedMs}ms`)
})

test('LogStreamFramingDecoder handles split chunks, flush remainder, and invalid lines', () => {
  const errors = []
  const decoder = new LogStreamFramingDecoder({
    onDecodeError: (error, rawLine) => errors.push({ error, rawLine }),
  })

  const payload = `${encodeLine('第一行\n')}\n!!!not-base64!!!\n${encodeLine('second line\n')}\n${encodeLine('trailing')}`
  const bytes = new TextEncoder().encode(payload)

  // Feed in tiny 5-byte chunks to split base64 lines mid-frame
  const decoded = []
  for (let offset = 0; offset < bytes.length; offset += 5) {
    decoded.push(...decoder.push(bytes.slice(offset, offset + 5)))
  }
  decoded.push(...decoder.flush())

  assert.deepEqual(decoded, ['第一行\n', 'second line\n', 'trailing'])
  assert.equal(errors.length, 1)
  assert.equal(errors[0].rawLine, '!!!not-base64!!!')
})

test('a single 100,000-frame read yields to the event loop and preserves the final window', async (t) => {
  const frames = Array.from({ length: 100000 }, (_, i) => encodeLine('line-' + i + '\n'))
  const chunk = new TextEncoder().encode(frames.join('\n'))
  const stream = new ReadableStream({
    start(controller) {
      controller.enqueue(chunk)
      controller.close()
    },
  })
  let now = 0
  t.mock.method(performance, 'now', () => (now += 1))
  let eventLoopTurns = 0
  const heartbeat = setInterval(() => eventLoopTurns++, 1)
  t.after(() => clearInterval(heartbeat))
  const updates = []
  await readLogStream(stream.getReader(), new AbortController().signal, (text) =>
    updates.push(text)
  )
  assert.ok(eventLoopTurns > 0)
  assert.ok(updates.length < 10)
  assert.ok(updates[0].startsWith('line-0\n'))
  const final = updates.at(-1)
  assert.ok(final.startsWith('line-95000\n'))
  assert.ok(final.endsWith('line-99999\n'))
  assert.equal(final.trimEnd().split('\n').length, MAX_STREAM_LINES)
  assert.equal(stream.locked, false)
})

test('idle streams flush trailing frames once and never publish after abort', async (t) => {
  t.mock.method(performance, 'now', () => 0)
  t.mock.timers.enable({ apis: ['setTimeout'] })
  let source,
    cancelled = 0
  const stream = new ReadableStream({
    start(controller) {
      source = controller
    },
    cancel() {
      cancelled++
    },
  })
  const send = (line) => source.enqueue(new TextEncoder().encode(encodeLine(line) + '\n'))
  const updates = []
  const controller = new AbortController()
  const done = readLogStream(stream.getReader(), controller.signal, (text) => updates.push(text))
  send('one\n')
  send('two\n')
  send('three\n')
  await new Promise(setImmediate)
  assert.deepEqual(updates, ['one\n'])
  t.mock.timers.tick(STREAM_FLUSH_INTERVAL_MS)
  assert.deepEqual(updates, ['one\n', 'one\ntwo\nthree\n'])
  send('stale\n')
  await new Promise(setImmediate)
  controller.abort()
  await done
  t.mock.timers.tick(STREAM_FLUSH_INTERVAL_MS)
  assert.equal(cancelled, 1)
  assert.equal(updates.length, 2)
  assert.equal(stream.locked, false)
})

test('character eviction drops old entries and does not leave a broken surrogate pair', () => {
  const buf = new LogStreamBuffer()
  const line = 'x'.repeat(MAX_STREAM_CHARS / 2 + 1)
  for (let i = 0; i < 50; i++) buf.append([line])
  assert.equal(buf.getText(), line)
  assert.equal(buf.lineCount, 1)
  buf.append(['📓' + 'z'.repeat(MAX_STREAM_CHARS - 1)])
  assert.equal(buf.charCount, MAX_STREAM_CHARS - 1)
  assert.ok(buf.getText().startsWith('z'))
})
