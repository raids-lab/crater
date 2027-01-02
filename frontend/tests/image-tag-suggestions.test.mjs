// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { QueryClient, QueryObserver } from '@tanstack/react-query'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'
import { renderToStaticMarkup } from 'react-dom/server'
import * as jsx from 'react/jsx-runtime'
import ts from 'typescript'
import { z } from 'zod'

import { buildRemoteSearchParams } from '../src/components/query-table/remote-state.ts'
import * as accountQueries from '../src/services/query/account-list-scope.ts'

function loadModule(path, imports) {
  const file = new URL('../src/' + path, import.meta.url)
  const { outputText } = ts.transpileModule(readFileSync(file, 'utf8'), {
    fileName: file.pathname,
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2022,
      jsx: ts.JsxEmit.ReactJSX,
    },
  })
  const exports = {}
  new Function('exports', 'require', outputText)(exports, (name) => imports[name])
  return exports
}

function loadImageApi(apiV1Get) {
  return loadModule('services/api/imagepack.ts', {
    '@/services/client': { apiV1Get },
    '@/components/query-table/remote-state': { buildRemoteSearchParams },
  })
}

test('image import and job submission allow time for registry checks without changing confirmed requests', async () => {
  const posts = []
  const client = {
    apiV1Post: async (...args) => {
      posts.push(args)
      return { data: {} }
    },
  }
  const { apiUserUploadImage } = loadModule('services/api/imagepack.ts', {
    '@/services/client': client,
  })
  const imports = {
    '@/services/client': client,
    '@/utils/store': {},
    '@noble/hashes/sha2': await import('@noble/hashes/sha2'),
    '@noble/hashes/utils': await import('@noble/hashes/utils'),
  }
  const jobsFor = (url) =>
    loadModule('services/api/vcjob.ts', {
      ...imports,
      jotai: { getDefaultStore: () => ({ get: () => url }) },
    })
  const jobs = jobsFor('vcjobs')
  const image = { imageLink: 'registry.example/app' }
  const task = { tasks: [{ image }, { image: { imageLink: 'registry.example/worker' } }] }
  const reference = { revision: 'original' }
  await apiUserUploadImage(image)
  await jobs.apiTrainingCreate({ image })
  await jobs.apiPytorchCreate(task, async () => reference)
  assert.deepEqual(
    posts.map(([url]) => url),
    ['images/image', 'vcjobs/training', 'vcjobs/pytorch']
  )
  for (const [index, minimum] of [15_000, 15_000, 30_000].entries()) {
    assert.ok(posts[index][2]?.timeout > minimum)
  }
  const [, json, options] = posts[2]
  assert.equal(json, undefined)
  assert.equal(options.body, JSON.stringify(task))
  assert.equal(options.headers['X-Crater-Job-Submission'], JSON.stringify(reference))

  // These schedulers do not inspect the image before job creation.
  const colocate = jobsFor('aijobs')
  await colocate.apiTrainingCreate({ image })
  await colocate.apiJupyterCreate({ image }, async () => reference)
  await jobsFor('spjobs').apiSparseCreate({ image })
  assert.deepEqual(
    posts.slice(3).map(([url, , opts]) => [url, opts?.timeout]),
    [
      ['aijobs/training', undefined],
      ['aijobs/jupyter', undefined],
      ['spjobs/training', undefined],
    ]
  )
})

test('a job image option uses the newest display row and only unanimous architecture hints', () => {
  const { queryBaseImages } = loadModule('services/query/image.ts', {
    '@tanstack/react-query': { queryOptions: (options) => options },
  })
  const option = (imageLink, archs, description = '') => ({
    imageLink,
    archs,
    description,
    userInfo: { nickname: 'User', username: 'user' },
  })
  const images = [
    option('a', ['linux/amd64', 'linux/arm64']),
    option('b', ['linux/arm64'], 'new'),
    option('c', []),
    option('a', ['linux/arm64', 'linux/amd64'], 'old'),
    option('b', ['linux/amd64']),
    option('b', ['linux/arm64']),
    option('c', ['linux/amd64']),
    option('old-snapshot', null),
  ]
  const options = queryBaseImages('custom').select({ data: { images } })
  assert.deepEqual(
    options.map((o) => [o.selectedLabel, o.detail.archs]),
    [
      ['a', ['linux/amd64', 'linux/arm64']],
      ['new', []],
      ['c', []],
      ['old-snapshot', []],
    ]
  )
  assert.deepEqual(images[1].archs, ['linux/arm64'])
})

