// Copyright 2026 The Crater Project Team, RAIDS-Lab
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

function logOptions(api = {}) {
  return load('components/codeblock/pod-log-query.ts', {
    '@tanstack/react-query': { queryOptions },
    '@/services/api/tool': api,
    '@/lib/constants': { REFETCH_INTERVAL: interval },
  })
}

function selectionHook(useQuery, react, options = logOptions()) {
  return load('components/codeblock/use-pod-container-selection.ts', {
    react,
    '@tanstack/react-query': { useQuery },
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
    render(containers, name = pod.name, pollUntilReady = true) {
      response = containers && { data: { containers } }
      return useSelection(pod.namespace, name, pollUntilReady)
    },
    refetchInterval(queryStatus = response ? 'success' : 'pending') {
      return options.refetchInterval({ state: { status: queryStatus, data: response } })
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
  page.render([{ name: 'jupyter', state: { waiting: {} } }], pod.name, false)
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
  const containerKey = options.podContainersQueryOptions(pod.namespace, pod.name).queryKey
  client.setQueryData(containerKey, { data: { containers: [running] } })
  const log = observe(
    t,
    client,
    options.podLogQueryOptions(client, pod, running, {
      tailLines: 500,
      timestamps: false,
      streaming: false,
    })
  )
  return {
    log,
    requests,
    currentContainer: () => client.getQueryData(containerKey).data.containers[0],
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

test('startup log polling recovers after either request exhausts its retries', async (t) => {
  const { log, requests, setContainer, setLogs } = logHarness(t)
  await setImmediate()
  setLogs(new Error('temporary log failure'))
  await advance(t)
  assert.equal(log.getCurrentResult().isError, true)

  setContainer(new Error('temporary container failure'))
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
      if (++calls === 1) throw new Error('HTTP 503')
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
  assert.equal(render().isError, true)
  await advance(t)
  assert.equal(render().selectedContainer.name, waiting.name)
  assert.equal(render().isError, false)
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
  const useLogQuery = observedHook(t, client)
  let nextState = 0
  const states = []
  const { LogCard } = load('components/codeblock/log-dialog.tsx', {
    'react/jsx-runtime': jsx,
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    react: {
      useState: (initial) => {
        const index = nextState++
        states[index] ??= initial
        return [states[index], (value) => (states[index] = value)]
      },
      useEffect: (effect) => effect(),
      useMemo: (compute) => compute(),
      useRef: (initial) => ({ current: initial }),
    },
    '@tanstack/react-query': {
      useQueryClient: () => client,
      useQuery: useLogQuery,
      useMutation: () => ({}),
    },
    'usehooks-ts': {
      useResizeObserver: () => ({}),
      useCopyToClipboard: () => [],
    },
    './pod-log-query': options,
  })
  const render = () => {
    nextState = 0
    const selectedContainer = statusObserver.getCurrentResult().data.data.containers[0]
    return LogCard({ namespacedName: pod, selectedContainer })
  }
  const findRefresh = (element) =>
    Array.isArray(element)
      ? element.map(findRefresh).find(Boolean)
      : element?.props?.['aria-label'] === 'jobs.logs.refresh'
        ? element
        : element?.props?.children && findRefresh(element.props.children)

  render()
  const refreshButton = findRefresh(render())
  const refresh = refreshButton.props.onClick()
  assert.deepEqual(requests, ['containers'])
  finishContainerRefresh({ data: { containers: [running] } })
  await refresh
  render()
  await setImmediate()
  assert.deepEqual(requests, ['containers', 'logs'])
})

function jobPodsOptions(apiJobGetPods) {
  return load('services/query/job.ts', {
    '@tanstack/react-query': { queryOptions },
    '@/services/api/vcjob': { JobStatus: status, apiJobGetPods },
    '@/lib/constants': { REFETCH_INTERVAL: interval },
  }).queryJobPods
}

test('active jobs recover Pod polling after an error and stop at a populated running list', async (t) => {
  const client = queryClient(t)
  let calls = 0
  const options = jobPodsOptions(async () => {
    if (++calls === 1) throw new Error('HTTP 503')
    return { data: [{ name: pod.name, phase: 'Running' }] }
  })
  const pods = observe(t, client, options(job, status.Running))
  await setImmediate()
  assert.equal(pods.getCurrentResult().isError, true)
  await advance(t)
  assert.equal(pods.getCurrentResult().data[0].name, pod.name)
  await advance(t)
  assert.equal(calls, 2)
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
