import { MutationObserver, QueryObserver, useIsMutating } from '@tanstack/react-query'
import assert from 'node:assert/strict'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'
import * as React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import * as jsx from 'react/jsx-runtime'
import { z } from 'zod'

import { loadDatasetEditValues } from '../src/components/file/dataset-edit-values.ts'
import { datasetFieldsSchema } from '../src/components/file/dataset-form-schema.ts'
import { accountListQueryOptions } from '../src/services/query/account-list-scope.ts'
import {
  invalidateDatasetDetails as invalidateDetails,
  readDatasetDetail,
} from '../src/services/query/dataset-detail-cache.ts'
import { datasetShareKey, invalidateDatasetLists } from '../src/services/query/pagination-cache.ts'
import { compileComponent, findElement } from './component-fixtures.mjs'
import { testQueryClient } from './query-client-fixture.mjs'

const loadForm = compileComponent('components/file/data-update-form.tsx')
const loadDetail = compileComponent('components/file/data-detail.tsx')
const loadAdminRoute = compileComponent('routes/admin/data/$id.tsx')
const loadPortalModelRoute = compileComponent('routes/portal/data/models/$id.tsx')
const loadPortalDatasetRoute = compileComponent('routes/portal/data/datasets/$id.tsx')

function mountEditor(
  loadValues,
  getProps = () => ({ datasetId: 7 }),
  saveClient,
  update = async () => ({ code: 0 })
) {
  const hooks = []
  const resets = []
  const errors = []
  const writes = []
  const successes = []
  const focusCalls = []
  const form = {
    reset: (values) => resets.push(values),
    handleSubmit: (submit) => submit,
    setFocus: (...args) => focusCalls.push(args),
  }
  let mutationKey
  let saving
  let hookIndex = 0
  const imports = {
    'react/jsx-runtime': jsx,
    zod: { z },
    react: {
      useState: (initial) => {
        const state = (hooks[hookIndex++] ??= { value: initial })
        return [state.value, (value) => (state.value = value)]
      },
      useRef: (initial) => (hooks[hookIndex++] ??= { current: initial }),
      useEffect: (effect, deps) => {
        const index = hookIndex++
        const previous = hooks[index]
        if (!previous || deps.some((dep, i) => !Object.is(dep, previous.deps[i]))) {
          previous?.cleanup?.()
          hooks[index] = { deps, cleanup: effect() }
        }
      },
    },
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    'react-hook-form': {
      useForm: () => form,
    },
    '@hookform/resolvers/zod': { zodResolver: () => () => {} },
    '@tanstack/react-query': {
      useMutation: (options) => {
        mutationKey = options.mutationKey
        return {
          mutate: (values) => {
            writes.push(values)
            if (saveClient) {
              saving = new MutationObserver(saveClient, options).mutate(values)
              void saving.catch(() => {})
            }
          },
          isPending: false,
        }
      },
    },
    '@/components/file/dataset-form-schema': { datasetFieldsSchema },
    '@/components/ui/dialog': { DialogContent: 'dialog-content' },
    sonner: {
      toast: {
        error: (error) => errors.push(error),
        success: (success) => successes.push(success),
      },
    },
    '@/services/api/dataset': { apiDatasetUpdate: update },
    '@/utils/toast': { showErrorToast: (error) => errors.push(error) },
  }
  const { DatasetUpdateForm } = loadForm(imports)
  return {
    render: () => {
      hookIndex = 0
      return DatasetUpdateForm({ ...getProps(), loadValues })
    },
    unmount: () => {
      for (const hook of hooks) hook.cleanup?.()
    },
    resets,
    errors,
    successes,
    writes,
    focusCalls,
    mutationKey: () => mutationKey,
    saved: () => saving,
  }
}

for (const focusTarget of ['dialog', 'body', 'close button']) {
  test(`when loading ends, the editor respects focus on the ${focusTarget}`, async () => {
    const read = Promise.withResolvers()
    const editor = mountEditor(() => read.promise)
    const opening = editor.render().props.onOpenChange(true)
    const loading = editor.render()
    const ownerDocument = { body: {} }
    const dialog = { ownerDocument }
    const content = findElement(loading, (node) => node.type === 'dialog-content')
    if (content.props.ref) content.props.ref.current = dialog

    // Removing the focused loading button can leave focus on the body or the dialog.
    const targets = { body: ownerDocument.body, dialog, 'close button': {} }
    ownerDocument.activeElement = targets[focusTarget]
    read.resolve({ datasetName: 'Images' })
    await opening
    assert.deepEqual(editor.focusCalls, [])
    editor.render()
    const expected = focusTarget === 'close button' ? [] : [['datasetName', { shouldSelect: true }]]
    assert.deepEqual(editor.focusCalls, expected)
  })
}

