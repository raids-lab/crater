// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import {
  createTable,
  getCoreRowModel,
  getFilteredRowModel,
  getPaginationRowModel,
  getSortedRowModel,
} from '@tanstack/react-table'
import { createInstance } from 'i18next'
import assert from 'node:assert/strict'
import { readFileSync, readdirSync } from 'node:fs'
import test from 'node:test'
import { compileFunction, runInNewContext } from 'node:vm'
import { renderToStaticMarkup } from 'react-dom/server'
import * as jsxRuntime from 'react/jsx-runtime'
import ts from 'typescript'

import {
  address,
  cloneValues,
  conflictingRules,
  createPayload,
  deploymentError,
  deploymentLink,
  deploymentSchema,
  hasGpu,
  imageArchitectures,
  initialValues,
  isAdopting,
  isDeploymentName,
  networkPayload,
  nodePortRange,
  portsSchema,
  probeDefaults,
  rolloutDefaults,
  statusOf,
  updatePayload,
} from '../src/components/deployment/model.ts'
import {
  detailRefetchInterval,
  podRows,
  podStatus,
  replicaProgress,
  rolloutNotice,
} from '../src/components/deployment/rollout.ts'
import { getClampedPageIndex } from '../src/components/query-table/remote-state.ts'

const schema = deploymentSchema((key) => key)

function loadPodModule(file, dependencies) {
  const source = readFileSync(new URL('../src/' + file, import.meta.url), 'utf8')
  const { outputText } = ts.transpileModule(source, {
    fileName: file,
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2022,
      jsx: ts.JsxEmit.ReactJSX,
    },
  })
  const exports = {}
  compileFunction(outputText, ['exports', 'require'])(exports, (name) => dependencies[name] ?? {})
  return exports
}

class PodHTTPError extends Error {
  constructor(status) {
    super()
    this.response = { status }
  }
}
const podState = loadPodModule('components/deployment/pod-describe-state.ts', {
  ky: { HTTPError: PodHTTPError },
  '@/services/client': { getApiErrorData: (error) => error?.data },
})

test('Pod requests bind both UIDs, caller ownership, role path and signal without retries', async () => {
  const request = (method) => (path, options) => ({ json: () => ({ method, path, options }) })
  const api = loadPodModule('services/api/tool.ts', {
    '@/services/client': {
      apiClient: { get: request('GET'), delete: request('DELETE') },
      apiRequest: (send, message, mode) => {
        assert.equal(mode, 'caller')
        assert.equal(message, undefined)
        return send()
      },
    },
  })
  const { signal } = new AbortController()
  const identity = { podUID: 'a+b', deploymentUID: 'd/1' }
  for (const [fn, method, prefix] of [
    ['apiGetPodDescribe', 'GET', ''],
    ['apiAdminGetPodDescribe', 'GET', 'admin/'],
    ['apiDeletePod', 'DELETE', ''],
    ['apiAdminDeletePod', 'DELETE', 'admin/'],
  ]) {
    const result = await api[fn]('ns/a', 'web ?', { ...identity, name: 'ignored' }, signal)
    assert.equal(result.method, method)
    assert.equal(
      result.path,
      'v1/' + prefix + 'namespaces/ns%2Fa/pods/web%20%3F' + (method === 'GET' ? '/describe' : '')
    )
    assert.equal(
      new URLSearchParams(result.options.searchParams).toString(),
      'podUID=a%2Bb&deploymentUID=d%2F1'
    )
    assert.equal(result.options.retry, 0)
    assert.equal(result.options.signal, signal)
    if (method === 'GET') assert.equal(result.options.cache, 'no-store')
  }
})

test('Pod failures distinguish route errors, stale identities, non-JSON denial and structured throttling', () => {
  const { podFailure, nextDescribe, initialDescribe } = podState
  const snapshot = { text: 'safe' }
  const fresh = nextDescribe(initialDescribe, snapshot)
  for (const [status, code, expected] of [
    [404, 40403, 'notFound'],
    [404, undefined, 'unavailable'],
    [400, 40004, 'invalid'],
    [409, 40902, 'identityMismatch'],
    [409, 40910, 'adopting'],
    [503, 50006, 'unconfirmed'],
  ]) {
    const reason = podFailure({ httpStatus: status, data: { code } })
    assert.equal(reason, expected)
    const state = nextDescribe(fresh, reason)
    assert.equal(state.stopped, !['adopting', 'unconfirmed'].includes(expected))
    assert.equal(state.snapshot, expected === 'identityMismatch' ? undefined : snapshot)
  }
  for (const status of [401, 403]) {
    const state = nextDescribe(fresh, podFailure(new PodHTTPError(status)))
    assert.equal(state.snapshot, undefined)
    assert.equal(state.stopped, true)
  }
  for (const [data, expected] of [
    [{ reason: 'PDB_BLOCKED' }, 'pdbBlocked'],
    [{ reason: 'API_THROTTLED' }, 'throttled'],
    [null, 'failed'],
    ['PDB_BLOCKED', 'failed'],
    [{ reason: 42 }, 'failed'],
    [[], 'failed'],
  ]) {
    assert.equal(
      podFailure({
        httpStatus: 429,
        data: { code: 42901, msg: 'PDB_BLOCKED', reason: 'PDB_BLOCKED', data },
      }),
      expected
    )
  }
  assert.equal(podFailure(new TypeError()), 'unconfirmed')
  assert.equal(nextDescribe(fresh, podFailure(new DOMException('cancelled', 'AbortError'))), fresh)
  let state = fresh
  for (const base of [3000, 6000, 12000, 30000, 30000]) {
    state = nextDescribe(state, 'unconfirmed')
    assert.ok(state.delay >= base * 0.85 && state.delay <= base * 1.15)
  }
  assert.deepEqual(nextDescribe(state, snapshot), fresh)
})

const podMocks = {
  'react/jsx-runtime': jsxRuntime,
  'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
  './model': { isAdopting },
  './queries': { useDeployments: () => ({ admin: false, key: ['deployments', false, 'a'] }) },
  '@/components/ui/button': { Button: 'button' },
}