test('job picker accepts historical snapshots and conflicts, resetting private hints on selection', () => {
  const images = [
    { value: 'snapshot', detail: { archs: [] } },
    { value: 'conflict', detail: { archs: [] } },
    { value: 'verified', detail: { archs: ['linux/amd64'] } },
  ]
  const { ImageFormField } = loadModule('components/form/image-form-field.tsx', {
    'react/jsx-runtime': jsx,
    react: { useMemo: (fn) => fn() },
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    '@tanstack/react-query': { useQuery: () => ({ data: images }) },
    '@/services/query/image': { queryBaseImages: () => ({}) },
    '@/components/ui/form': {
      FormField: 'field',
      FormItem: 'div',
      FormLabel: 'label',
      FormControl: 'div',
      FormMessage: 'div',
    },
    '@/components/form/form-label-must': { default: 'span' },
    '@/components/form/combobox': { default: 'mock-combobox' },
  })
  const field = { onChange: (value) => (field.value = value) }
  const render = () =>
    ImageFormField({ form: {}, name: 'image', jobType: 'jupyter' }).props.render({ field }).props
      .children
  const picker = render()[1].props.children.props
  assert.equal(picker.disabledValues, undefined)
  picker.handleSelect('snapshot')
  assert.deepEqual(field.value, { imageLink: 'snapshot', archs: [] })
  const fallback = render()[2].props.children[1]
  fallback.props.onChange({ target: { value: 'linux/arm64' } })
  assert.deepEqual(field.value, { imageLink: 'snapshot', archs: ['linux/arm64'] })
  picker.handleSelect('conflict')
  assert.deepEqual(field.value, { imageLink: 'conflict', archs: [] })
  picker.handleSelect('verified')
  assert.deepEqual(field.value, { imageLink: 'verified', archs: ['linux/amd64'] })
  assert.equal(render()[2], false)
})

test('legacy job image migration keeps the original tag and only explicit architecture hints', () => {
  const { ensureImageCompatibility } = loadModule('utils/form.ts', { zod: { z } })
  const imageLink = 'registry.example/lab/notebook:stable'
  const tagged = { imageLink, archs: ['linux/amd64'] }
  assert.deepEqual(ensureImageCompatibility(imageLink), { imageLink, archs: [] })
  assert.deepEqual(ensureImageCompatibility({ imageLink }), { imageLink, archs: [] })
  assert.equal(ensureImageCompatibility(tagged), tagged)
})

test('tag suggestions survive a new image at the 200-row boundary and include it on refresh', async () => {
  const images = Array.from({ length: 201 }, (_, i) => ({
    ID: 201 - i,
    tags: i === 200 ? ['oldest-only'] : ['CUDA', i % 2 ? 'training' : 'Training'],
  }))
  const requests = []
  const { FetchAllUniqueImageTagObjects, ImageDefaultTags } = loadImageApi(
    async (path, options) => {
      assert.equal(path, 'images/image')
      const params = new URLSearchParams(options.searchParams)
      const snapshot = images.slice()
      requests.push({ params, signal: options.signal })
      if (requests.length === 1) {
        // The write occurs after the statement selected its rows, before the caller
        // receives the response and could request page two.
        images.unshift({ ID: 202, tags: ['newest-only'] })
      }
      if (!params.has('page') && !params.has('page_size')) return { data: { imageList: snapshot } }
      const page = Number(params.get('page'))
      const pageSize = Number(params.get('page_size'))
      return {
        data: {
          items: snapshot.slice((page - 1) * pageSize, page * pageSize),
          total: snapshot.length,
          page,
          page_size: pageSize,
        },
      }
    }
  )

  const { signal } = new AbortController()
  assert.deepEqual(await FetchAllUniqueImageTagObjects(signal), [
    ...ImageDefaultTags,
    { value: 'Training' },
    { value: 'oldest-only' },
  ])
  assert.equal(requests.length, 1)
  assert.deepEqual(await FetchAllUniqueImageTagObjects(signal), [
    ...ImageDefaultTags,
    { value: 'Training' },
    { value: 'newest-only' },
    { value: 'oldest-only' },
  ])
  assert.equal(requests.length, 2)
  for (const request of requests) {
    assert.equal(request.params.toString(), 'sort=-createdAt')
    assert.equal(request.signal, signal)
  }
})

