import { QueryClient, QueryObserver } from '@tanstack/react-query'
import assert from 'node:assert/strict'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'

import {
  datasetDetailKey,
  invalidateDatasetDetails,
} from '../src/services/query/dataset-detail-cache.ts'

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

test('reopening a detail after its inactive pre-save read finishes fetches the saved value', async (t) => {
  const client = new QueryClient()
  t.after(() => client.clear())
  const id = 7
  const oldRead = Promise.withResolvers()
  let response = oldRead.promise
  const options = {
    queryKey: [...datasetDetailKey(id), 'admin'],
    staleTime: Infinity,
    queryFn: () => response,
  }

  const loader = client.ensureQueryData(options)
  response = Promise.resolve('Updated')
  const saved = invalidateDatasetDetails(client, id)
  oldRead.resolve('Original')
  assert.equal(await loader, 'Original')
  await saved

  const reopened = new QueryObserver(client, options)
  t.after(reopened.subscribe(() => {}))
  await setImmediate()
  assert.equal(reopened.getCurrentResult().data, 'Updated')
})

test('saving while an observed detail loads for the first time refreshes it without cancelling its loader', async (t) => {
  const client = new QueryClient()
  t.after(() => client.clear())
  const id = 7
  const responses = []
  const options = {
    queryKey: [...datasetDetailKey(id), 'admin'],
    staleTime: Infinity,
    queryFn: () => {
      const response = Promise.withResolvers()
      responses.push(response)
      return response.promise
    },
  }
  const loader = client.ensureQueryData(options)
  const opened = new QueryObserver(client, options)
  t.after(opened.subscribe(() => {}))
  assert.equal(opened.getCurrentResult().data, undefined)
  assert.equal(responses.length, 1)

  const firstSave = invalidateDatasetDetails(client, id)
  const lastSave = invalidateDatasetDetails(client, id)
  assert.equal(responses.length, 1)
  responses[0].resolve('Original')
  assert.equal(await loader, 'Original')
  await setImmediate()

  assert.equal(responses.length, 2)
  responses[1].resolve('Last edit')
  await Promise.all([firstSave, lastSave])
  assert.equal(opened.getCurrentResult().data, 'Last edit')
})