function renderDetail(client, datasetId, options = {}) {
  const dataset = {
    name: 'Images',
    extra: { editable: true },
    userInfo: { username: 'owner' },
    ...options.dataset,
  }
  const scope = options.scope ?? 'active account'
  const queryOptions = []
  const { SharedResourceTable } = loadDetail({
    react: {
      ...React,
      useState: (initial) =>
        React.useState(initial === false && options.validated ? true : initial),
    },
    'react/jsx-runtime': jsx,
    '@tanstack/react-query': {
      useIsMutating: (filters) => useIsMutating(filters, client),
      useQueryClient: () => client,
      useQuery: (query) => {
        queryOptions.push(query)
        if (query.queryKey?.[1] !== 'detail') return {}
        return {
          data: [dataset],
          isSuccess: true,
          isFetchedAfterMount: true,
          refetch: async () => ({ data: [dataset] }),
          ...options.result,
        }
      },
      useMutation: () => ({}),
    },
    '@tanstack/react-router': { useRouter: () => ({}), useMatch: () => String(datasetId) },
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    jotai: {
      useAtomValue: () => options.portal && { name: 'owner' },
      useSetAtom: () => () => {},
    },
    '@/hooks/use-account-list-scope': {
      useAccountListScope: () => ({ scope, isCurrentScope: () => true }),
    },
    '@/hooks/use-admin': { default: () => !options.portal },
    '@/services/query/account-list-scope': { accountListQueryOptions },
    '@/services/query/pagination-cache': { datasetShareKey, invalidateDatasetLists },
    '@/services/query/data': {
      queryDatasetDetail: (id, role, account) => ({
        queryKey: ['data', 'detail', id, role, account],
      }),
    },
    '@/services/query/dataset-detail-cache': {
      invalidateDatasetDetails: options.invalidateDatasetDetails ?? invalidateDetails,
    },
    '@/services/query/dataset-files': {
      datasetFilesLocation: (id, root) => ({ pathname: '', queryKey: ['datasetfiles', id, root] }),
    },
    './dataset-edit-values': { loadDatasetEditValues },
  })
  const loadRoute =
    options.portal === 'model'
      ? loadPortalModelRoute
      : options.portal === 'dataset'
        ? loadPortalDatasetRoute
        : loadAdminRoute
  const { Route } = loadRoute({
    'react/jsx-runtime': jsx,
    '@tanstack/react-router': {
      createFileRoute: () => (config) => ({
        ...config,
        useParams: () => ({ id: String(datasetId) }),
        useSearch: () => ({ tab: 'datasetFiles' }),
        useNavigate: () => () => {},
      }),
    },
    '@/components/file/data-detail': { SharedResourceTable },
  })
  let page
  function Harness() {
    const route = Route.component()
    const resource = route.type(route.props)
    page = resource.type(resource.props)
    return null
  }
  renderToStaticMarkup(jsx.jsx(Harness, {}))
  return { page, queryOptions }
}

function detailEditorProps(client, datasetId, options) {
  const { page } = renderDetail(client, datasetId, options)
  return findElement(page.props.header, (node) => typeof node.props.loadValues === 'function').props
}

for (const [type, portal, expectedType] of [
  ['dataset', undefined, 'dataset'],
  ['model', undefined, 'model'],
  ['sharefile', undefined, 'sharefile'],
  [undefined, undefined, 'dataset'],
  ['model', 'dataset', 'model'],
  ['dataset', 'model', 'dataset'],
  [undefined, 'model', 'model'],
]) {
  test(`saving a ${type ?? 'legacy untyped resource'} from the ${portal ?? 'admin'} route refreshes the ${expectedType} list`, async (t) => {
    const client = testQueryClient(t)
    const scope = 'active account'
    const listKeys = ['dataset', 'model', 'sharefile'].map((kind) => ['data', kind, scope])
    const adminList = ['remote-list', 'admin-datasets', { page: 1 }]
    for (const key of [...listKeys, adminList]) client.setQueryData(key, ['Previous name'])
    client.setQueryData(['data', 'detail', 7, portal ? 'user' : 'admin', scope], { data: [] })

    const props = detailEditorProps(client, 7, { scope, portal, dataset: { type } })
    const editor = mountEditor(props.loadValues, () => props, client)
    await editor.render().props.onOpenChange(true)
    const [values] = editor.resets
    assert.equal(values.datasetName, 'Images')
    const form = findElement(editor.render(), (node) => node.type === 'form')
    form.props.onSubmit({ ...values, datasetName: 'Renamed' })
    await editor.saved()

    assert.equal(client.getQueryState(adminList).isInvalidated, true)
    const invalidatedLists = listKeys.filter((key) => client.getQueryState(key).isInvalidated)
    assert.deepEqual(
      invalidatedLists.map((key) => key[1]),
      [expectedType]
    )
    for (const queryKey of [adminList, ...invalidatedLists]) {
      const rows = await client.fetchQuery({
        queryKey,
        staleTime: Infinity,
        queryFn: async () => ['Renamed'],
      })
      assert.deepEqual(rows, ['Renamed'])
    }
    assert.equal(props.type, expectedType)
  })
}

