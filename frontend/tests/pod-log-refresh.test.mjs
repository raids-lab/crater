// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { HTTPError, TimeoutError } from 'ky'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'
import { renderToStaticMarkup } from 'react-dom/server'
import * as jsx from 'react/jsx-runtime'
import ts from 'typescript'

// QueryObserver only installs polling timers in a browser.
globalThis.window = {}
const { QueryClient, QueryObserver, queryOptions } = await import('@tanstack/react-query')
delete globalThis.window

const interval = 10_000
const pod = { namespace: 'test-namespace', name: 'test-pod' }
const job = 'test-job'
const status = {
  NotStarted: 'NotStarted',
  Running: 'Running',
  Terminated: 'Terminated',
  MetadataOnly: 'MetadataOnly',
}

function load(path, imports) {
  const source = readFileSync(new URL('../src/' + path, import.meta.url), 'utf8')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      jsx: ts.JsxEmit.ReactJSX,
      target: ts.ScriptTarget.ES2022,
    },
  })
  const exports = {}
  new Function('exports', 'require', outputText)(exports, (name) => imports[name] ?? {})
  return exports
}

const podReads = load('services/query/pod.ts', { ky: { HTTPError, TimeoutError } })

function httpError(status) {
  return new HTTPError(new Response(null, { status }), new Request('http://localhost/api/test'), {})
}

function logOptions(api = {}) {
  return load('components/codeblock/pod-log-query.ts', {
    '@tanstack/react-query': { queryOptions },
    '@/services/api/tool': api,
    '@/services/query/pod': podReads,
    '@/lib/constants': { REFETCH_INTERVAL: interval },
  })
}

function selectionHook(useQuery, react, options = logOptions()) {
  return load('components/codeblock/use-pod-container-selection.ts', {
    react,
    '@tanstack/react-query': { useQuery },
    '@/services/query/pod': podReads,
    '@/lib/constants': { REFETCH_INTERVAL: interval },
    './pod-log-query': options,
  }).usePodContainerSelection
}

function selectionHarness() {
  let selection
  let options
  let response
  const useSelection = selectionHook(
    (next) => {
      options = next
      return { data: response && next.select(response) }
    },
    {
      useState: () => [selection, (next) => (selection = next)],
    }
  )
  return {
    render(containers, name = pod.name, options) {
      response = containers && { data: { containers } }
      return useSelection(pod.namespace, name, options)
    },
    refetchInterval(queryStatus = response ? 'success' : 'pending', error = httpError(503)) {
      return options.refetchInterval({ state: { status: queryStatus, data: response, error } })
    },
  }
}

for (const name of ['custom', 'jupyter']) {
  test(`${name} logs use the running state when the same container finishes starting`, () => {
    const page = selectionHarness()
    const waiting = { name, state: { waiting: { reason: 'ContainerCreating' } } }
    const running = { name, state: { running: {} } }

    assert.equal(page.render([]).selectedContainer, undefined)
    assert.equal(page.refetchInterval(), interval)
    assert.equal(page.render([waiting]).selectedContainer, waiting)
    assert.equal(page.refetchInterval('error'), interval)

    assert.equal(page.render([running]).selectedContainer, running)
    assert.equal(page.refetchInterval(), false)
  })
}

test('an explicit container follows fresh data and does not carry over to another Pod', () => {
  const page = selectionHarness()
  const primary = { name: 'primary', state: { running: {} } }
  const sidecar = { name: 'sidecar', state: { waiting: {} } }
  const refreshed = { ...sidecar, state: { running: {} } }

  page.render([primary, sidecar]).setSelectedContainer(sidecar)
  assert.equal(page.render([primary, sidecar]).selectedContainer, sidecar)
  assert.equal(page.refetchInterval(), interval)
  assert.equal(page.render([primary, refreshed]).selectedContainer, refreshed)
  assert.equal(page.refetchInterval(), false)
  assert.equal(page.render([primary, refreshed], 'another-pod').selectedContainer, primary)
})

