// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { QueryClient, QueryObserver } from '@tanstack/react-query'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'
import { renderToStaticMarkup } from 'react-dom/server'
import * as jsx from 'react/jsx-runtime'
import ts from 'typescript'

import * as accountScope from '../src/services/query/account-list-scope.ts'
import { datasetMountListKey } from '../src/services/query/pagination-cache.ts'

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

const rows = Array.from({ length: 201 }, (_, i) => ({
  id: i + 1,
  name: i === 0 || i === 200 ? 'shared-name' : 'data-' + i,
  type: i === 200 ? 'model' : 'dataset',
  url: i === 1 ? 'public/Models' : 'public/Models/org/resource-' + i,
  extra: { tag: [] },
  userInfo: { nickname: 'Owner', username: 'owner-' + i },
}))

test('complete selectors read all authorized candidates in one request, including model grouping', async () => {
  const requests = []
  const { apiGetDataset } = load('services/api/dataset.ts', {
    '@/services/client': {
      apiV1Get: async (path, options) => {
        const params = new URLSearchParams(options.searchParams)
        requests.push({ path, params, signal: options.signal })
        const type = params.get('type')
        return { data: rows.filter((row) => !type || type === row.type) }
      },
    },
  })
  const { signal } = new AbortController()
  assert.deepEqual((await apiGetDataset(signal)).data, rows)
  assert.deepEqual((await apiGetDataset(signal, 'model')).data, [rows.at(-1)])
  assert.equal(requests.length, 2)
  for (const request of requests) {
    assert.equal(request.path, 'dataset/mydataset')
    assert.equal(request.params.get('sort'), '-createdAt')
    assert.equal(request.params.has('page') || request.params.has('page_size'), false)
    assert.equal(request.signal, signal)
  }
})

test('mount selector distinguishes loading, failure and empty, retries, and picks same-name resources by ID within account', async (t) => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  let scope = 'account-a'
  let response = new Error('HTTP 503')
  let observer
  let unsubscribe
  const { useDatasetMountCandidates } = load('hooks/use-dataset-mount-candidates.ts', {
    react: { useMemo: (compute) => compute() },
    '@/utils/resource-path-policy': {
      isBlockedResourcePath: (path, blockedPaths) => blockedPaths.includes(path),
    },
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    '@tanstack/react-query': {
      useQuery: (options) => {
        if (!observer) {
          observer = new QueryObserver(client, options)
          unsubscribe = observer.subscribe(() => {})
        } else {
          observer.setOptions(options)
        }
        return observer.getCurrentResult()
      },
    },
    '@/hooks/use-account-list-scope': {
      useAccountListScope: () => {
        const current = scope
        return { scope, isCurrentScope: () => current === scope }
      },
    },
    '@/services/query/account-list-scope': accountScope,
    '@/services/query/pagination-cache': { datasetMountListKey },
    '@/services/api/dataset': {
      apiGetDataset: async () => {
        if (response instanceof Error) throw response
        return { data: response }
      },
    },
  })
  const { ListQueryField } = load('components/form/list-query-field.tsx', {
    'react/jsx-runtime': jsx,
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    '@/components/ui/button': { Button: 'button' },
  })
  const { DatasetMountSelect } = load('components/form/dataset-mount-select.tsx', {
    'react/jsx-runtime': jsx,
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    '@/components/ui/button': { Button: 'button' },
    '@/components/form/list-query-field': { ListQueryField },
    '@/components/form/combobox': { default: 'mock-combobox' },
    '@/components/form/dataset-item': { default: 'mock-dataset-item' },
  })
  t.after(() => {
    unsubscribe()
    client.clear()
  })
  const selections = []
  const batches = []
  const render = () =>
    DatasetMountSelect({
      ...useDatasetMountCandidates(['public/Models']),
      current: '',
      disabled: false,
      onSelect: (item) => selections.push(item),
      onMultiSelect: (items, path) => batches.push({ items, path }),
    })
  assert.match(renderToStaticMarkup(render()), /common.loading/)
  await setImmediate()
  const failure = render()
  assert.match(renderToStaticMarkup(failure), /role="alert".*dataList.loadError.*dataList.retry/)
  response = rows
  ListQueryField(failure.props).props.children[1].props.onClick()
  await setImmediate()
  const selector = render().props
  assert.equal(selector.items.length, 201)
  assert.notEqual(selector.items[0].label, selector.items.at(-1).label)
  assert.notEqual(selector.items[0].selectedLabel, selector.items.at(-1).selectedLabel)
  selector.handleSelect('201')
  assert.deepEqual(selections, [rows.at(-1)])
  assert.deepEqual(selector.disabledValues, ['2'])
  selector.handleSelect('2')
  selector.handleMultiSelect(['1', '2'], '/mnt/data')
  selector.handleMultiSelect(['1', 'unknown'], '/mnt/data')
  assert.deepEqual(selections, [rows.at(-1)])
  assert.deepEqual(batches, [])
  selector.handleMultiSelect(['1', '201'], '/mnt/data')
  const expectedBatch = { items: [rows[0], rows.at(-1)], path: '/mnt/data' }
  assert.deepEqual(batches, [expectedBatch])

  response = new Error('access changed')
  await observer.refetch()
  assert.match(renderToStaticMarkup(render()), /role="alert"/)
  assert.equal(client.getQueryData([...datasetMountListKey, scope]).data.length, 201)

  scope = 'account-b'
  selector.handleSelect('1')
  selector.handleMultiSelect(['1', '201'], '/mnt/data')
  assert.deepEqual(selections, [rows.at(-1)])
  assert.deepEqual(batches, [expectedBatch])
  response = []
  assert.match(renderToStaticMarkup(render()), /common.loading/)
  await setImmediate()
  assert.match(renderToStaticMarkup(render()), /volumeMounts.noCandidates/)
})

