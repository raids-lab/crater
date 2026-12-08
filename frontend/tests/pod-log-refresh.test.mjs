// Copyright 2026 The Crater Project Team, RAIDS-Lab
import assert from 'node:assert/strict'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'

import {
  advance,
  codes,
  findElement,
  httpError,
  interval,
  legacy,
  logCardHarness,
  logOptions,
  observe,
  observedHook,
  pod,
  queryClient,
  running,
  terminated,
  waiting,
} from './helpers/pod-logs.mjs'

function logHarness(t) {
  const client = queryClient(t)
  const requests = []
  let container = running
  let logs = ''
  let terminal = false
  const logParams = []
  const options = logOptions({
    apiGetPodContainers: async () => {
      requests.push('containers')
      if (container instanceof Error) throw container
      return { data: { containers: [container] } }
    },
    apiGetPodContainerLog: async (...[, , , params]) => {
      logParams.push(params)
      requests.push('logs')
      if (logs instanceof Error) throw logs
      return { data: logs }
    },
  })
  const containerOptions = options.podContainersQueryOptions(pod.namespace, pod.name)
  client.setQueryData(containerOptions.queryKey, { data: { containers: [running] } })
  const containers = observe(t, client, containerOptions)
  const logQuery = (container) => ({
    ...options.podLogQueryOptions(client, pod, container, {
      tailLines: 500,
      timestamps: false,
      streaming: false,
      terminal,
    }),
    select: (snapshot) => snapshot.encoded,
  })
  const log = observe(t, client, logQuery(running))
  // DetailPageLog and the dialog pass the selected container from the shared query into LogCard.
  t.after(
    containers.subscribe(({ data }) => {
      if (data) log.setOptions(logQuery(data.data.containers[0]))
    })
  )
  return {
    log,
    requests,
    logParams,
    finishWorkload: () => {
      terminal = true
      log.setOptions(logQuery(containers.getCurrentResult().data.data.containers[0]))
    },
    currentContainer: () => containers.getCurrentResult().data.data.containers[0],
    refreshContainers: () => containers.refetch(),
    setContainer: (next) => (container = next),
    setLogs: (next) => (logs = next),
  }
}

test('empty running logs refresh container status first and stop after the first output', async (t) => {
  const { log, requests, setLogs } = logHarness(t)
  await setImmediate()
  assert.equal(log.getCurrentResult().data, '')
  assert.deepEqual(requests, ['logs'])

  setLogs(null)
  await advance(t)
  assert.equal(log.getCurrentResult().data, '')
  assert.deepEqual(requests, ['logs', 'containers', 'logs'])

  setLogs('Zmlyc3Q=')
  await advance(t)
  assert.equal(log.getCurrentResult().data, 'Zmlyc3Q=')
  assert.deepEqual(requests, ['logs', 'containers', 'logs', 'containers', 'logs'])
  await advance(t)
  assert.equal(requests.length, 5)
})

test('an empty-log container that terminates gets a final read and stops polling', async (t) => {
  const { log, requests, currentContainer, setContainer } = logHarness(t)
  await setImmediate()
  setContainer(terminated)

  await advance(t)
  assert.equal(currentContainer().state.terminated.exitCode, 0)
  assert.equal(log.getCurrentResult().data, '')
  assert.deepEqual(requests, ['logs', 'containers', 'logs'])

  await advance(t)
  assert.equal(requests.length, 3)
})

test('a separate container observer can trigger exactly one final log read', async (t) => {
  const { log, requests, setContainer, setLogs, refreshContainers } = logHarness(t)
  await setImmediate()
  setContainer(terminated)
  setLogs('ZmluYWw=')

  await refreshContainers()
  await setImmediate()
  assert.equal(log.getCurrentResult().data, 'ZmluYWw=')
  assert.deepEqual(requests, ['logs', 'containers', 'logs'])
  await advance(t)
  assert.equal(requests.length, 3)
})