test('terminal dialogs do not poll container startup', () => {
  const page = selectionHarness()
  const init = { name: 'init', isInitContainer: true, state: { running: {} } }
  assert.equal(
    page.render([init], pod.name, { watchStartup: false, allowInitFallback: false })
      .selectedContainer,
    undefined
  )
  assert.equal(page.refetchInterval(), false)
})

test('logs select the Init Container until an app container appears, even if init fails', () => {
  const page = selectionHarness()
  const init = { name: 'init', isInitContainer: true, state: { running: {} } }
  const failed = { ...init, state: { terminated: { exitCode: 1 } } }

  assert.equal(page.render([init]).selectedContainer, init)
  assert.equal(page.render([failed]).selectedContainer, failed)
  assert.ok(logOptions().canReadContainerLogs(failed))
  assert.equal(page.refetchInterval(), interval)
  assert.equal(page.render([failed, running]).selectedContainer, running)
  assert.equal(page.refetchInterval(), false)
})

test('explicit Init Container selection persists when an app container appears', () => {
  const page = selectionHarness()
  const init = { name: 'init', isInitContainer: true, state: { terminated: { exitCode: 0 } } }
  page.render([init]).setSelectedContainer(init)
  assert.equal(page.render([init, waiting]).selectedContainer, init)
  assert.equal(page.refetchInterval(), interval)
  assert.equal(page.render([init, running]).selectedContainer, init)
  assert.equal(page.refetchInterval(), false)
})

const running = { name: 'probe', state: { running: {} } }
const terminated = { name: 'probe', state: { terminated: { exitCode: 0 } } }
const waiting = { name: 'probe', state: { waiting: {} } }

function queryClient(t) {
  t.mock.timers.enable({ apis: ['Date', 'setInterval', 'setTimeout'], now: 10_000 })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: 1000, gcTime: Infinity } },
  })
  t.after(() => client.clear())
  return client
}

function observe(t, client, options) {
  const observer = new QueryObserver(client, options)
  t.after(observer.subscribe(() => {}))
  return observer
}

function observedHook(t, client) {
  let observer
  return (options) => {
    if (observer) observer.setOptions(options)
    else observer = observe(t, client, options)
    return observer.getCurrentResult()
  }
}

async function advance(t) {
  t.mock.timers.tick(interval)
  await setImmediate()
}

