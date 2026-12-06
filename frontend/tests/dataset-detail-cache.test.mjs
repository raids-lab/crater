import { QueryClient, QueryObserver, isCancelledError } from '@tanstack/react-query'
import { HTTPError } from 'ky'
import assert from 'node:assert/strict'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'

import { accountListQueryOptions } from '../src/services/query/account-list-scope.ts'
import {
  datasetDetailKey,
  invalidateDatasetDetails,
  readDatasetDetail,
} from '../src/services/query/dataset-detail-cache.ts'

function httpError(status, data) {
  const request = new Request('https://crater.test/api/v1/dataset/detail/7')
  return Object.assign(new HTTPError(new Response(null, { status }), request, {}), { data })
}

for (const [description, request] of [
  [
    'HTTP 403',
    async () => {
      throw httpError(403)
    },
  ],
  [
    'HTTP 404',
    async () => {
      throw httpError(404)
    },
  ],
  [
    'HTTP 500 with forbidden business code',
    async () => {
      throw httpError(500, { code: 40301 })
    },
  ],
  [
    'HTTP 500 with not-found business code',
    async () => {
      throw httpError(500, { code: 40401 })
    },
  ],
  [
    'v1.4.5 dataset-not-found response',
    async () => {
      throw httpError(500, { code: 40001, msg: 'this dataset not exist' })
    },
  ],
  ['HTTP 200 with not-found envelope', async () => ({ code: 40401, msg: 'Dataset not found' })],
]) {
  test(`detail treats ${description} as unavailable`, async () => {
    assert.deepEqual(await readDatasetDetail(request), { data: [] })
  })
}

test('a temporary refresh error retains details until a denial replaces them', async (t) => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  t.after(() => client.clear())
  const original = { code: 0, data: [{ name: 'Existing dataset' }] }
  const dbError = httpError(500, { code: 50002, msg: 'failed to get dataset details' })
  let response = async () => original
  const observer = new QueryObserver(client, {
    queryKey: [...datasetDetailKey(7), 'user', 'account-a'],
    queryFn: () => readDatasetDetail(response),
    select: (result) => result.data,
  })

  assert.deepEqual((await observer.refetch()).data, original.data)

  response = async () => {
    throw dbError
  }
  const failed = await observer.refetch()
  assert.equal(failed.error, dbError)
  assert.deepEqual(failed.data, original.data)

  response = async () => {
    throw httpError(404)
  }
  const denied = await observer.refetch()
  assert.equal(denied.isSuccess, true)
  assert.deepEqual(denied.data, [])

  response = async () => ({ code: 50002, msg: 'Database error' })
  const failedAfterDenial = await observer.refetch()
  assert.match(failedAfterDenial.error.message, /Database error/)
  assert.deepEqual(failedAfterDenial.data, [])
})

test('a detail read from account A cannot arrive under the account B query', async (t) => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  t.after(() => client.clear())
  let account = 'A'
  const delayed = Promise.withResolvers()
  const options = (scope, request) =>
    accountListQueryOptions(
      [...datasetDetailKey(7), 'user', scope],
      () => account === scope,
      () => readDatasetDetail(request)
    )

  const oldAccount = options('A', () => delayed.promise)
  const pending = client.fetchQuery(oldAccount)
  const aborted = assert.rejects(pending, { name: 'AbortError' })
  account = 'B'
  const currentAccount = options('B', async () => {
    throw httpError(404)
  })
  assert.deepEqual(await client.fetchQuery(currentAccount), { data: [] })

  delayed.resolve({ code: 0, data: [{ name: 'Only account A may see this' }] })
  await aborted
  assert.equal(client.getQueryData(oldAccount.queryKey), undefined)
  assert.deepEqual(client.getQueryData(currentAccount.queryKey), { data: [] })
})

