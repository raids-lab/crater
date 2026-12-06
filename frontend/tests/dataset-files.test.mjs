import { QueryClient, QueryObserver } from '@tanstack/react-query'
import assert from 'node:assert/strict'
import test from 'node:test'

import { datasetFilesLocation } from '../src/services/query/dataset-files.ts'

const originalUpdate = '2026-01-01T00:00:00.000001Z'
const movedUpdate = '2026-01-01T00:00:00.000002Z'
const returnedUpdate = '2026-01-01T00:00:00.000003Z'

for (const oldPath of ['', '/nested']) {
  test(`changing storage root while listing "${oldPath}" shows the new root`, async (t) => {
    const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } })
    const directory = { id: 7, root: 'public/old', path: oldPath }
    const old = datasetFilesLocation(7, directory.root, originalUpdate, directory)
    client.setQueryData(old.queryKey, ['cached old file'])
    const delayed = Promise.withResolvers()
    const observer = new QueryObserver(client, {
      queryKey: old.queryKey,
      queryFn: () => delayed.promise,
    })
    const unsubscribe = observer.subscribe(() => {})
    t.after(() => {
      unsubscribe()
      client.clear()
    })
    const pending = observer.refetch()
    assert.equal(old.pathname, oldPath)

    const current = datasetFilesLocation(7, 'public/new', movedUpdate, directory)
    assert.equal(current.pathname, '')
    observer.setOptions({ queryKey: current.queryKey, queryFn: async () => ['new file'] })
    assert.equal(observer.getCurrentResult().data, undefined)
    await observer.refetch()
    delayed.resolve(['late old file'])
    await pending
    assert.deepEqual(observer.getCurrentResult().data, ['new file'])
    assert.deepEqual(client.getQueryData(old.queryKey), ['late old file'])
  })
}

test('opening another dataset at the same storage root starts at its own top level', () => {
  const directory = { id: 7, root: 'public/shared', path: '/nested' }
  const old = datasetFilesLocation(7, directory.root, originalUpdate, directory)
  const next = datasetFilesLocation(8, directory.root, originalUpdate, directory)
  assert.equal(next.pathname, '')
  assert.notDeepEqual(old.queryKey, next.queryKey)
  assert.notDeepEqual(
    datasetFilesLocation(7, directory.root, originalUpdate).queryKey,
    next.queryKey
  )
})

for (const observeMove of [true, false]) {
  test(`returning to the original root starts a fresh request (observed move: ${observeMove})`, async (t) => {
    const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } })
    const original = 'public/original'
    const directory = { id: 7, root: original, path: '/common' }
    const before = datasetFilesLocation(7, original, originalUpdate, directory)
    const delayed = Promise.withResolvers()
    const fresh = Promise.withResolvers()
    let requests = 0
    const observer = new QueryObserver(client, {
      queryKey: before.queryKey,
      queryFn: () => {
        requests++
        // The server has moved the directory, but the detail view still shows the original root.
        return delayed.promise
      },
    })
    const unsubscribe = observer.subscribe(() => {})
    t.after(() => {
      unsubscribe()
      client.clear()
    })
    const pending = observer.refetch()
    assert.equal(requests, 1)

    if (observeMove) {
      const moved = datasetFilesLocation(7, 'public/moved', movedUpdate, directory)
      observer.setOptions({ queryKey: moved.queryKey, queryFn: async () => ['moved root'] })
    }
    const returned = datasetFilesLocation(7, original, returnedUpdate, directory)
    assert.equal(returned.pathname, before.pathname)
    observer.setOptions({
      queryKey: returned.queryKey,
      queryFn: () => {
        requests++
        return fresh.promise
      },
    })
    const current = observer.refetch()
    assert.equal(requests, 2)
    delayed.resolve(['late file from the moved root'])
    await pending
    assert.equal(observer.getCurrentResult().data, undefined)
    fresh.resolve(['correct file from the original root'])
    assert.deepEqual((await current).data, ['correct file from the original root'])
  })
}