function logHarness(t) {
  const client = queryClient(t)
  const requests = []
  let container = running
  let logs = ''
  const options = logOptions({
    apiGetPodContainers: async () => {
      requests.push('containers')
      if (container instanceof Error) throw container
      return { data: { containers: [container] } }
    },
    apiGetPodContainerLog: async () => {
      requests.push('logs')
      if (logs instanceof Error) throw logs
      return { data: logs }
    },
  })
  const containerOptions = options.podContainersQueryOptions(pod.namespace, pod.name)
  client.setQueryData(containerOptions.queryKey, { data: { containers: [running] } })
  const containers = observe(t, client, containerOptions)
  const logQuery = (container) =>
    options.podLogQueryOptions(client, pod, container, {
      tailLines: 500,
      timestamps: false,
      streaming: false,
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
  const { log, requests, setContainer, setLogs, refreshContainers } = logHarness(t)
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
  await advance(t)
  assert.equal(log.getCurrentResult().data, 'cmVjb3ZlcmVk')
  assert.deepEqual(requests.slice(-2), ['containers', 'logs'])
})

test('container discovery continues polling after a failed request with no cached data', async (t) => {
  const client = queryClient(t)
  let calls = 0
  const options = logOptions({
    apiGetPodContainers: async () => {
      if (++calls === 1) throw httpError(503)
      return { data: { containers: [waiting] } }
    },
  })
  const useSelection = selectionHook(
    observedHook(t, client),
    {
      useState: () => [undefined, () => {}],
    },
    options
  )
  const render = () => useSelection(pod.namespace, pod.name)
  render()
  await setImmediate()
  assert.equal(render().error.response.status, 503)
  await advance(t)
  assert.equal(render().selectedContainer.name, waiting.name)
  assert.equal(render().error, null)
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

test('missing containers stop polling in a finished build and recover during startup', async (t) => {
  const client = queryClient(t)
  let calls = 0
  const options = logOptions({
    apiGetPodContainers: async () => {
      if (++calls <= 2) throw httpError(500)
      if (calls === 3) throw httpError(404)
      return { data: { containers: [waiting] } }
    },
  })
  const useSelection = selectionHook(
    observedHook(t, client),
    { useState: () => [undefined, () => {}] },
    options
  )
  const render = (watchStartup) => useSelection(pod.namespace, pod.name, { watchStartup })
  render(false)
  await setImmediate()
  await advance(t)
  assert.equal(calls, 1)
  assert.equal(render(false).error.response.status, 500)
  await render(false).refetch()
  assert.equal(calls, 2)

  render(true)
  await advance(t)
  assert.equal(render(true).error.response.status, 404)
  await advance(t)
  assert.equal(render(true).selectedContainer.name, waiting.name)
  assert.equal(calls, 4)
})

test('the inline log page offers manual retry before any container data has loaded', async (t) => {
  const client = queryClient(t)
  let calls = 0
  const options = logOptions({
    apiGetPodContainers: async () => {
      if (++calls === 1) throw new Error('HTTP 503')
      return { data: { containers: [running] } }
    },
  })
  const useSelection = selectionHook(
    observedHook(t, client),
    {
      useState: () => [undefined, () => {}],
    },
    options
  )
  const { PodContainerLoadState } = load('components/codeblock/pod-container-dialog.tsx', {
    'react/jsx-runtime': jsx,
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    '@/lib/utils': { cn: (className) => className },
    '@/components/ui/button': { Button: 'button' },
    '@/services/client': { getApiErrorData: () => undefined },
    '../icon/loading-circle-icon': { default: () => jsx.jsx('span', {}) },
  })
  const { default: DetailPageLog } = load('components/codeblock/detail-page-log.tsx', {
    'react/jsx-runtime': jsx,
    '@/lib/utils': { cn: (className) => className },
    './pod-container-dialog': { PodContainerLoadState },
    './use-pod-container-selection': { usePodContainerSelection: useSelection },
  })
  const render = () => DetailPageLog({ namespacedName: pod }).props.children
  render()
  await setImmediate()
  const failure = render()
  assert.equal(failure.type, PodContainerLoadState)
  const placeholder = PodContainerLoadState(failure.props)
  assert.match(
    renderToStaticMarkup(placeholder),
    /role="alert".*containerLoadError.*dataList.retry/
  )
  placeholder.props.children[1].props.onClick()
  await setImmediate()
  assert.equal(calls, 2)
  assert.notEqual(render().type, PodContainerLoadState)
})

function logCardHarness({ client, useQuery, options = logOptions(), apiClient }) {
  let stateIndex = 0
  let refIndex = 0
  let cleanup
  const states = []
  const refs = []
  const { LogCard } = load('components/codeblock/log-dialog.tsx', {
    'react/jsx-runtime': jsx,
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    react: {
      useState: (initial) => {
        const index = stateIndex++
        states[index] ??= initial
        return [
          states[index],
          (value) => (states[index] = typeof value === 'function' ? value(states[index]) : value),
        ]
      },
      useEffect: (effect, dependencies) => {
        const dispose = effect()
        if (dependencies?.length === 0) cleanup = dispose
      },
      useMemo: (compute) => compute(),
      useRef: (initial) => (refs[refIndex++] ??= { current: initial }),
    },
    '@tanstack/react-query': {
      useQueryClient: () => client,
      useQuery,
      useMutation: () => ({}),
    },
    sonner: { toast: { info: () => {}, error: () => {} } },
    'usehooks-ts': {
      useResizeObserver: () => ({}),
      useCopyToClipboard: () => [],
    },
    '@/services/client': { apiClient, getApiErrorData: () => undefined },
    './pod-log-query': options,
  })
  const element = (container) => LogCard({ namespacedName: pod, selectedContainer: container })
  return {
    element,
    render(container) {
      stateIndex = 0
      refIndex = 0
      const view = element(container)
      return view.type(view.props)
    },
    unmount: () => cleanup?.(),
  }
}

function findElement(element, matches) {
  if (Array.isArray(element))
    return element.map((child) => findElement(child, matches)).find(Boolean)
  if (element?.props && matches(element.props)) return element
  return element?.props?.children && findElement(element.props.children, matches)
}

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
  assert.deepEqual(requests, ['containers'])
  finishContainerRefresh({ data: { containers: [running] } })
  await refresh
  render()
  await setImmediate()
  assert.deepEqual(requests, ['containers', 'logs'])
})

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
      (props) => props.tooltipContent === '启动实时日志'
    ).props.onClick()
  const first = start()
  const second = start()
  assert.ok(streams[0].signal.aborted)
  streams[0].resolve(new Response('old stream'))
  await first
  assert.ok(!streams[1].signal.aborted)

  card.unmount()
  assert.ok(streams[1].signal.aborted)
  streams[1].resolve(new Response('replaced stream'))
  await second
})