test('a failed final read stops automatic polling and manual refresh can recover', async (t) => {
  const { log, requests, setContainer, setLogs, refreshContainers } = logHarness(t)
  await setImmediate()
  setContainer(terminated)
  setLogs(httpError(503))

  await refreshContainers()
  await setImmediate()
  assert.equal(log.getCurrentResult().isError, true)
  await advance(t)
  assert.deepEqual(requests, ['logs', 'containers', 'logs'])

  setLogs('ZmluYWw=')
  await log.refetch()
  assert.equal(log.getCurrentResult().data, 'ZmluYWw=')
})

test('manual refresh reads the last crash logs while the container waits to restart', async (t) => {
  const { log, requests, logParams, setContainer, setLogs, refreshContainers } = logHarness(t)
  await setImmediate()
  setLogs('Y3Jhc2g=')
  const backoff = {
    ...waiting,
    state: { waiting: { reason: 'CrashLoopBackOff' } },
    restartCount: 0,
  }
  assert.equal(logOptions().canReadContainerLogs({ ...waiting, restartCount: 0 }), false)
  assert.equal(logOptions().canReadContainerLogs({ ...backoff, restartCount: 1 }), true)
  setContainer(backoff)

  await refreshContainers()
  await log.refetch()
  assert.equal(log.getCurrentResult().data, 'Y3Jhc2g=')
  assert.deepEqual(requests, ['logs', 'containers', 'logs'])
  assert.equal(logParams.at(-1).previous, true)
})

test('startup log polling recovers after either request exhausts its retries', async (t) => {
  const { log, requests, setContainer, setLogs } = logHarness(t)
  await setImmediate()
  setLogs(httpError(503))
  await advance(t)
  assert.equal(log.getCurrentResult().isError, true)

  setContainer(new TypeError('temporary container failure'))
  await advance(t)
  assert.match(log.getCurrentResult().error.message, /container failure/)
  assert.deepEqual(requests, ['logs', 'containers', 'logs', 'containers'])

  setContainer(running)
  setLogs('cmVjb3ZlcmVk')
  await advance(t, 2)
  assert.equal(log.getCurrentResult().data, 'cmVjb3ZlcmVk')
  assert.deepEqual(requests.slice(-2), ['containers', 'logs'])
})

test('active log views stop polling on a permission error and retain manual retry', async (t) => {
  const { log, requests, setLogs } = logHarness(t)
  await setImmediate()
  setLogs(httpError(403))
  await advance(t)
  assert.equal(log.getCurrentResult().error.response.status, 403)
  await advance(t)
  assert.deepEqual(requests, ['logs', 'containers', 'logs'])

  setLogs('cmVjb3ZlcmVk')
  await log.refetch()
  assert.equal(log.getCurrentResult().data, 'cmVjb3ZlcmVk')
})

test('manual log refresh rechecks the container before enabling a log request', async (t) => {
  const client = queryClient(t)
  const requests = []
  let finishContainerRefresh
  const nextContainer = new Promise((resolve) => (finishContainerRefresh = resolve))
  const options = logOptions({
    apiGetPodContainers: async () => {
      requests.push('containers')
      return nextContainer
    },
    apiGetPodContainerLog: async () => {
      requests.push('logs')
      return { data: 'cmVhZHk=' }
    },
  })
  const containers = options.podContainersQueryOptions(pod.namespace, pod.name)
  client.setQueryData(containers.queryKey, { data: { containers: [waiting] } })
  const statusObserver = observe(t, client, containers)
  const card = logCardHarness({ client, useQuery: observedHook(t, client), options })
  const render = () => card.render(statusObserver.getCurrentResult().data.data.containers[0])

  render()
  const refreshButton = findElement(
    render(),
    (props) => props['aria-label'] === 'jobs.logs.refresh'
  )
  const refresh = refreshButton.props.onClick()
  await setImmediate()
  assert.deepEqual(requests, ['containers'])
  finishContainerRefresh({ data: { containers: [running] } })
  await refresh
  render()
  await setImmediate()
  assert.deepEqual(requests, ['containers', 'logs'])
})

