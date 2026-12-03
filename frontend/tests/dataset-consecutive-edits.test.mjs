import { QueryClient, QueryObserver, onlineManager } from '@tanstack/react-query'
import { HTTPError } from 'ky'
import assert from 'node:assert/strict'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'
import { createFormControl } from 'react-hook-form'

import { loadDatasetEditValues } from '../src/components/file/dataset-edit-values.ts'
import {
  datasetDetailKey,
  shouldRetryDatasetDetail,
} from '../src/services/query/dataset-detail-cache.ts'

const original = {
  id: 7,
  name: 'Images',
  describe: 'Original description',
  url: '/data/images',
  extra: { tag: [], editable: true, weburl: '' },
}

function observeDetails(t, read, retry = false) {
  const client = new QueryClient()
  client.mount()
  const queryKey = [...datasetDetailKey(original.id), 'user']
  client.setQueryData(queryKey, { data: [original] })
  const observer = new QueryObserver(client, {
    queryKey,
    staleTime: Infinity,
    retry,
    retryDelay: 0,
    queryFn: async () => ({ data: await read() }),
    select: (response) => response.data,
  })
  const unsubscribe = observer.subscribe(() => {})
  t.after(() => {
    unsubscribe()
    client.unmount()
    client.clear()
  })
  return observer
}

test('a second edit that only renames the dataset preserves the first description edit', async (t) => {
  let saved = original
  let readGate = Promise.resolve()
  const detail = observeDetails(t, async () => {
    await readGate
    return [saved]
  })
  const form = createFormControl()
  form.register('datasetName')
  form.register('describe')
  const open = async () => form.reset(await loadDatasetEditValues(detail.refetch, 'dataset'))
  const writes = []
  const submit = form.handleSubmit(({ datasetName, describe }) => {
    const edit = { name: datasetName, describe }
    writes.push(edit)
    saved = { ...saved, ...edit }
  })

  await open()
  form.setValue('describe', 'Annotated images')
  await submit()

  const refresh = Promise.withResolvers()
  readGate = refresh.promise
  const postSaveRead = detail.refetch()
  const secondEdit = open().then(async () => {
    form.setValue('datasetName', 'Training images')
    await submit()
  })
  await setImmediate()
  assert.equal(detail.getCurrentResult().data[0].describe, original.describe)
  assert.equal(writes.length, 1)
  refresh.resolve()
  await Promise.all([postSaveRead, secondEdit])

  assert.deepEqual(writes, [
    { name: 'Images', describe: 'Annotated images' },
    { name: 'Training images', describe: 'Annotated images' },
  ])
  assert.deepEqual(saved, { ...original, name: 'Training images', describe: 'Annotated images' })
})

test('a failed or empty detail read never opens a cached record and can be retried', async (t) => {
  let read = () => Promise.reject(new Error('read failed'))
  const detail = observeDetails(t, () => read())
  const open = () => loadDatasetEditValues(detail.refetch, 'dataset')
  await assert.rejects(open())
  assert.equal(detail.getCurrentResult().data[0], original)

  read = () => []
  assert.equal(await open(), undefined)

  read = () => [{ ...original, describe: 'Recovered description' }]
  assert.equal((await open()).describe, 'Recovered description')
})

function detailHTTPError(status) {
  const request = new Request('https://crater.example/api/v1/dataset/detail/7')
  return new HTTPError(new Response(null, { status }), request, {})
}

for (const status of [400, 403, 404]) {
  test(`opening the editor does not retry a detail request rejected with HTTP ${status}`, async (t) => {
    let attempts = 0
    const error = detailHTTPError(status)
    const detail = observeDetails(
      t,
      () => {
        attempts++
        throw error
      },
      shouldRetryDatasetDetail
    )

    await assert.rejects(loadDatasetEditValues(detail.refetch, 'dataset'), error)
    assert.equal(attempts, 1)
  })
}

test('opening the editor retries a temporary detail service failure and reads the latest value', async (t) => {
  let attempts = 0
  const detail = observeDetails(
    t,
    () => {
      attempts++
      if (attempts === 1) throw detailHTTPError(503)
      return [{ ...original, describe: 'Recovered description' }]
    },
    shouldRetryDatasetDetail
  )

  const values = await loadDatasetEditValues(detail.refetch, 'dataset')
  assert.equal(values.describe, 'Recovered description')
  assert.equal(attempts, 2)
})

test('a continuing detail service failure stops after the usual retry limit', async (t) => {
  let attempts = 0
  const error = detailHTTPError(503)
  const detail = observeDetails(
    t,
    () => {
      attempts++
      throw error
    },
    shouldRetryDatasetDetail
  )

  await assert.rejects(loadDatasetEditValues(detail.refetch, 'dataset'), error)
  assert.equal(attempts, 4)
})

test('opening offline does not queue an edit for when the connection returns', async (t) => {
  const wasOnline = onlineManager.isOnline()
  t.after(() => onlineManager.setOnline(wasOnline))
  onlineManager.setOnline(false)
  const values = await loadDatasetEditValues(() => assert.fail('unexpected detail read'), 'dataset')
  assert.equal(values, undefined)
})

test('losing the connection while opening releases the editor before the detail query resumes', async (t) => {
  const wasOnline = onlineManager.isOnline()
  t.after(() => onlineManager.setOnline(wasOnline))
  onlineManager.setOnline(true)

  let attempts = 0
  const detail = observeDetails(
    t,
    () => {
      if (++attempts === 1) {
        onlineManager.setOnline(false)
        throw new TypeError('network disconnected')
      }
      return [{ ...original, describe: 'Recovered description' }]
    },
    shouldRetryDatasetDetail
  )

  let refresh
  const opening = loadDatasetEditValues((options) => {
    refresh = detail.refetch(options)
    return refresh
  }, 'dataset')

  assert.equal(await Promise.race([opening, setImmediate('still waiting')]), undefined)
  assert.equal(attempts, 1)

  onlineManager.setOnline(true)
  assert.equal((await refresh).data[0].describe, 'Recovered description')
  assert.equal(await opening, undefined)
  assert.equal(attempts, 2)
  assert.equal(
    (await loadDatasetEditValues(detail.refetch, 'dataset')).describe,
    'Recovered description'
  )
})