for (const role of ['admin', 'user']) {
  test(`saving refreshes the open ${role} view and the other view on its next visit`, async (t) => {
    const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } })
    t.after(() => client.clear())
    const id = 7
    const otherRole = role === 'admin' ? 'user' : 'admin'
    let describe = 'Original'
    const reads = []
    const options = (view) => ({
      queryKey: [...datasetDetailKey(id), view],
      queryFn: async () => {
        reads.push(view)
        return { data: [{ describe, editable: view === 'admin' }] }
      },
      select: (response) => response.data[0],
    })
    await client.ensureQueryData(options(otherRole))
    await client.ensureQueryData(options(role))
    const unrelated = [...datasetDetailKey(id + 1), role]
    client.setQueryData(unrelated, 'cached')
    const current = new QueryObserver(client, options(role))
    t.after(current.subscribe(() => {}))

    describe = 'Updated'
    await invalidateDatasetDetails(client, id)
    assert.deepEqual(current.getCurrentResult().data, { describe, editable: role === 'admin' })
    assert.deepEqual(reads, [otherRole, role, role])
    assert.equal(client.getQueryState(unrelated).isInvalidated, false)
    assert.equal(client.getQueryData(unrelated), 'cached')

    const next = new QueryObserver(client, options(otherRole))
    t.after(next.subscribe(() => {}))
    await setImmediate()
    assert.deepEqual(next.getCurrentResult().data, { describe, editable: otherRole === 'admin' })
    assert.deepEqual(reads, [otherRole, role, role, otherRole])
  })
}

test('an older detail response arriving after the latest save cannot replace it', async (t) => {
  const client = new QueryClient()
  t.after(() => client.clear())
  const id = 7
  const queryKey = [...datasetDetailKey(id), 'admin']
  client.setQueryData(queryKey, 'Original')
  const responses = []
  const current = new QueryObserver(client, {
    queryKey,
    staleTime: Infinity,
    queryFn: () => new Promise((resolve) => responses.push(resolve)),
  })
  t.after(current.subscribe(() => {}))

  const firstSave = invalidateDatasetDetails(client, id)
  const lastSave = invalidateDatasetDetails(client, id)
  assert.equal(responses.length, 2)
  responses[1]('Last edit')
  await lastSave
  responses[0]('First edit')
  await firstSave
  await setImmediate()
  assert.equal(current.getCurrentResult().data, 'Last edit')
})

test('saving aborts an inactive pre-save read and reopening fetches the saved value', async (t) => {
  const client = new QueryClient()
  t.after(() => client.clear())
  const id = 7
  const oldRead = Promise.withResolvers()
  let response = oldRead.promise
  const requests = []
  const options = {
    queryKey: [...datasetDetailKey(id), 'admin'],
    staleTime: Infinity,
    queryFn: ({ signal }) => {
      requests.push(signal)
      return response
    },
  }

  const oldRequest = client.fetchQuery(options)
  const cancelled = assert.rejects(oldRequest, isCancelledError)
  response = Promise.resolve('Updated')
  await invalidateDatasetDetails(client, id)
  await cancelled
  assert.equal(requests.length, 1)
  assert.equal(requests[0].aborted, true)
  oldRead.resolve('Original')

  const reopened = new QueryObserver(client, options)
  t.after(reopened.subscribe(() => {}))
  await setImmediate()
  assert.equal(requests.length, 2)
  assert.equal(reopened.getCurrentResult().data, 'Updated')
})

test('successive saves replace active initial reads and ignore late pre-save responses', async (t) => {
  const client = new QueryClient()
  t.after(() => client.clear())
  const id = 7
  const responses = []
  const options = {
    queryKey: [...datasetDetailKey(id), 'admin'],
    staleTime: Infinity,
    queryFn: ({ signal }) => {
      const response = Promise.withResolvers()
      responses.push({ ...response, signal })
      return response.promise
    },
  }
  const opened = new QueryObserver(client, options)
  t.after(opened.subscribe(() => {}))
  assert.equal(opened.getCurrentResult().data, undefined)
  assert.equal(responses.length, 1)

  const firstSave = invalidateDatasetDetails(client, id)
  const lastSave = invalidateDatasetDetails(client, id)
  assert.equal(responses.length, 3)
  assert.deepEqual(
    responses.map(({ signal }) => signal.aborted),
    [true, true, false]
  )
  responses[2].resolve('Last edit')
  await Promise.all([firstSave, lastSave])
  responses[1].resolve('First edit')
  responses[0].resolve('Original')
  await setImmediate()
  assert.equal(opened.getCurrentResult().data, 'Last edit')
})