function jobPodsOptions(apiJobGetPods) {
  return load('services/query/job.ts', {
    '@tanstack/react-query': { queryOptions },
    '@/services/api/vcjob': { JobStatus: status, apiJobGetPods },
    '@/lib/constants': { REFETCH_INTERVAL: interval },
    './pod': podReads,
  }).queryJobPods
}

test('active jobs recover Pod polling after an error and refresh running Pods at a lower rate', async (t) => {
  const client = queryClient(t)
  let calls = 0
  const options = jobPodsOptions(async () => {
    if (++calls === 1) throw httpError(503)
    return { data: [{ name: pod.name, phase: 'Running' }] }
  })
  const pods = observe(t, client, options(job, status.Running))
  await setImmediate()
  assert.equal(pods.getCurrentResult().isError, true)
  await advance(t)
  assert.equal(pods.getCurrentResult().data[0].name, pod.name)
  await advance(t)
  assert.equal(calls, 2)
  await advance(t)
  await advance(t)
  assert.equal(calls, 3)
})

test('a first running Pod does not stop discovery of all four replicas', async (t) => {
  const client = queryClient(t)
  let calls = 0
  let podCount = 1
  const options = jobPodsOptions(async () => {
    calls += 1
    return {
      data: Array.from({ length: podCount }, (_, index) => ({
        name: 'worker-' + index,
        phase: 'Running',
      })),
    }
  })
  const pods = observe(t, client, options(job, status.NotStarted))
  await setImmediate()
  assert.equal(pods.getCurrentResult().data.length, 1)
  podCount = 2
  await advance(t)
  assert.equal(pods.getCurrentResult().data.length, 2)

  pods.setOptions(options(job, status.Running))
  podCount = 4
  await advance(t)
  assert.equal(calls, 2)
  await advance(t)
  await advance(t)
  assert.equal(pods.getCurrentResult().data.length, 4)
  assert.equal(calls, 3)
})

test('entering a terminal job state fetches the Pod list after an in-flight startup read', async (t) => {
  const client = queryClient(t)
  let finishStartup
  const startup = new Promise((resolve) => (finishStartup = resolve))
  const requests = []
  const options = jobPodsOptions(async (name, signal) => {
    requests.push({ name, signal })
    if (requests.length === 1) return startup
    return { data: [{ name: pod.name, phase: 'Succeeded' }] }
  })
  const pods = observe(t, client, options(job, status.NotStarted))
  await setImmediate()
  assert.equal(requests.length, 1)

  pods.setOptions(options(job, status.Terminated))
  await setImmediate()
  assert.equal(requests[0].signal.aborted, true)
  assert.equal(pods.getCurrentResult().data[0].phase, 'Succeeded')

  finishStartup({ data: [] })
  await advance(t)
  assert.equal(pods.getCurrentResult().data[0].name, pod.name)
  assert.equal(requests.length, 2)
})