test('an open editor joins successive save refreshes and focuses the latest values', async (t) => {
  const client = testQueryClient(t)
  const details = (name) => ({
    data: [{ name, extra: { editable: true }, userInfo: { username: 'owner' } }],
  })
  const queryKey = ['data', 'detail', 7, 'admin', 'active account']
  client.setQueryData(queryKey, details('Original dataset'))
  const requests = []
  const observer = new QueryObserver(client, {
    queryKey,
    staleTime: Infinity,
    queryFn: ({ signal }) => {
      const read = Promise.withResolvers()
      requests.push({ ...read, signal })
      return read.promise
    },
    select: ({ data }) => data,
  })
  t.after(observer.subscribe(() => {}))
  const getProps = () =>
    detailEditorProps(client, 7, { result: observer.getCurrentResult(), validated: true })
  const editor = mountEditor(() => getProps().loadValues(), getProps)
  const opening = editor.render().props.onOpenChange(true)
  const loading = editor.render()
  const body = {}
  findElement(loading, ({ type }) => type === 'dialog-content').props.ref.current = {
    ownerDocument: { body, activeElement: body },
  }

  const saves = [invalidateDetails(client, 7), invalidateDetails(client, 7)]
  assert.deepEqual(
    requests.map(({ signal }) => signal.aborted),
    [true, true, false]
  )
  await setImmediate()
  assert.equal(editor.render().props.open, true)
  assert.deepEqual(editor.resets, [])

  requests.at(-1).resolve(details('Latest save'))
  await Promise.all([opening, ...saves])
  const ready = editor.render()
  assert.equal(ready.props.open, true)
  assert.equal(editor.resets[0].datasetName, 'Latest save')
  assert.deepEqual(editor.focusCalls, [['datasetName', { shouldSelect: true }]])
  assert.deepEqual(editor.errors, [])

  requests[1].resolve(details('First save'))
  requests[0].resolve(details('Pre-save read'))
  await setImmediate()
  assert.equal(observer.getCurrentResult().data[0].name, 'Latest save')
})

test('reopening and denied detail reads do not display cached resources or fetch their files', (t) => {
  const client = testQueryClient(t)
  const reopening = renderDetail(client, 7, { result: { isFetchedAfterMount: false } })
  assert.equal(reopening.page.props.children, 'common.loading')
  assert.equal(
    reopening.queryOptions.find(({ queryKey }) => queryKey[0] === 'datasetfiles').enabled,
    false
  )

  const denied = renderDetail(client, 7, { validated: true, result: { data: [] } })
  assert.ok(
    findElement(denied.page, (node) => node.props.children === 'sharedResource.detail.unavailable')
  )
  assert.equal(
    denied.queryOptions.find(({ queryKey }) => queryKey[0] === 'datasetfiles').enabled,
    false
  )
})

test('a temporary error after an unavailable result can be retried without revealing old data', async (t) => {
  const client = testQueryClient(t)
  const available = (name) => ({
    code: 0,
    data: [{ name, extra: { editable: true }, userInfo: { username: 'owner' } }],
  })
  let response = available('Original dataset')
  const observer = new QueryObserver(client, {
    queryKey: ['data', 'detail', 7, 'admin', 'active account'],
    queryFn: () => readDatasetDetail(async () => response),
    select: (result) => result.data,
    retry: false,
  })
  let retry
  const options = {
    validated: true,
    get result() {
      return {
        ...observer.getCurrentResult(),
        refetch: () => (retry = observer.refetch()),
      }
    },
  }
  const render = () => renderDetail(client, 7, options)
  const text = (page, key) => findElement(page, ({ props }) => props.children === key)
  const filesEnabled = (queries) =>
    queries.find(({ queryKey }) => queryKey[0] === 'datasetfiles').enabled

  await observer.refetch()
  assert.equal(render().page.props.header.props.title, 'Original dataset')

  response = { code: 40401, msg: 'Dataset not found' }
  await observer.refetch()
  const denied = render()
  assert.ok(text(denied.page, 'sharedResource.detail.unavailable'))
  assert.equal(filesEnabled(denied.queryOptions), false)

  response = { code: 50002, msg: 'Database error' }
  await observer.refetch()
  const failed = render()
  assert.ok(text(failed.page, 'sharedResource.detail.loadFailed'))
  assert.equal(failed.page.props.header, undefined)
  assert.equal(filesEnabled(failed.queryOptions), false)

  response = available('Recovered dataset')
  text(failed.page, 'dataList.retry').props.onClick()
  await retry
  const recovered = render()
  assert.equal(recovered.page.props.header.props.title, 'Recovered dataset')
  assert.equal(filesEnabled(recovered.queryOptions), true)
})