test('Pending rows expose Pod actions without containers or Grafana and hide unsupported actions', () => {
  const { Pods } = loadPodModule('components/deployment/pods.tsx', {
    ...podMocks,
    'lucide-react': { GaugeIcon: () => null, Trash2: () => null },
    react: { useMemo: (fn) => fn(), useState: () => [undefined] },
    jotai: { useAtomValue: () => ({}) },
    '@tanstack/react-query': { useQuery: () => ({}) },
    '@/components/ui/table': {
      Table: 'table',
      TableBody: 'tbody',
      TableCell: 'td',
      TableHead: 'th',
      TableRow: 'tr',
      TableHeader: 'thead',
    },
    '@/components/ui/badge': { Badge: 'span' },
    './common': { Empty: () => null },
    './rollout': { podRows },
  })
  const render = (info) =>
    renderToStaticMarkup(
      jsxRuntime.jsx(Pods, {
        d: {
          namespace: 'jobs',
          uid: 'dep',
          pods: ['web'],
          podPhases: { web: 'Pending' },
          podInfo: { web: info },
        },
      })
    )
  const info = { uid: 'p', describable: true, deletable: true }
  assert.match(render(info), /<button[^>]*>web<\/button>/)
  assert.match(render(info), />deployments.delete<\/button>/)
  assert.match(render({ ...info, deleting: true }), /disabled=""[^>]*>deployments.delete/)
  for (const unsupported of [undefined, {}, { ...info, uid: '' }, { ...info, describable: false }])
    assert.doesNotMatch(render(unsupported), /<button/)
  const detail = readFileSync(
    new URL('../src/components/deployment/detail.tsx', import.meta.url),
    'utf8'
  )
  assert.match(
    detail,
    /function ServiceDetail[\s\S]*<Pods[\s\S]*\{actions.dialog\}[\s\S]*<DescribePodDialog[\s\S]*<DeletePodDialog/
  )
  assert.match(detail, /JSON.stringify\(\[scope, admin, name, d.uid\]\)/)
})
function dialogHarness() {
  const target = { name: 'web', podUID: 'pod-1', deploymentUID: 'dep-1' }
  const key = ['deployments', false, 'account']
  const calls = []
  const client = Object.fromEntries(
    ['cancelQueries', 'removeQueries', 'invalidateQueries', 'refetchQueries'].map((method) => [
      method,
      (options) => calls.push([method, options]),
    ])
  )
  const harness = { target, key, calls, current: true, requests: [], states: [] }
  let cursor = 0
  const ref = { current: 0 }
  const request = (...args) =>
    new Promise((resolve, reject) => harness.requests.push({ args, resolve, reject }))
  const dialogs = loadPodModule('components/deployment/pod-dialogs.tsx', {
    ...podMocks,
    './pod-describe-state': podState,
    './queries': {
      useDeployments: () => ({
        admin: false,
        scope: key[2],
        key,
        isCurrentScope: () => harness.current,
      }),
    },
    '@/services/query/account-list-scope': loadPodModule(
      'services/query/account-list-scope.ts',
      {}
    ),
    '@/services/api/tool': { apiGetPodDescribe: request, apiDeletePod: request },
    react: {
      useMemo: (fn) => fn(),
      useRef: () => ref,
      useLayoutEffect: (fn) => {
        harness.cleanup = fn()
      },
      useState: (initial) => {
        const index = cursor++
        harness.states[index] ??= initial
        return [
          harness.states[index],
          (update) => {
            harness.states[index] =
              typeof update === 'function' ? update(harness.states[index]) : update
          },
        ]
      },
    },
    '@tanstack/react-query': {
      useQueryClient: () => client,
      useQuery: (options) => {
        harness.query = options
        return { isFetching: false, refetch: () => harness.read() }
      },
      useMutation: (options) => {
        harness.mutation = options
        return { isPending: false }
      },
    },
    sonner: {
      toast: {
        success: (text) => calls.push(['success', text]),
        error: (text) => calls.push(['error', text]),
      },
    },
  })
  harness.read = () => harness.query.queryFn({ signal: new AbortController().signal })
  harness.describe = () => {
    cursor = 0
    const tree = dialogs.DescribePodDialog({ namespace: 'jobs', target, close: () => {} })
    return tree.props.children.props.children[1].props.children.map((button) => button.props)
  }
  harness.remove = () => {
    dialogs.DeletePodDialog({
      service: {
        name: 'app',
        namespace: 'jobs',
        podInfo: { web: { uid: target.podUID, deletable: true } },
      },
      target,
      close: () => calls.push(['close']),
    })
    return harness.mutation
  }
  return harness
}

test('Describe discards in-flight responses on pause, Pod switch and account changes', async () => {
  const h = dialogHarness()
  const [pause] = h.describe()
  const queryKey = [...h.key, 'dep-1', 'pod-describe', 'jobs', 'web', 'pod-1']
  assert.deepEqual(h.query.queryKey, queryKey)
  assert.equal(h.query.gcTime, 0)
  assert.equal(h.query.retry, false)
  assert.equal(h.query.refetchInterval, 3000)
  const first = h.read()
  pause.onClick()
  h.requests[0].resolve({ data: { text: 'late' } })
  await first
  assert.equal(h.states[0].snapshot, undefined)
  const [resume, refresh] = h.describe()
  for (const flag of ['enabled', 'refetchInterval', 'refetchOnWindowFocus', 'refetchOnReconnect'])
    assert.equal(h.query[flag], false)
  refresh.onClick()
  h.requests[1].resolve({ data: { text: 'manual' } })
  await Promise.resolve()
  assert.equal(h.states[0].snapshot.text, 'manual')
  resume.onClick()
  h.describe()
  const pending = h.read()
  h.cleanup()
  h.requests[2].resolve({ data: { text: 'old Pod' } })
  await pending
  assert.equal(h.states[0].snapshot.text, 'manual')
  assert.deepEqual(h.calls.slice(-2), [
    ['cancelQueries', { queryKey, exact: true }],
    ['removeQueries', { queryKey, exact: true }],
  ])
  const switched = dialogHarness()
  switched.describe()
  const oldAccount = switched.read()
  switched.current = false
  switched.requests[0].resolve({ data: { text: 'old account' } })
  await assert.rejects(oldAccount, { name: 'AbortError' })
  assert.equal(switched.states[0].snapshot, undefined)
})

test('Describe clears the snapshot and disables copying when access is lost', async () => {
  const h = dialogHarness()
  h.describe()
  const first = h.read()
  h.requests[0].resolve({ data: { text: 'snapshot', eventsIncomplete: true } })
  await first
  assert.equal(h.describe()[2].disabled, false)
  const denied = h.read()
  h.requests[1].reject(new PodHTTPError(403))
  await denied
  assert.equal(h.describe()[2].disabled, true)
  assert.equal(h.query.enabled, false)
  assert.equal(h.calls.at(-1)[0], 'removeQueries')
})

test('Pod deletion checks scope before and after a single submission and refreshes exact keys', async () => {
  const h = dialogHarness()
  const mutation = h.remove()
  assert.equal(mutation.retry, false)
  assert.equal(mutation.networkMode, 'always')
  h.current = false
  await assert.rejects(mutation.mutationFn(), { name: 'AbortError' })
  assert.equal(h.requests.length, 0)
  h.current = true
  const pending = mutation.mutationFn()
  h.requests[0].resolve({ data: { alreadyTerminating: true } })
  const response = await pending
  h.current = false
  mutation.onSuccess(response)
  mutation.onError(new TypeError())
  assert.deepEqual(h.calls, [])
  h.current = true
  mutation.onSuccess(response)
  assert.deepEqual(h.calls.slice(0, 3), [
    ['success', 'deployments.diagnostic.terminating'],
    ['invalidateQueries', { queryKey: [...h.key, 'detail', 'app'], exact: true }],
    ['invalidateQueries', { queryKey: [...h.key, 'list'], exact: true }],
  ])
  const [refetchMethod, refetchOptions] = h.calls[3]
  assert.equal(refetchMethod, 'refetchQueries')
  assert.deepEqual(refetchOptions.queryKey, [
    ...h.key,
    'dep-1',
    'pod-describe',
    'jobs',
    'web',
    'pod-1',
  ])
  assert.equal(refetchOptions.type, 'active')
  assert.equal(refetchOptions.exact, true)
  assert.equal(refetchOptions.predicate({ isDisabled: () => false }), true)
  assert.equal(refetchOptions.predicate({ isDisabled: () => true }), false)
  assert.deepEqual(h.calls[4], ['close'])
  for (const error of [new TypeError(), new PodHTTPError(503)]) {
    h.calls.length = 0
    mutation.onError(error)
    assert.deepEqual(h.calls[0], ['error', 'deployments.diagnostic.unconfirmed'])
    assert.equal(h.calls.filter(([method]) => method === 'invalidateQueries').length, 2)
    assert.equal(h.requests.length, 1)
  }
  h.calls.length = 0
  mutation.onError(new DOMException('cancelled', 'AbortError'))
  assert.deepEqual(h.calls, [])
})