test('suggestions count arbitrary tag names case-insensitively and keep the top five after defaults', async () => {
  const images = [
    { tags: ['CUDA', 'constructor', '__proto__', 'common', 'four', 'five', 'six'] },
    { tags: ['CONSTRUCTOR', '__PROTO__', 'COMMON', 'five'] },
    { tags: ['Constructor', '__proto__'] },
    { tags: null },
  ]
  const { FetchAllUniqueImageTagObjects, ImageDefaultTags } = loadImageApi(async () => ({
    data: { imageList: images },
  }))
  const tags = await FetchAllUniqueImageTagObjects()
  assert.deepEqual(
    tags.map(({ value }) => value),
    [
      ...ImageDefaultTags.map(({ value }) => value),
      'constructor',
      '__proto__',
      'common',
      'five',
      'four',
    ]
  )
})

test('image tag input keeps the draft available when suggestions fail and reloads by account', async (t) => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  const defaults = [{ value: 'CUDA' }]
  const form = { tags: [{ value: 'manually-entered' }] }
  let scope = 'account-a'
  let failed = true
  let observer
  let unsubscribe
  const { ImageTagsInput } = loadModule('components/image/image-tags-input.tsx', {
    'react/jsx-runtime': jsx,
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    '@tanstack/react-query': {
      useQuery: (options) => {
        if (!observer) {
          observer = new QueryObserver(client, options)
          unsubscribe = observer.subscribe(() => {})
        } else observer.setOptions(options)
        return observer.getCurrentResult()
      },
    },
    '@/services/api/imagepack': {
      ImageDefaultTags: defaults,
      FetchAllUniqueImageTagObjects: async () => {
        if (failed) throw Error('HTTP 503')
        return [...defaults, { value: scope }]
      },
    },
    '@/hooks/use-account-list-scope': {
      useAccountListScope: () => {
        const current = scope
        return { scope, isCurrentScope: () => scope === current }
      },
    },
    '@/services/query/account-list-scope': accountQueries,
    '@/components/form/tags-input': {
      TagsInput: ({ form }) => jsx.jsx('input', { defaultValue: form.tags[0].value }),
    },
    '@/components/ui/button': { Button: 'button' },
  })
  t.after(() => {
    unsubscribe()
    client.clear()
  })
  const render = () => ImageTagsInput({ form, tagsPath: 'tags' }).props.children
  assert.deepEqual(render()[0].props.customTags, defaults)
  await setImmediate()
  const [entry, alert] = render()
  assert.deepEqual(entry.props.customTags, defaults)
  assert.match(renderToStaticMarkup(entry), /manually-entered/)
  assert.match(
    renderToStaticMarkup(alert),
    /role="alert".*tagsInput.suggestionsLoadError.*dataList.retry/
  )
  failed = false
  alert.props.children[1].props.onClick()
  await setImmediate()
  assert.deepEqual(render()[0].props.customTags, [...defaults, { value: 'account-a' }])
  scope = 'account-b'
  assert.deepEqual(render()[0].props.customTags, defaults)
  await setImmediate()
  const [updated, noAlert] = render()
  assert.equal(noAlert, false)
  assert.deepEqual(updated.props.customTags, [...defaults, { value: 'account-b' }])
  assert.equal(updated.props.form, form)
})