test('a successful save closes the editor even when refreshing the details fails', async (t) => {
  const client = testQueryClient(t)
  const retry = t.mock.fn()
  let failed = false
  const invalidateDatasetDetails = t.mock.fn(() => {
    failed = true
  })
  const options = {
    validated: true,
    invalidateDatasetDetails,
    scope: 'test-account',
    get result() {
      return { isError: failed, isSuccess: !failed, refetch: retry }
    },
  }
  const editor = mountEditor(
    async () => ({ datasetName: 'Renamed' }),
    () => detailEditorProps(client, 7, options),
    client
  )
  await editor.render().props.onOpenChange(true)
  findElement(editor.render(), (node) => node.type === 'form').props.onSubmit({
    datasetName: 'Renamed',
  })
  await editor.saved()

  assert.equal(invalidateDatasetDetails.mock.callCount(), 1)
  assert.equal(editor.render().props.open, false)
  assert.deepEqual(editor.successes, ['dataset.toast.success'])
  assert.deepEqual(editor.errors, [])
  const { page, queryOptions } = renderDetail(client, 7, options)
  assert.equal(page.props.header.props.title, 'Images')
  assert.ok(
    findElement(
      page.props.notice,
      (node) => node.props.children === 'sharedResource.detail.refreshFailed'
    )
  )
  findElement(page.props.notice, (node) => node.props.children === 'dataList.retry').props.onClick()
  assert.equal(retry.mock.callCount(), 1)
  assert.equal(editor.writes.length, 1)
  assert.equal(
    queryOptions.find(({ queryKey }) => queryKey[0] === 'datasetfiles').queryKey.at(-1),
    'test-account'
  )
})

test('a failed update reports its error once and keeps the editor open', async (t) => {
  const failure = new Error('Update failed')
  const editor = mountEditor(
    async () => ({ datasetName: 'Images' }),
    undefined,
    testQueryClient(t),
    async () => {
      throw failure
    }
  )
  await editor.render().props.onOpenChange(true)
  findElement(editor.render(), (node) => node.type === 'form').props.onSubmit({
    datasetName: 'Renamed',
  })

  await assert.rejects(editor.saved(), failure)
  assert.equal(editor.render().props.open, true)
  assert.deepEqual(editor.errors, [failure])
  assert.deepEqual(editor.successes, [])
})

for (const saveFails of [false, true]) {
  test(`reopening waits only for the same dataset's save to ${saveFails ? 'fail' : 'succeed'}`, async (t) => {
    const client = testQueryClient(t)
    const pending = Promise.withResolvers()
    let description = 'Original description'
    const getProps = () => detailEditorProps(client, 7)
    const read = t.mock.fn(async () => ({ datasetName: 'Images', describe: description }))
    const first = mountEditor(read, getProps)
    first.render()
    const observer = new MutationObserver(client, {
      mutationKey: first.mutationKey(),
      mutationFn: async () => {
        await pending.promise
        description = 'Saved description'
      },
    })
    const unsubscribe = observer.subscribe(() => {})
    const saving = observer.mutate()
    unsubscribe()
    first.unmount()

    const same = mountEditor(read, getProps)
    const other = mountEditor(read, () => detailEditorProps(client, 8))
    const editTrigger = (editor) =>
      findElement(editor.render(), (node) => node.props.title === 'dataset.form.editTitle').props
    assert.equal(editTrigger(same)['aria-disabled'], true)
    assert.equal(editTrigger(other)['aria-disabled'], false)
    await same.render().props.onOpenChange(true)
    assert.equal(read.mock.callCount(), 0)
    assert.deepEqual(same.resets, [])
    await other.render().props.onOpenChange(true)
    assert.equal(other.resets.length, 1)

    if (saveFails) {
      pending.reject(new Error('Save failed'))
      await assert.rejects(saving, /Save failed/)
    } else {
      pending.resolve()
      await saving
    }
    assert.equal(editTrigger(same)['aria-disabled'], false)
    await same.render().props.onOpenChange(true)
    const [values] = same.resets
    assert.equal(values.describe, saveFails ? 'Original description' : 'Saved description')
    const form = findElement(same.render(), (node) => node.type === 'form')
    await form.props.onSubmit({ ...values, datasetName: 'Renamed images' })
    assert.deepEqual(same.writes, [{ datasetName: 'Renamed images', describe: values.describe }])
  })
}