for (const owner of ['job', 'Pod', 'image build']) {
  test(`${owner} completion triggers one final read even with a running container cache`, async (t) => {
    const { log, requests, logParams, setLogs, setContainer, finishWorkload, refreshContainers } =
      logHarness(t)
    setLogs('aW5pdGlhbA==')
    await setImmediate()
    setLogs('ZmluYWw=')
    finishWorkload()
    await setImmediate()
    assert.equal(log.getCurrentResult().data, 'ZmluYWw=')
    assert.deepEqual(requests, ['logs', 'containers', 'logs'])
    assert.equal(logParams.at(-1).previous, false)
    setContainer(terminated)
    await refreshContainers()
    await advance(t, 3)
    assert.equal(requests.filter((name) => name === 'logs').length, 2)
  })
}

test('empty final output and final errors keep the last log content', async (t) => {
  const { log, requests, setLogs, finishWorkload } = logHarness(t)
  setLogs('a2VlcA==')
  await setImmediate()
  setLogs('')
  finishWorkload()
  await setImmediate()
  assert.equal(log.getCurrentResult().data, 'a2VlcA==')
  assert.equal(requests.filter((name) => name === 'logs').length, 2)

  setLogs(httpError(503))
  await log.refetch()
  assert.equal(log.getCurrentResult().isError, true)
  assert.equal(log.getCurrentResult().data, 'a2VlcA==')
})

test('manual refresh on a stable container reads status and logs exactly once', async (t) => {
  const client = queryClient(t)
  const requests = []
  const options = logOptions({
    apiGetPodContainers: async () => {
      requests.push('containers')
      return { data: { containers: [running] } }
    },
    apiGetPodContainerLog: async () => {
      requests.push('logs')
      return { data: 'cmVhZHk=' }
    },
  })
  const card = logCardHarness({ client, useQuery: observedHook(t, client), options })
  card.render(running)
  await setImmediate()
  requests.length = 0
  const refresh = findElement(
    card.render(running),
    (props) => props['aria-label'] === 'jobs.logs.refresh'
  )
  await refresh.props.onClick()
  assert.deepEqual(requests, ['containers', 'logs'])
})

test('a structured legacy denial stops retries and ambiguous errors back off and stop', () => {
  const { podReadPollInterval: delay } = logOptions()
  assert.equal(
    delay({ status: 'error', error: httpError(500, codes.ERROR_PERMISSION_DENIED) }),
    false
  )
  assert.equal(
    delay({ status: 'error', error: httpError(500, codes.ERROR_DATA_BASE_NOT_FOUND) }),
    false
  )
  assert.equal(
    delay({ status: 'error', error: httpError(409, codes.ERROR_RESOURCE_STATUS_ERROR) }),
    false
  )
  assert.equal(
    delay({ status: 'error', error: httpError(409, codes.ERROR_RESOURCE_STATUS_ERROR) }, true),
    interval
  )
  const ambiguous = httpError(500, legacy.LEGACY_ERROR_NOT_SPECIFIED)
  assert.equal(delay({ status: 'error', error: ambiguous, errorUpdateCount: 3 }), interval * 3)
  assert.equal(delay({ status: 'error', error: ambiguous, errorUpdateCount: 5 }), false)
})

test('an in-flight log cannot publish after the account changes', async (t) => {
  const client = queryClient(t)
  let currentScope = 'first'
  let finish
  const result = new Promise((resolve) => (finish = resolve))
  const options = logOptions({
    apiGetPodContainers: async () => ({ data: { containers: [running] } }),
    apiGetPodContainerLog: async () => result,
  })
  const logQuery = (scope) =>
    options.podLogQueryOptions(client, pod, running, {
      tailLines: 500,
      timestamps: false,
      streaming: false,
      account: { scope, isCurrentScope: () => scope === currentScope },
    })
  const oldQuery = logQuery('first')
  const nextQuery = logQuery('second')
  assert.notDeepEqual(oldQuery.queryKey, nextQuery.queryKey)
  const old = client.fetchQuery(oldQuery)
  await setImmediate()
  currentScope = 'second'
  finish({ data: 'cHJpdmF0ZQ==' })
  await assert.rejects(old, { name: 'AbortError' })
  assert.equal(client.getQueryData(oldQuery.queryKey), undefined)
  assert.equal(client.getQueryData(nextQuery.queryKey), undefined)
})