const values = () => ({
  ...initialValues(),
  name: 'demo-web',
  image: { imageLink: 'demo:v1', archs: ['arm64'] },
})
const sample = {
  ...createPayload(values()),
  resourceVersion: '902',
  replicas: 3,
  readyReplicas: 3,
  updatedReplicas: 3,
  reconcileHealth: 'Ready',
}

test('deployment client uses the 14 authorized paths and puts delete versions only in the query', () => {
  const source = readFileSync(new URL('../src/services/api/deployment.ts', import.meta.url), 'utf8')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  })
  const exports = {}
  const client = Object.fromEntries(
    ['Get', 'Post', 'Put', 'Delete'].map((method) => [
      'apiV1' + method,
      (path, body) => [method, path, body],
    ])
  )
  runInNewContext(outputText, {
    exports,
    URLSearchParams,
    require: (name) => {
      assert.equal(name, '@/services/client')
      return client
    },
  })
  const version = { resourceVersion: 'a+b/9' }
  const create = createPayload(values()),
    update = updatePayload(initialValues(sample), sample)
  const scale = { ...version, replicas: 0 },
    pause = { ...version, paused: false },
    rollback = { ...version, revision: 10 }
  const base = 'deployments/demo'
  const query = base + '?resourceVersion=a%2Bb%2F9'
  const cases = [
    [exports.apiGetDeploymentCapabilities(), 'Get', 'deployments/capabilities'],
    [exports.apiListDeployments(), 'Get', 'deployments'],
    [exports.apiCreateDeployment(create), 'Post', 'deployments', create],
    [exports.apiGetDeployment('demo'), 'Get', base],
    [exports.apiUpdateDeployment('demo', update), 'Put', base, update],
    [
      exports.apiUpdateDeploymentNetwork('demo', networkPayload(sample, [])),
      'Put',
      base,
      { resourceVersion: '902', network: { ports: [], pdb: false } },
    ],
    [exports.apiDeleteDeployment('demo', version.resourceVersion), 'Delete', query],
    [exports.apiScaleDeployment('demo', scale), 'Put', base + '/scale', scale],
    [exports.apiRestartDeployment('demo', version), 'Post', base + '/restart', version],
    [exports.apiPauseDeployment('demo', pause), 'Put', base + '/pause', pause],
    [exports.apiListDeploymentRevisions('demo'), 'Get', base + '/revisions'],
    [exports.apiRollbackDeployment('demo', rollback), 'Post', base + '/rollback', rollback],
    [exports.apiAdminListDeployments(), 'Get', 'admin/deployments'],
    [exports.apiAdminGetDeployment('demo'), 'Get', 'admin/' + base],
    [exports.apiAdminDeleteDeployment('demo', version.resourceVersion), 'Delete', 'admin/' + query],
  ]
  for (const [actual, method, path, body] of cases) assert.deepEqual(actual, [method, path, body])
})

test('a service named new is routable and image platform strings become scheduler architecture labels', () => {
  assert.deepEqual(deploymentLink('new'), {
    to: '/portal/deployments/new',
    search: { service: 'new' },
  })
  assert.equal(deploymentLink('new', true).to, '/admin/deployments/$name')
  assert.deepEqual(imageArchitectures(['linux/arm64/v8', 'linux/amd64', 'arm64']), [
    'arm64',
    'amd64',
  ])
})

test('creation sends only deployment fields, string resources and numeric mount types', () => {
  const form = values()
  Object.assign(form, {
    gpuCount: 2,
    gpuModel: 'vendor.com/gpu',
    extra: [{ name: 'example.io/fpga', value: '1' }],
    volumeMounts: [
      { type: 1, subPath: 'user/checkpoints', mountPath: '/input' },
      { type: 2, subPath: '42', datasetID: 42, mountPath: '/dataset' },
    ],
    env: [{ name: 'MODE', value: '', valueFrom: {} }],
    nodeSelector: [{ name: 'region', value: 'east' }],
    command: ['ignored'],
    args: ['ignored'],
  })
  const payload = createPayload(schema.parse(form))
  assert.deepEqual(payload.template, {
    image: 'demo:v1',
    archs: ['arm64'],
    commandMode: 'image',
    haMode: 'preferred',
    resources: { cpu: '1', memory: '1Gi', 'vendor.com/gpu': '2', 'example.io/fpga': '1' },
    env: [{ name: 'MODE', value: '' }],
    nodeSelector: { region: 'east' },
    volumeMounts: [
      { type: 1, subPath: 'user/checkpoints', mountPath: '/input' },
      { type: 2, datasetID: 42, mountPath: '/dataset' },
    ],
  })
  assert.deepEqual(Object.keys(payload).sort(), [
    'name',
    'network',
    'replicas',
    'strategy',
    'template',
  ])
  assert.equal(payload.replicas, 1)
})

test('editing prefills a known GPU and keeps other resource quantities intact', () => {
  const resources = { cpu: '1', memory: '1Gi', 'vendor.com/gpu': '2', 'example.io/fpga': '1' }
  const base = { ...sample, template: { ...sample.template, resources } }
  const form = initialValues(base, { gpuModels: ['vendor.com/gpu'], vgpuByGpu: {}, rdmaByGpu: {} })
  assert.equal(form.gpuModel, 'vendor.com/gpu')
  assert.equal(form.gpuCount, 2)
  assert.deepEqual(form.extra, [{ name: 'example.io/fpga', value: '1' }])
  assert.equal(updatePayload(schema.parse(form), base).template, base.template)
  form.gpuCount = 0
  assert.deepEqual(updatePayload(schema.parse(form), base).template.resources, {
    cpu: '1',
    memory: '1Gi',
    'example.io/fpga': '1',
  })
  assert.equal(initialValues(base).extra.length, 2)
})

const gpu = 'volcano.sh/vgpu-number'
const memory = 'volcano.sh/vgpu-memory'
const cores = 'volcano.sh/vgpu-cores'
const rdma = 'network.example/rdma'
const discovery = {
  gpuModels: [gpu, 'nvidia.com/gpu'],
  vgpuByGpu: { [gpu]: [memory, cores] },
  rdmaByGpu: { [gpu]: [rdma] },
}
const gpuDeployment = (extra = {}) => ({
  ...sample,
  template: {
    ...sample.template,
    readinessProbe: { type: 'HTTPGet', path: '/', port: 8080 },
    resources: {
      [cores]: '50',
      cpu: '500m',
      memory: '1Gi',
      [rdma]: '1',
      [gpu]: '1',
      [memory]: '2',
      'custom.io/fpga': '4',
      ...extra,
    },
  },
})