test('closing during a save leaves the edit trigger focusable without reopening the dialog', async (t) => {
  let isSaving = false
  const read = t.mock.fn(async () => ({ datasetName: 'Images' }))
  const editor = mountEditor(read, () => ({ datasetId: 7, isSaving }))
  await editor.render().props.onOpenChange(true)
  isSaving = true
  await editor.render().props.onOpenChange(false)

  const closed = editor.render()
  assert.equal(closed.props.open, false)
  const trigger = findElement(closed, (node) => node.props.title === 'dataset.form.editTitle')
  assert.equal(trigger.props['aria-disabled'], true)
  assert.ok(!trigger.props.disabled && (trigger.props.tabIndex ?? 0) >= 0)
  await closed.props.onOpenChange(true)
  assert.equal(editor.render().props.open, false)
  assert.equal(read.mock.callCount(), 1)
})

test('edit claims the dialog while loading and a cancelled read cannot reopen it', async () => {
  const read = Promise.withResolvers()
  const editor = mountEditor(() => read.promise)
  const opening = editor.render().props.onOpenChange(true)

  const loading = editor.render()
  assert.equal(loading.props.open, true)
  assert.ok(findElement(loading, (node) => node.props.role === 'status'))
  const form = findElement(loading, (node) => node.type === 'form')
  assert.equal(form.props.hidden, true)
  await form.props.onSubmit({ datasetName: 'Incomplete' })
  assert.deepEqual(editor.writes, [])

  findElement(loading, (node) => node.props.children === 'common.cancel').props.onClick()
  assert.equal(editor.render().props.open, false)
  read.resolve({ datasetName: 'Late dataset' })
  await opening
  assert.equal(editor.render().props.open, false)
  assert.deepEqual(editor.resets, [])
  assert.deepEqual(editor.errors, [])
})

test('a superseded error cannot close the reopened editor or show a toast', async () => {
  const oldRead = Promise.withResolvers()
  const currentRead = Promise.withResolvers()
  const reads = [oldRead, currentRead]
  const editor = mountEditor(() => reads.shift().promise)
  const firstOpening = editor.render().props.onOpenChange(true)
  await editor.render().props.onOpenChange(false)
  const currentOpening = editor.render().props.onOpenChange(true)

  oldRead.reject(new Error('Cancelled read failed'))
  await firstOpening
  assert.deepEqual(editor.errors, [])
  assert.equal(editor.render().props.open, true)
  assert.ok(findElement(editor.render(), (node) => node.props.role === 'status'))

  const values = { datasetName: 'Fresh dataset' }
  currentRead.resolve(values)
  await currentOpening
  const ready = editor.render()
  assert.equal(ready.props.open, true)
  assert.equal(
    findElement(ready, (node) => node.props.role === 'status'),
    undefined
  )
  const form = findElement(ready, (node) => node.type === 'form')
  assert.equal(form.props.hidden, false)
  await form.props.onSubmit(values)
  assert.deepEqual(editor.resets, [values])
  assert.deepEqual(editor.writes, [values])
})

test('current failures close the loader and still allow retry', async () => {
  const failure = new Error('Current read failed')
  const values = { datasetName: 'Recovered dataset' }
  const reads = [
    () => Promise.reject(failure),
    () => Promise.resolve(),
    () => Promise.resolve(values),
  ]
  const editor = mountEditor(() => reads.shift()())

  await editor.render().props.onOpenChange(true)
  assert.equal(editor.render().props.open, false)
  await editor.render().props.onOpenChange(true)
  assert.equal(editor.render().props.open, false)
  assert.deepEqual(editor.errors, [failure, 'dataset.toast.detailUnavailable'])

  await editor.render().props.onOpenChange(true)
  assert.equal(editor.render().props.open, true)
  assert.deepEqual(editor.resets, [values])
})

test('an unmounted editor ignores late read errors', async () => {
  const read = Promise.withResolvers()
  const editor = mountEditor(() => read.promise)
  const opening = editor.render().props.onOpenChange(true)
  editor.unmount()
  read.reject(new Error('Read failed after navigation'))
  await opening
  assert.deepEqual(editor.resets, [])
  assert.deepEqual(editor.errors, [])
})
