import {
  MutationObserver,
  QueryClient,
  QueryObserver,
  isCancelledError,
  onlineManager,
} from '@tanstack/react-query'
import { HTTPError } from 'ky'
import assert from 'node:assert/strict'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'
import { createFormControl } from 'react-hook-form'

import { loadDatasetEditValues } from '../src/components/file/dataset-edit-values.ts'
import {
  datasetDetailKey,
  invalidateDatasetDetails,
  readDatasetDetail,
  shouldRetryDatasetDetail,
} from '../src/services/query/dataset-detail-cache.ts'

const original = {
  id: 7,
  name: 'Images',
  describe: 'Original description',
  url: '/data/images',
  extra: { tag: [], editable: true, weburl: '' },
}

function observeDetails(t, read, retry = false, client = new QueryClient()) {
  client.mount()
  const queryKey = [...datasetDetailKey(original.id), 'user']
  client.setQueryData(queryKey, { data: [original] })
  const observer = new QueryObserver(client, {
    queryKey,
    staleTime: Infinity,
    retry,
    retryDelay: 0,
    queryFn: ({ signal }) =>
      readDatasetDetail(async () => ({ code: 0, msg: '', data: await read(signal) })),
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

function completeSaveAfterNavigation(client) {
  const response = Promise.withResolvers()
  const mutation = new MutationObserver(client, {
    mutationFn: () => response.promise,
    onSuccess: () => {
      void invalidateDatasetDetails(client, original.id)
    },
  })
  const unsubscribe = mutation.subscribe(() => {})
  const saving = mutation.mutate()
  unsubscribe()
  return async () => {
    response.resolve()
    await saving
  }
}

function openEditor(client, detail) {
  return loadDatasetEditValues(detail.refetch, 'dataset', () =>
    client.getQueryState(detail.getCurrentQuery().queryKey)
  )
}

for (const replacementFails of [false, true]) {
  const name = replacementFails
    ? 'the editor reports a genuine failure after its loading requests were replaced'
    : 'the editor waits for the latest detail after successive saves replace its loading requests'
  test(name, async (t) => {
    const client = new QueryClient()
    const saves = [completeSaveAfterNavigation(client), completeSaveAfterNavigation(client)]
    const reads = []
    const detail = observeDetails(
      t,
      (signal) => {
        const response = Promise.withResolvers()
        reads.push({ ...response, signal })
        return response.promise
      },
      false,
      client
    )
    t.after(() => reads.forEach((read) => read.resolve([original])))

    const opening = openEditor(client, detail)
    const settled = opening.then(
      () => 'resolved',
      () => 'rejected'
    )
    assert.equal(reads.length, 1)

    for (const [index, save] of saves.entries()) {
      await save()
      assert.equal(await Promise.race([settled, setImmediate('pending')]), 'pending')
      assert.equal(reads.length, index + 2)
      assert.equal(reads[index].signal.aborted, true)
      assert.equal(reads[index + 1].signal.aborted, false)
    }

    const latest = reads.at(-1)
    if (replacementFails) {
      const failure = detailHTTPError(500)
      latest.reject(failure)
      await assert.rejects(opening, failure)
    } else {
      latest.resolve([{ ...original, describe: 'Latest saved description' }])
      assert.equal((await opening).describe, 'Latest saved description')
    }
  })
}

test('the editor releases a cancelled read without retrying when no replacement exists', async (t) => {
  const client = new QueryClient()
  const response = Promise.withResolvers()
  t.after(() => response.resolve([original]))
  let attempts = 0
  const detail = observeDetails(
    t,
    () => {
      attempts++
      return response.promise
    },
    false,
    client
  )
  const opening = openEditor(client, detail)
  const settled = opening.then(
    (values) => ({ values }),
    (error) => ({ error })
  )

  await client.cancelQueries({ queryKey: detail.getCurrentQuery().queryKey })

  assert.deepEqual(await Promise.race([settled, setImmediate('pending')]), {
    values: undefined,
  })
  assert.equal(attempts, 1)
})

for (const outcome of ['success', 'failure', 'different account']) {
  test(`the editor handles an immediately settled replacement with ${outcome}`, async (t) => {
    const client = new QueryClient()
    const queryKey = [...datasetDetailKey(original.id), 'user', 'account-a']
    client.setQueryData(queryKey, { data: [original] })
    const pending = Promise.withResolvers()
    const current = { ...original, describe: 'Immediate saved value' }
    const error = detailHTTPError(500)
    let attempts = 0
    const observer = new QueryObserver(client, {
      queryKey,
      queryFn: ({ signal }) => {
        if (++attempts === 1) {
          signal.throwIfAborted()
          return pending.promise
        }
        if (outcome === 'failure') throw error
        return { data: [current] }
      },
      select: ({ data }) => data,
      staleTime: Infinity,
      retry: false,
    })
    const unsubscribe = observer.subscribe(() => {})
    t.after(() => {
      unsubscribe()
      pending.resolve({ data: [original] })
      client.clear()
    })
    let stillOwnsDetail = true
    let saved
    const opening = loadDatasetEditValues(
      (options) =>
        observer.refetch(options).catch(async (failure) => {
          if (isCancelledError(failure)) {
            await saved
            assert.equal(client.getQueryState(queryKey).fetchStatus, 'idle')
          }
          throw failure
        }),
      'dataset',
      () => (stillOwnsDetail ? client.getQueryState(queryKey) : undefined)
    )
    saved = invalidateDatasetDetails(client, original.id)
    if (outcome === 'different account') stillOwnsDetail = false

    if (outcome === 'failure') {
      await assert.rejects(opening, error)
    } else if (outcome === 'different account') {
      assert.equal(await opening, undefined)
    } else {
      assert.equal((await opening)?.describe, current.describe)
    }
    await saved
    assert.equal(attempts, 2)
  })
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

    const opening = loadDatasetEditValues(detail.refetch, 'dataset')
    if (status === 400) {
      await assert.rejects(opening, error)
    } else {
      assert.equal(await opening, undefined)
      assert.deepEqual(detail.getCurrentResult().data, [])
    }
    assert.equal(attempts, 1)
  })
}

test('opening the editor retries a temporary database failure and reads the latest value', async (t) => {
  let attempts = 0
  const detail = observeDetails(
    t,
    () => {
      attempts++
      if (attempts === 1) throw detailHTTPError(500)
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