test('linked GPU resources hydrate and survive network-only edits and map reordering', () => {
  const d = gpuDeployment()
  const form = initialValues(d, discovery)
  assert.equal(form.gpuModel, gpu)
  assert.equal(form.gpuCount, 1)
  assert.deepEqual(form.network, { enabled: true, model: rdma })
  assert.deepEqual(form.vgpu, {
    enabled: true,
    models: [
      { label: memory, value: 2 },
      { label: cores, value: 50 },
    ],
  })
  assert.deepEqual(form.extra, [{ name: 'custom.io/fpga', value: '4' }])
  form.vgpu.models.reverse()
  form.pdb = true
  form.strategy = { type: 'Recreate' }
  assert.equal(updatePayload(schema.parse(form), d, discovery).template, d.template)
  form.vgpu.models[0].value = 75
  const edited = updatePayload(schema.parse(form), d, discovery)
  assert.deepEqual(edited.template.resources, { ...d.template.resources, [cores]: '75' })
  assert.deepEqual(createPayload(schema.parse(form)).template.resources, edited.template.resources)
  form.gpuCount = 0
  form.vgpu.models[0].value = 1.5
  assert.deepEqual(createPayload(schema.parse(form)).template.resources, {
    cpu: '500m',
    memory: '1Gi',
    'custom.io/fpga': '4',
  })
})

test('unavailable links, fractional quantities and non-unit RDMA stay in extra and round-trip', () => {
  for (const quantity of ['2', '1000m', '1.5']) {
    const d = gpuDeployment({ [rdma]: quantity, [memory]: '1.5' })
    const form = initialValues(d, discovery)
    assert.equal(form.network.enabled, false)
    assert.deepEqual(form.vgpu.models, [{ label: cores, value: 50 }])
    assert.equal(form.extra.find((x) => x.name === rdma).value, quantity)
    assert.equal(form.extra.find((x) => x.name === memory).value, '1.5')
    form.image.imageLink = 'different:v2'
    assert.deepEqual(createPayload(schema.parse(form)).template.resources, d.template.resources)
    const missing = initialValues(d, { ...discovery, rdmaByGpu: {}, vgpuByGpu: {} })
    assert.equal(missing.extra.length, 4)
    assert.deepEqual(createPayload(schema.parse(missing)).template.resources, d.template.resources)
  }
})

test('enabled resources need unique qualified names and positive whole quantities', () => {
  const valid = initialValues(gpuDeployment(), discovery)
  const check = (patch) => assert.equal(schema.safeParse({ ...valid, ...patch }).success, false)
  const vgpu = (models) => check({ vgpu: { enabled: true, models } })
  vgpu([])
  for (const value of [0, -1, 0.5, 1.5, NaN, Infinity]) vgpu([{ label: memory, value }])
  for (const label of [
    '',
    'a..b/c',
    '-bad/key',
    'a/b/c',
    'bad name',
    'cpu',
    'memory',
    gpu,
    rdma,
    'custom.io/fpga',
  ]) {
    vgpu([{ label, value: 1 }])
  }
  vgpu([
    { label: memory, value: 2 },
    { label: memory, value: 1 },
  ])
  for (const model of [undefined, '', 'bad key', 'cpu', 'memory', gpu, cores, 'custom.io/fpga'])
    check({ network: { enabled: true, model } })
  for (const name of [gpu, rdma, memory, cores]) check({ extra: [{ name, value: '1' }] })
  const disabled = {
    ...valid,
    network: { enabled: false, model: rdma },
    vgpu: { enabled: false, models: [{ label: '', value: 0 }] },
  }
  const resources = createPayload(schema.parse(disabled)).template.resources
  assert.equal(resources[rdma], undefined)
  assert.equal(resources[memory], undefined)
  assert.equal(resources[gpu], '1')
})

test('editing preserves exact template and version but never submits a replica count', () => {
  const base = {
    ...sample,
    template: {
      ...sample.template,
      resources: { cpu: '250m', memory: '512Mi', 'vendor.com/gpu': '2' },
      commandMode: 'custom',
      command: ['/bin/sh', '-c'],
      args: ['echo a\necho b'],
      readinessProbe: { type: 'HTTPGet', path: '/ready', port: 80 },
      volumeMounts: [{ type: 2, subPath: '', datasetID: 11, mountPath: '/data' }],
    },
  }
  const form = initialValues(base)
  form.replicas = 200
  form.pdb = true
  const update = updatePayload(schema.parse(form), base)
  assert.deepEqual(update, {
    resourceVersion: '902',
    template: base.template,
    network: { pdb: true, ports: [] },
    strategy: sample.strategy,
  })
  form.image = { imageLink: 'demo:v2', archs: [] }
  const changed = updatePayload(schema.parse(form), base)
  assert.equal(changed.template.image, 'demo:v2')
  assert.deepEqual(changed.template.args, base.template.args)
  assert.deepEqual(changed.template.resources, base.template.resources)
  assert.deepEqual(changed.template.volumeMounts, [{ type: 2, datasetID: 11, mountPath: '/data' }])
})

test('required HA changes rollout defaults and rolling parameters reject double zero and malformed percentages', () => {
  assert.deepEqual(rolloutDefaults('required'), { maxSurge: '0', maxUnavailable: '1' })
  assert.deepEqual(rolloutDefaults('preferred'), { maxSurge: '1', maxUnavailable: '0' })
  const parse = (maxSurge, maxUnavailable) =>
    schema.safeParse({ ...values(), strategy: { type: 'RollingUpdate', maxSurge, maxUnavailable } })
      .success
  for (const [a, b] of [
    ['0', '0%'],
    ['00%', '0'],
    ['0', '101%'],
    ['1', '-1'],
    ['1.5', '1'],
    ['', '2'],
    [1, 0],
  ])
    assert.equal(parse(a, b), false)
  assert.equal(parse('25%', '0'), true)
  assert.equal(parse('0', '100%'), true)
  const form = schema.parse({
    ...values(),
    strategy: { type: 'Recreate', maxSurge: '1', maxUnavailable: '0' },
  })
  assert.deepEqual(createPayload(form).strategy, { type: 'Recreate' })
})

test('validates unique ports, environment, resources, dataset IDs and clean mount paths', () => {
  const port = { name: 'web', port: 443, exposure: 'Ingress' }
  const env = { name: 'MODE', value: 'prod' }
  const invalid = [
    { name: 'capabilities' },
    { replicas: -1 },
    { env: [env, env] },
    { ports: [port, port] },
    { ports: [{ ...port, name: 'a--b' }] },
    { ports: [{ ...port, port: 65536 }] },
    { commandMode: 'custom', command: [] },
    { cpu: 0 },
    { gpuCount: 1 },
    { extra: [{ name: 'cpu', value: '2' }] },
    { volumeMounts: [{ type: 2, subPath: '42', mountPath: '/data' }] },
    { volumeMounts: [{ type: 1, subPath: 'user/../public', mountPath: '/data' }] },
    { volumeMounts: [{ type: 1, subPath: 'public', mountPath: '/crater-start.sh' }] },
  ]
  for (const patch of invalid)
    assert.equal(schema.safeParse({ ...values(), ...patch }).success, false, JSON.stringify(patch))
})

