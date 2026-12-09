// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { HTTPError, TimeoutError } from 'ky'
import { readFileSync } from 'node:fs'
import { setImmediate } from 'node:timers/promises'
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
  const source = readFileSync(new URL('../../src/' + path, import.meta.url), 'utf8')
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

const codes = load('services/error_code.ts', {})
const legacy = load('services/error_code_legacy.ts', {})
const accountScope = load('services/query/account-list-scope.ts', {})

function httpError(status, code) {
  const error = new HTTPError(
    new Response(null, { status }),
    new Request('http://localhost/api/test'),
    {}
  )
  if (code != null) error.data = { code, msg: 'request failed' }
  return error
}

function logOptions(api = {}) {
  return load('services/query/pod.ts', {
    ky: { HTTPError, TimeoutError },
    '@tanstack/react-query': { queryOptions },
    '@/services/api/tool': api,
    '@/services/client': { getApiErrorData: (error) => error?.data },
    '@/services/error_code': codes,
    '@/services/error_code_legacy': legacy,
    '@/lib/constants': { REFETCH_INTERVAL: interval },
    './account-list-scope': accountScope,
  })
}

const podReads = logOptions()

function selectionHook(useQuery, react, options = logOptions()) {
  return load('components/codeblock/use-pod-container-selection.ts', {
    react,
    '@tanstack/react-query': { useQuery },
    '@/services/query/pod': options,
    '@/lib/constants': { REFETCH_INTERVAL: interval },
  }).usePodContainerSelection
}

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

async function advance(t, periods = 1) {
  t.mock.timers.tick(interval * periods)
  await setImmediate()
}

function logCardHarness({
  client,
  useQuery,
  options = logOptions(),
  apiClient,
  apiGetPodContainerLog,
}) {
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
      useMutation: ({ mutationFn }) => ({ mutate: mutationFn }),
    },
    sonner: { toast: { info: () => {}, error: () => {} } },
    'usehooks-ts': {
      useResizeObserver: () => ({}),
      useCopyToClipboard: () => [],
    },
    '@/services/api/tool': { apiGetPodContainerLog },
    '@/services/client': { apiClient, getApiErrorData: () => undefined },
    '@/services/query/pod': options,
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

export {
  interval,
  pod,
  job,
  status,
  running,
  waiting,
  terminated,
  codes,
  legacy,
  load,
  logOptions,
  selectionHook,
  httpError,
  queryClient,
  observe,
  observedHook,
  advance,
  logCardHarness,
  findElement,
  jsx,
  podReads,
  accountScope,
  queryOptions,
}
