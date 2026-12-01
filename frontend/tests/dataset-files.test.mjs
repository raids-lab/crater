import { QueryClient, QueryObserver } from '@tanstack/react-query'
import assert from 'node:assert/strict'
import test from 'node:test'

import { datasetFilesLocation } from '../src/services/query/dataset-files.ts'

for (const oldPath of ['', '/nested']) {
  test(`changing storage root while listing "${oldPath}" shows the new root`, async (t) => {
    const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } })
    const directory = { id: 7, root: 'public/old', path: oldPath }
    const old = datasetFilesLocation(7, directory.root, directory)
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

    const current = datasetFilesLocation(7, 'public/new', directory)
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
  const old = datasetFilesLocation(7, directory.root, directory)
  const next = datasetFilesLocation(8, directory.root, directory)
  assert.equal(next.pathname, '')
  assert.notDeepEqual(old.queryKey, next.queryKey)
  assert.notDeepEqual(datasetFilesLocation(7, directory.root).queryKey, next.queryKey)
})