test('probes preserve timing and omit HTTP paths in TCP mode', () => {
  const form = values()
  form.livenessProbe = { ...probeDefaults(), type: 'TCPSocket', failureThreshold: 6 }
  form.terminationGracePeriodSeconds = 0
  const tpl = createPayload(schema.parse(form)).template
  assert.equal('path' in tpl.livenessProbe, false)
  assert.equal(tpl.livenessProbe.failureThreshold, 6)
  assert.equal(tpl.terminationGracePeriodSeconds, 0)
  for (const patch of [
    { periodSeconds: 0 },
    { successThreshold: 2 },
    { type: 'HTTPGet', path: '//other-host' },
  ]) {
    assert.equal(
      schema.safeParse({ ...form, livenessProbe: { ...form.livenessProbe, ...patch } }).success,
      false
    )
  }
})

test('status reflects rollout, readiness, pause, dependencies and zero replicas', () => {
  for (const [patch, expected] of [
    [{}, 'running'],
    [{ rolling: true }, 'progressing'],
    [{ readyReplicas: 2 }, 'progressing'],
    [{ updatedReplicas: 1 }, 'progressing'],
    [{ reconcileHealth: 'Degraded' }, 'degraded'],
    [{ paused: true, rolling: true }, 'paused'],
    [{ replicas: 0 }, 'stopped'],
  ]) {
    assert.equal(statusOf({ ...sample, ...patch }), expected)
  }
})

// Exercise the list's actual column definitions with TanStack's in-memory row models.
function deploymentTable(admin, data, pageIndex = 0) {
  const source = readFileSync(
    new URL('../src/components/deployment/list.tsx', import.meta.url),
    'utf8'
  )
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2022,
      jsx: ts.JsxEmit.ReactJSX,
    },
  })
  const exports = {}
  const modules = {
    'react/jsx-runtime': jsxRuntime,
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    '@tanstack/react-router': { useNavigate: () => {} },
    '@tanstack/react-query': {
      useQuery: ({ refetchInterval }) => {
        assert.equal(refetchInterval, 15000)
        return { data }
      },
    },
    './model': { address, statusOf },
    './actions': { useActions: () => ({}) },
    './queries': {
      useDeployments: () => ({ admin, scope: 'test' }),
      useCapabilities: () => ({}),
    },
  }
  // TanStack checks filter functions against the current realm's Function constructor.
  const load = compileFunction(outputText, ['exports', 'require'])
  load(exports, (name) => modules[name] ?? {})
  const { columns, query, pageSizeOptions, toolbarConfig, getRowId } =
    exports.DeploymentList().props.children[0].props
  assert.deepEqual([...pageSizeOptions], [10, 20, 50, 100])
  const table = createTable({
    columns,
    data: query.data,
    getRowId,
    getCoreRowModel: getCoreRowModel(),
    getFilteredRowModel: getFilteredRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
    getSortedRowModel: getSortedRowModel(),
    autoResetPageIndex: false,
    onStateChange: (update) =>
      table.setOptions((options) => ({ ...options, state: update(options.state) })),
  })
  table.setOptions((options) => ({ ...options, state: table.initialState }))
  table.setPageIndex(pageIndex)
  return {
    table,
    search: table.getColumn(toolbarConfig.filterInput.key),
    status: table.getColumn(toolbarConfig.filterOptions[0].key),
  }
}

const services = Array.from({ length: 23 }, (_, i) => ({
  ...sample,
  uid: String(i),
  name: 'service-' + i,
  image: 'registry/app:v1',
  queue: 'GPU-team',
  userID: 9384,
  accountID: 7156,
  paused: i % 2 === 1,
}))

test('endpoint messages wrap inside the column while ready endpoints keep their full address on hover', () => {
  const host = 'inference-service-with-a-long-name.example.org'
  const port = { name: 'http', port: 8080, exposure: 'Ingress' }
  const data = [
    { ...services[0], network: { ports: [port] }, endpoints: [] },
    { ...services[1], network: { ports: [] } },
    { ...services[2], endpoints: [{ ...port, host }] },
  ]
  for (const admin of [false, true]) {
    const { table } = deploymentTable(admin, data)
    const { meta, cell } = table.getColumn('endpoints').columnDef
    assert.match(meta.className, /\bwhitespace-normal\b/)
    assert.match(meta.className, /\bwrap-anywhere\b/)
    const [pending, none, ready] = table
      .getRowModel()
      .rows.map((row) => renderToStaticMarkup(cell({ row })))
    assert.equal(pending, 'deployments.pending')
    assert.equal(none, 'deployments.none')
    assert.match(ready, /class="[^"]*\btruncate\b/)
    assert.ok(ready.includes('https://' + host))
  }
})

test('deployment search trims and folds case, restricts ID matches to admins and intersects status facets', () => {
  for (const admin of [false, true]) {
    const { table, search, status } = deploymentTable(admin, services)
    const count = () => table.getFilteredRowModel().rows.length
    for (const term of ['  REGISTRY/app ', 'gpu-TEAM', '  ']) {
      search.setFilterValue(term)
      assert.equal(count(), 23)
    }
    for (const id of ['9384', '7156']) {
      search.setFilterValue(id)
      assert.equal(count(), admin ? 23 : 0)
    }
    search.setFilterValue('Service-1')
    status.setFilterValue(['paused'])
    assert.equal(count(), 6)
    status.setFilterValue(['running', 'paused'])
    assert.equal(count(), 11)
    status.setFilterValue(['stopped'])
    assert.equal(count(), 0)
    table.resetColumnFilters()
    assert.equal(count(), 23)
  }
})

test('deployment pages use filtered totals and only fall back when a refresh removes the current page', () => {
  const { table, status } = deploymentTable(false, services, 2)
  const ids = () => table.getRowModel().rows.map((row) => row.id)
  assert.deepEqual(ids(), ['20', '21', '22'])
  const refresh = (data) => {
    table.setOptions((options) => ({ ...options, data }))
    const { pageIndex, pageSize } = table.getState().pagination
    return getClampedPageIndex(pageIndex, pageSize, table.getFilteredRowModel().rows.length)
  }
  assert.equal(getClampedPageIndex(2, 10, undefined), 2)
  assert.equal(refresh(services.slice(0, 21)), 2)
  assert.deepEqual(ids(), ['20'])
  assert.equal(refresh(services.slice(0, 20)), 1)
  status.setFilterValue(['paused'])
  assert.equal(refresh(services), 1)
  assert.equal(refresh([]), 0)
  refresh(services)
  table.resetColumnFilters()
  table.setPagination({ pageIndex: 0, pageSize: 20 })
  table.setSorting([{ id: 'name', desc: true }])
  assert.equal(ids().length, 20)
  assert.equal(ids()[0], '22')
  table.nextPage()
  assert.equal(ids().length, 3)
})

const deploymentTranslations = (locale) =>
  JSON.parse(
    readFileSync(
      new URL('../src/i18n/locales/' + locale + '/translation.json', import.meta.url),
      'utf8'
    )
  )