test('account changes invalidate selected data mounts but preserve initial template and file inputs', () => {
  let scope
  const refs = []
  let refIndex = 0
  const createElement = (type, props) => ({ type, props })
  const elements = (element) => {
    if (Array.isArray(element)) return element.flatMap(elements)
    return element?.props ? [element, ...elements(element.props.children)] : []
  }
  const { VolumeMountsCard } = load('components/form/data-mount-form-field.tsx', {
    react: {
      useEffect: (effect) => effect(),
      useRef: (initialValue) => (refs[refIndex++] ??= { current: initialValue }),
      useState: (initialValue) => [initialValue, () => {}],
    },
    'react/jsx-runtime': { jsx: createElement, jsxs: createElement },
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    'react-hook-form': {
      useFieldArray: () => ({
        fields: volumeMounts.map((_, index) => ({ id: String(index) })),
        insert: (index, mounts) => volumeMounts.splice(index, 0, ...mounts),
      }),
    },
    '@/components/ui/form': { FormField: 'mock-field' },
    '@/components/form/dataset-mount-select': { DatasetMountSelect: 'mock-selector' },
    '@/lib/utils': { cn: () => '' },
    jotai: { useAtomValue: () => ({ name: 'fixture' }) },
    '@/hooks/use-resource-path-policy': { useResourcePathPolicy: () => ({ blockedPaths: [] }) },
    '@/hooks/use-dataset-mount-candidates': {
      useDatasetMountCandidates: () => ({ scope, candidates: { data: [] } }),
    },
    '@/utils/form': { VolumeMountType: { FileType: 1, DataType: 2 } },
  })
  const fileMount = { type: 1, subPath: 'home', mountPath: '/home/fixture' }
  const templateMount = { type: 2, subPath: '201', datasetID: 201, mountPath: '/custom-path' }
  const volumeMounts = [fileMount, templateMount]
  const changes = []
  const form = {
    watch: () => ({ volumeMounts }),
    getValues: () => volumeMounts,
    setValue: (path, value) => {
      changes.push(path)
      volumeMounts[Number(path.split('.')[1])] = value
    },
  }
  const render = () => {
    refIndex = 0
    return VolumeMountsCard({ form })
  }
  render()
  scope = 'account-a'
  render()
  render()
  assert.deepEqual(changes, [])
  assert.equal(volumeMounts[1], templateMount)
  scope = undefined
  render()
  scope = 'account-b'
  render()
  assert.deepEqual(changes, ['volumeMounts.1'])
  assert.equal(volumeMounts[0], fileMount)
  assert.deepEqual(volumeMounts[1], { type: 2, subPath: '', mountPath: '' })

  volumeMounts[1] = templateMount
  scope = 'account-c'
  render()
  assert.deepEqual(changes, ['volumeMounts.1', 'volumeMounts.1'])

  const sourceField = elements(render()).find(
    (element) => element.type === 'mock-field' && element.props.name === 'volumeMounts.1.subPath'
  )
  const selector = elements(sourceField.props.render({ field: { value: '' } })).find(
    (element) => element.type === 'mock-selector'
  )
  selector.props.onMultiSelect(
    [
      { id: 10, name: 'org-a/same-name' },
      { id: 20, name: 'org-b/same-name' },
    ],
    '/workspace/models/'
  )
  assert.deepEqual(volumeMounts, [
    fileMount,
    { type: 2, datasetID: 10, subPath: '10', mountPath: '/workspace/models/same-name-10' },
    { type: 2, datasetID: 20, subPath: '20', mountPath: '/workspace/models/same-name-20' },
  ])
})
