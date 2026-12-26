// Copyright 2026 The Crater Project Team, RAIDS-Lab
import assert from 'node:assert/strict'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'

import {
  findElement,
  logCardHarness,
  logOptions,
  observedHook,
  pod,
  queryClient,
  running,
  terminated,
} from './helpers/pod-logs.mjs'

test('switching containers aborts the stream even after a replaced connection completes', async () => {
  const streams = []
  const card = logCardHarness({
    useQuery: () => ({}),
    apiClient: {
      get: (url, { signal }) => new Promise((resolve) => streams.push({ url, signal, resolve })),
    },
  })
  const other = { ...running, name: 'sidecar' }
  assert.notEqual(card.element(running).key, card.element(other).key)
  card.render(running)
  const start = () =>
    findElement(
      card.render(running),
      (props) => props.tooltipContent === 'jobs.logs.startStream'
    ).props.onClick()
  const startStream = findElement(
    card.render(running),
    (props) => props.tooltipContent === 'jobs.logs.startStream'
  ).props.onClick
  const first = start()
  const second = startStream()
  assert.ok(streams[0].signal.aborted)
  streams[0].resolve(new Response('old stream'))
  await first
  assert.ok(!streams[1].signal.aborted)

  card.unmount()
  assert.ok(streams[1].signal.aborted)
  streams[1].resolve(new Response('replaced stream'))
  await second
})

test('live logs append in batches, retain output at EOF and respect pause and resume', async () => {
  let stream
  let scrolls = 0
  const card = logCardHarness({
    useQuery: () => ({}),
    apiClient: {
      get: async () =>
        new Response(new ReadableStream({ start: (controller) => (stream = controller) })),
    },
  })
  const first = card.render(running)
  first.props.children[0].props.children[0].props.ref.current = {
    scrollIntoView: () => {
      scrolls += 1
    },
  }
  const button = (key) => findElement(card.render(running), (props) => props.tooltipContent === key)
  const connection = button('jobs.logs.startStream').props.onClick()
  await setImmediate()

  const encoder = new TextEncoder()
  stream.enqueue(encoder.encode('Zmlyc3QK\nc2Vjb25kCg==\n'))
  await setImmediate()
  assert.ok(findElement(card.render(running), (props) => props.children === 'first\nsecond\n'))
  button('jobs.logs.pauseScroll').props.onClick()
  card.render(running)
  const pausedScrolls = scrolls
  stream.enqueue(encoder.encode('dGhpcmQ=\n'))
  await setImmediate()
  assert.ok(findElement(card.render(running), (props) => props.children === 'first\nsecond\nthird'))
  assert.equal(scrolls, pausedScrolls)

  button('jobs.logs.resumeScroll').props.onClick()
  assert.ok(findElement(card.render(running), (props) => props.children === 'first\nsecond\nthird'))
  assert.ok(scrolls > pausedScrolls)
  stream.close()
  await connection
  assert.ok(findElement(card.render(running), (props) => props.children === 'first\nsecond\nthird'))
})

test('the final snapshot replaces stopped live output when it contains new logs', async (t) => {
  const client = queryClient(t)
  let container = running
  let completeFinalRead
  const options = logOptions({
    apiGetPodContainers: async () => ({ data: { containers: [container] } }),
    apiGetPodContainerLog: async () => {
      if (container === running) return { data: btoa('first\n') }
      return new Promise((resolve) => {
        completeFinalRead = resolve
      })
    },
  })
  const containers = options.podContainersQueryOptions(pod.namespace, pod.name)
  client.setQueryData(containers.queryKey, { data: { containers: [running] } })
  const card = logCardHarness({
    client,
    options,
    useQuery: observedHook(t, client),
    apiClient: {
      get: async (_url, { signal }) =>
        new Response(
          new ReadableStream({
            start(controller) {
              controller.enqueue(new TextEncoder().encode(btoa('first\nlive\n') + '\n'))
              signal.addEventListener('abort', () => controller.close(), { once: true })
            },
          })
        ),
    },
  })
  const render = () => card.render(container)
  const button = (key) => findElement(render(), (props) => props.tooltipContent === key)
  const live = button('jobs.logs.startStream').props.onClick()
  await setImmediate()
  button('jobs.logs.stopStream').props.onClick()
  await live

  container = terminated
  client.setQueryData(containers.queryKey, { data: { containers: [terminated] } })
  render()
  await setImmediate()
  assert.ok(findElement(render(), (props) => props.children === 'first\nlive\n'))
  assert.equal(typeof completeFinalRead, 'function')

  completeFinalRead({ data: btoa('first\nlive\nfinal\n') })
  await setImmediate()
  assert.ok(findElement(render(), (props) => props.children === 'first\nlive\nfinal\n'))
})

test('download reads complete server logs with live output and after a crash', async () => {
  let stream
  const requests = []
  const liveOutput = 'live fragment\n'
  const fullLog = 'earlier line\n' + liveOutput
  const previousLog = 'earlier line\nlast line before the crash\n'
  const crashed = {
    ...running,
    state: { waiting: { reason: 'CrashLoopBackOff' } },
    restartCount: 1,
  }
  const card = logCardHarness({
    useQuery: () => ({}),
    apiClient: {
      get: async () =>
        new Response(
          new ReadableStream({
            start(controller) {
              stream = controller
              controller.enqueue(new TextEncoder().encode(btoa(liveOutput) + '\n'))
            },
          })
        ),
    },
    apiGetPodContainerLog: async (namespace, name, container, options) => {
      requests.push({ namespace, name, container, options })
      return { data: btoa(options.previous ? previousLog : fullLog) }
    },
  })
  const button = (container, key) =>
    findElement(card.render(container), (props) => props.tooltipContent === key)
  const download = (container) => button(container, 'jobs.logs.download').props.onClick()
  const live = button(running, 'jobs.logs.startStream').props.onClick()
  await setImmediate()
  try {
    assert.ok(button(running, 'jobs.logs.stopStream'))
    assert.ok(findElement(card.render(running), (props) => props.children === liveOutput))
    assert.equal(await download(running), fullLog)
  } finally {
    stream.close()
    await live
  }

  assert.ok(findElement(card.render(crashed), (props) => props.children === liveOutput))
  assert.equal(await download(crashed), previousLog)
  assert.deepEqual(
    requests,
    [false, true].map((previous) => ({
      ...pod,
      container: running.name,
      options: { timestamps: false, follow: false, previous },
    }))
  )
})