test('replica progress compares readiness with actual replicas and shows a differing target once', async () => {
  const t = await createInstance().init({
    lng: 'zhCN',
    resources: { zhCN: { translation: deploymentTranslations('zhCN') } },
  })
  for (const [replicas, actualReplicas, readyReplicas, primary, secondary] of [
    [1, 1, 1, '就绪 1 / 1'],
    [1, 1, 0, '就绪 0 / 1'],
    [1, 2, 1, '就绪 1 / 2', '期望 1'],
    [1, 2, 2, '就绪 2 / 2', '期望 1'],
    [3, 1, 1, '就绪 1 / 1', '期望 3'],
    [3, 0, 0, '当前 0 · 期望 3'],
    [0, 1, 0, '就绪 0 / 1', '期望 0'],
    [0, 0, 0, '0 / 0'],
  ]) {
    const result = replicaProgress({ ...sample, replicas, actualReplicas, readyReplicas }, t)
    assert.equal(result.primary, primary)
    assert.equal(result.secondary, secondary)
  }
})

test('deletion overrides every phase and only ready running Pods are labeled ready', () => {
  for (const phase of ['Pending', 'Running', 'Unknown', 'Succeeded', 'Failed', undefined]) {
    assert.equal(podStatus(phase, { deleting: true, ready: true }), 'Terminating')
  }
  assert.equal(podStatus('Pending', { ready: true }), 'Pending')
  assert.equal(podStatus('Running', { ready: true }), 'Ready')
  assert.equal(podStatus('Running', { ready: false }), 'NotReady')
  assert.equal(podStatus('Running'), 'Running')
  assert.equal(podStatus('Unknown', { ready: true }), 'Unknown')
})

test('Pod rows keep unhealthy instances, hide finished history and sort newest first within each group', () => {
  const podPhases = {
    exiting: 'Running',
    crashLoop: 'Running',
    finished: 'Succeeded',
    failed: 'Failed',
    pulling: 'Pending',
    unknown: 'Unknown',
    cleanup: 'Failed',
  }
  const d = {
    pods: Object.keys(podPhases),
    podPhases,
    podInfo: {
      exiting: { createdAt: '2026-03-05T00:00:00Z', isCurrent: false, deleting: true },
      crashLoop: { createdAt: '2026-03-01T00:00:00Z', isCurrent: true, ready: false },
      pulling: { createdAt: '2026-03-03T00:00:00Z', isCurrent: true },
      unknown: { createdAt: '2026-03-02T00:00:00Z' },
      cleanup: { createdAt: '2026-03-06T00:00:00Z', deleting: true },
    },
  }
  const { rows, mixed } = podRows(d)
  assert.deepEqual(
    rows.map(({ name, status }) => [name, status]),
    [
      ['pulling', 'Pending'],
      ['unknown', 'Unknown'],
      ['crashLoop', 'NotReady'],
      ['cleanup', 'Terminating'],
      ['exiting', 'Terminating'],
    ]
  )
  assert.ok(mixed)
  assert.ok(!podRows({ ...d, pods: ['pulling', 'unknown'] }).mixed)
  assert.ok(!podRows({ ...d, pods: ['crashLoop'] }).mixed)
  assert.deepEqual(podRows({ ...d, pods: ['failed', 'finished'] }).rows, [])
  assert.deepEqual(d.pods, Object.keys(podPhases))
})

test('rollout notices use confirmed versions and live readiness, then disappear on completion', () => {
  const t = (key, options) => [key, options]
  const current = { isCurrent: true, ready: false }
  const previous = { isCurrent: false, ready: true }
  const exiting = { ...previous, deleting: true }
  const notice = (podInfo, patch) =>
    rolloutNotice({ ...sample, rolling: true, pods: Object.keys(podInfo), podInfo, ...patch }, t)
  const waiting = { current, previous, another: previous, exiting }
  assert.deepEqual(notice(waiting), ['deployments.rolloutWaiting', { count: 2 }])
  assert.deepEqual(notice({ current: { ...current, ready: true }, exiting }, { replicas: 1 }), [
    'deployments.rolloutTerminating',
    undefined,
  ])
  const fallback = ['deployments.rolloutUpdating', undefined]
  assert.deepEqual(
    notice({ current: { ...current, ready: true }, previous, exiting }, { replicas: 2 }),
    fallback
  )
  assert.deepEqual(notice(waiting, { strategy: { type: 'Recreate' } }), fallback)
  assert.deepEqual(notice(waiting, { podInfo: undefined }), fallback)
  assert.deepEqual(notice({ ...waiting, unknown: { ready: true } }), fallback)
  assert.deepEqual(notice({ current, exiting }), fallback)
  assert.deepEqual(notice({ previous }), fallback)
  assert.deepEqual(notice({}), fallback)
  assert.equal(notice(waiting, { rolling: false }), undefined)
})

test('detail queries poll every three seconds only during rollout', () => {
  assert.equal(detailRefetchInterval({ state: {} }), 10000)
  assert.equal(detailRefetchInterval({ state: { data: { rolling: true } } }), 3000)
  assert.equal(detailRefetchInterval({ state: { data: { rolling: false } } }), 10000)
})

test('endpoint addresses distinguish TLS ingress, cluster DNS and allocated NodePorts', () => {
  assert.equal(address({ exposure: 'Ingress', host: 'test.example' }), 'https://test.example')
  assert.equal(address({ exposure: 'NodePort', host: 'node.example' }), undefined)
  assert.equal(address({ exposure: 'NodePort', host: '::1', nodePort: 30080 }), '[::1]:30080')
  assert.equal(address({ exposure: 'ClusterIP', service: 'internal', port: 80 }), 'internal:80')
})

test('deployment translations align in four languages, including interpolation and dynamic labels', () => {
  const dictionaries = ['zhCN', 'enUS', 'ja', 'ko'].map(deploymentTranslations)
  const keys = (d) =>
    Object.keys(d)
      .filter(
        (k) =>
          k.startsWith('deployments.') ||
          k.startsWith('resourceForm.vgpu') ||
          k === 'navigation.onlineServices'
      )
      .sort()
  const placeholders = (s) => s.match(/{{[^}]+}}/g)?.sort() ?? []
  for (const d of dictionaries) {
    assert.match(d['deployments.nodePortHint'], /{{min}}–{{max}}/)
    assert.deepEqual(keys(d), keys(dictionaries[0]))
    for (const k of keys(d)) {
      assert.ok(d[k].trim(), k)
      assert.deepEqual(placeholders(d[k]), placeholders(dictionaries[0][k]), k)
    }
  }
  const zh = dictionaries[0]
  for (const name of [
    'preferred',
    'required',
    'running',
    'stopped',
    'progressing',
    'degraded',
    'paused',
    'HTTPGet',
    'TCPSocket',
    'RollingUpdate',
    'Recreate',
    'Ingress',
    'NodePort',
    'ClusterIP',
    'readinessProbe',
    'livenessProbe',
    'startupProbe',
    'initialDelaySeconds',
    'periodSeconds',
    'timeoutSeconds',
    'successThreshold',
    'failureThreshold',
    'add.nodeSelector',
    'add.env',
    'add.extra',
    'add.args',
    'add.command',
    'phase.Running',
    'phase.Ready',
    'phase.NotReady',
    'phase.Terminating',
    'createdAt',
    'clone',
    'cloneHint',
    'phase.Pending',
    'phase.Failed',
    'phase.Succeeded',
    'phase.Unknown',
    ...['scale', 'delete', 'rollback', 'pause', 'resume', 'restart'].map((k) => 'confirm.' + k),
  ])
    assert.ok(zh['deployments.' + name], name)
  const sources = [
    'components/deployment',
    'routes/portal/deployments',
    'routes/admin/deployments',
  ].flatMap((dir) =>
    readdirSync(new URL('../src/' + dir + '/', import.meta.url), { recursive: true })
      .filter((f) => /\.tsx?$/.test(f))
      .map((f) => dir + '/' + f.replaceAll('\\', '/'))
  )
  for (const file of [
    ...sources,
    'components/codeblock/log-dialog.tsx',
    'components/codeblock/terminal-dialog.tsx',
  ]) {
    const code = readFileSync(new URL('../src/' + file, import.meta.url), 'utf8')
    for (const [, key] of code.matchAll(/['"](deployments\.[\w.]+)['"]/g))
      if (!key.endsWith('.')) assert.ok(zh[key], key)
    if (!sources.includes(file)) continue
    const ast = ts.createSourceFile(file, code, ts.ScriptTarget.Latest, true)
    function visit(node) {
      if (ts.isJsxText(node)) assert.doesNotMatch(node.text, /\p{L}/u, file)
      if (
        ts.isJsxAttribute(node) &&
        ['title', 'aria-label', 'placeholder', 'alt'].includes(node.name.getText(ast))
      )
        assert.ok(!ts.isStringLiteral(node.initializer), file)
      if (ts.isStringLiteral(node)) assert.doesNotMatch(node.text, /\p{Script=Han}/u, file)
      ts.forEachChild(node, visit)
    }
    visit(ast)
  }
})

const ingress = { name: 'web', port: 8080, exposure: 'Ingress' }
const nodePort = { name: 'tcp', port: 8080, exposure: 'NodePort' }

test('editor and network dialog use the configured NodePort range and translated bounds', () => {
  const caps = { nodePortMin: 20000, nodePortMax: 21000 }
  const t = (key, range) => (range ? `${key} ${range.min}–${range.max}` : key)
  const editor = deploymentSchema(t, caps)
  const dialog = portsSchema(t, caps)
  assert.deepEqual(nodePortRange(), { min: 30000, max: 32767 })
  assert.deepEqual(nodePortRange(caps), { min: 20000, max: 21000 })
  for (const value of [undefined, 20000, 20500, 21000, 19999, 21001, 30000]) {
    const ports = [{ ...nodePort, nodePort: value }]
    const valid = value == null || (value >= 20000 && value <= 21000)
    for (const result of [editor.safeParse({ ...values(), ports }), dialog.safeParse(ports)]) {
      assert.equal(result.success, valid)
      if (!valid)
        assert.equal(result.error.issues[0].message, 'deployments.nodePortHint 20000–21000')
    }
  }
})

test('optional hosts and node ports round-trip without persisting auto-allocated endpoints', () => {
  const d = {
    ...sample,
    network: { pdb: true, ports: [ingress, nodePort] },
    endpoints: [
      { ...ingress, host: 'assigned.example.org', service: 'http' },
      { ...nodePort, host: '10.0.0.1', nodePort: 32528, service: 'external' },
    ],
  }
  const v = initialValues(d)
  assert.deepEqual(v.ports, [ingress, nodePort])
  assert.deepEqual(updatePayload(schema.parse(v), d).network, d.network)
  v.ports[0].host = ' Demo.Example.org. '
  v.ports[1].nodePort = 30916
  assert.equal(d.network.ports[0].host, undefined)
  assert.equal(d.network.ports[1].nodePort, undefined)
  const next = createPayload(schema.parse(v))
  assert.deepEqual(next.network.ports, [
    { ...ingress, host: 'demo.example.org' },
    { ...nodePort, nodePort: 30916 },
  ])
  const base = { ...d, ...next }
  assert.deepEqual(updatePayload(schema.parse(initialValues(base)), base).network, next.network)
  assert.deepEqual(networkPayload(d, [{ ...ingress, host: ' ' }, nodePort]).network, d.network)
})

test('rules validate DNS labels, exposure, port range and duplicates', () => {
  const check = (ports) => schema.safeParse({ ...values(), ports }).success
  for (const host of ['demo', '58d03', 'app.example.org', ''])
    assert.ok(check([{ ...ingress, host }]))
  for (const host of [
    '*.example.com',
    'a..b',
    '-abc',
    'demo:42',
    'https://host',
    'foo/bar',
    'a'.repeat(64),
    '.',
  ])
    assert.ok(!check([{ ...ingress, host }]), host)
  for (const value of [30000, 32767]) assert.ok(check([{ ...nodePort, nodePort: value }]))
  for (const value of [0, 29999, 32768, 30000.1, NaN, '30916'])
    assert.ok(!check([{ ...nodePort, nodePort: value }]))
  assert.ok(!check([{ ...nodePort, host: 'test' }]))
  assert.ok(!check([{ ...ingress, nodePort: 30000 }]))
  assert.ok(
    !check([
      { ...ingress, host: 'Web.' },
      { ...ingress, name: 'other', host: 'web' },
    ])
  )
  assert.ok(
    !check([
      { ...nodePort, nodePort: 31500 },
      { ...nodePort, name: 'other', nodePort: 31500 },
    ])
  )
})

test('network updates retain the original version and PDB, strip stale fields and support removing all rules', () => {
  const d = { ...sample, network: { pdb: true, ports: [ingress] } }
  const changed = networkPayload(d, [
    { ...nodePort, host: 'old', nodePort: 32528 },
    { ...ingress, nodePort: 32000 },
  ])
  assert.deepEqual(changed, {
    resourceVersion: '902',
    network: { pdb: true, ports: [{ ...nodePort, nodePort: 32528 }, ingress] },
  })
  assert.deepEqual(networkPayload(d, []), {
    resourceVersion: '902',
    network: { pdb: true, ports: [] },
  })
  assert.deepEqual(
    networkPayload(d, [{ ...ingress, exposure: 'ClusterIP', host: 'old', nodePort: 30916 }]).network
      .ports,
    [{ ...ingress, exposure: 'ClusterIP' }]
  )
})

test('shmSize respects raw and standard memory limits, rejects overlapping mounts and can be removed', () => {
  for (const shmSize of ['4Gi', '16Gi', '4096Mi', '1.5Gi', '16G', '1e9']) {
    const d = { ...sample, ...createPayload(schema.parse({ ...values(), memory: 16, shmSize })) }
    assert.equal(d.template.shmSize, shmSize)
    const form = initialValues(d)
    assert.equal(form.shmSize, shmSize)
    assert.equal(updatePayload(schema.parse(form), d).template, d.template)
    form.image.imageLink = 'demo:v2'
    assert.equal(updatePayload(schema.parse(form), d).template.shmSize, shmSize)
    form.shmSize = ''
    assert.ok(!('shmSize' in updatePayload(schema.parse(form), d).template))
  }
  for (const shmSize of ['0', '0Gi', '-1Gi', '4GB', 'NaN', '1e999', '1025Mi', '2Gi'])
    assert.ok(!schema.safeParse({ ...values(), shmSize }).success, shmSize)
  const v = { ...values(), raw: true, memoryQuantity: '512Mi', shmSize: '0.5Gi' }
  assert.ok(schema.safeParse(v).success)
  assert.ok(!schema.safeParse({ ...v, shmSize: '537M' }).success)
  for (const mountPath of ['/dev', '/dev/shm', '/dev/shm/sub'])
    assert.ok(
      !schema.safeParse({ ...v, volumeMounts: [{ type: 1, subPath: 'user', mountPath }] }).success
    )
})

test('conflicts are classified by business code and saved failures take priority', () => {
  for (const [code, kind] of [
    [40902, 'version'],
    [40908, 'host'],
    [40909, 'nodePort'],
    [40910, 'adopting'],
    [40901, 'other'],
  ])
    assert.equal(deploymentError(code), kind)
  assert.equal(deploymentError(40909, { resourceVersion: '903', uid: 'demo' }), 'saved')
  assert.equal(deploymentError(50001, { resourceVersion: '904', uid: 'demo' }), 'saved')
  assert.ok(
    isAdopting({ ...sample, reconcileHealth: 'Degraded', reason: 'Network adoption in progress' })
  )
  assert.ok(!isAdopting({ ...sample, reconcileHealth: 'Degraded', reason: 'Other' }))
})

test('conflict markers prefer edited values and never highlight another exposure', () => {
  const old = { ...ingress, host: 'held' }
  const ports = [old, nodePort, { ...ingress, name: 'other', host: 'new' }]
  assert.deepEqual(conflictingRules('host', ports, [old]), [2])
  assert.deepEqual(conflictingRules('host', ports), [0, 2])
  assert.deepEqual(conflictingRules('nodePort', ports), [1])
})

test('monitoring recognizes GPU and vGPU resource keys without treating CPU services as GPU services', () => {
  assert.ok(!hasGpu(sample))
  assert.ok(!hasGpu({}))
  assert.ok(hasGpu(gpuDeployment()))
  assert.ok(hasGpu({ template: { resources: { 'nvidia.com/gpu': '1' } } }))
})

test('network and monitor labels exist in every locale and JSX cannot hide untranslated text in expressions', () => {
  for (const locale of ['zhCN', 'enUS', 'ja', 'ko']) {
    const dict = JSON.parse(
      readFileSync(
        new URL('../src/i18n/locales/' + locale + '/translation.json', import.meta.url),
        'utf8'
      )
    )
    for (const key of [
      'externalAccess',
      'rules',
      'manageRules',
      'ingressRules',
      'nodePortRules',
      'ClusterIP',
      'host',
      'nodePort',
      'shmSize',
      'versionConflict',
      'hostConflict',
      'nodePortConflict',
      'adopting',
      'savedDegraded',
      'basicMonitor',
      'gpuMonitor',
      'unscheduled',
      'noMonitor',
      'monitor',
    ])
      assert.ok(dict['deployments.' + key]?.trim(), locale + ' ' + key)
  }
  for (const file of [
    'network-dialog.tsx',
    'pod-dialogs.tsx',
    'pods.tsx',
    'fields.tsx',
    'editor.tsx',
    'detail.tsx',
  ]) {
    const source = readFileSync(
      new URL('../src/components/deployment/' + file, import.meta.url),
      'utf8'
    )
    const ast = ts.createSourceFile(file, source, ts.ScriptTarget.Latest, true)
    function visit(node) {
      if (
        ts.isJsxExpression(node) &&
        node.expression &&
        ts.isStringLiteralLike(node.expression) &&
        !ts.isJsxAttribute(node.parent)
      )
        assert.doesNotMatch(node.expression.text, /\p{L}/u, file)
      if (
        ts.isJsxAttribute(node) &&
        ['aria-description', 'description', 'label', 'help'].includes(node.name.getText(ast))
      )
        assert.ok(!ts.isStringLiteral(node.initializer), file)
      ts.forEachChild(node, visit)
    }
    visit(ast)
  }
})

test('cloning preserves configuration and clears the service name and port reservations', () => {
  const d = gpuDeployment()
  Object.assign(d.template, {
    commandMode: 'custom',
    command: ['/bin/sh', '-c'],
    args: ['echo ready'],
    useCraterStartScript: true,
    env: [{ name: 'MODE', value: 'demo' }],
    volumeMounts: [
      { type: 1, subPath: 'user/input', mountPath: '/input' },
      { type: 2, datasetID: 42, mountPath: '/dataset' },
    ],
    shmSize: '512Mi',
    nodeSelector: { region: 'east' },
    haMode: 'required',
    startupProbe: probeDefaults({ path: '/startup', failureThreshold: 15 }),
    readinessProbe: probeDefaults({ path: '/ready', successThreshold: 2 }),
    livenessProbe: probeDefaults({ path: '/live', timeoutSeconds: 3 }),
    terminationGracePeriodSeconds: 0,
  })
  d.strategy = { type: 'RollingUpdate', maxSurge: '0', maxUnavailable: '25%' }
  d.network = {
    pdb: true,
    ports: [
      { ...ingress, host: 'web.example.org' },
      { ...ingress, name: 'api', port: 8081, host: 'api.example.org' },
      { ...nodePort, nodePort: 30080 },
      { ...nodePort, name: 'metrics', port: 9090, nodePort: 30900 },
      { name: 'local', port: 8000, exposure: 'ClusterIP' },
    ],
  }
  const original = structuredClone(d)
  const form = cloneValues(d, discovery)
  assert.equal(form.name, '')
  assert.equal(schema.safeParse(form).success, false)
  assert.ok(!('resourceVersion' in form))
  assert.ok(form.ports.every((p) => p.host === '' && p.nodePort === undefined))
  assert.equal(form.gpuModel, gpu)
  form.name = 'new-web'
  const payload = createPayload(schema.parse(form))
  assert.deepEqual(payload, {
    name: 'new-web',
    replicas: d.replicas,
    template: d.template,
    strategy: d.strategy,
    network: {
      pdb: true,
      ports: d.network.ports.map(({ name, port, exposure }) => ({ name, port, exposure })),
    },
  })
  form.env[0].value = 'changed'
  assert.deepEqual(d, original)
})

test('a stopped service named new can be cloned without inheriting its identity', () => {
  assert.ok(isDeploymentName('new'))
  for (const invalid of ['capabilities', '..', '', 'a'.repeat(64), ['demo'], null])
    assert.ok(!isDeploymentName(invalid))
  const form = cloneValues({
    ...sample,
    name: 'new',
    replicas: 0,
    strategy: { type: 'Recreate' },
    network: { pdb: false, ports: null },
  })
  assert.equal(form.name, '')
  assert.equal(form.replicas, 0)
  assert.deepEqual(form.ports, [])
  assert.deepEqual(form.strategy, { type: 'Recreate' })
})
