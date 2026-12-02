import { QueryClient, type QueryKey, QueryObserver } from '@tanstack/react-query'
import assert from 'node:assert/strict'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'

import {
  imageBuildFinishedCountKey,
  invalidateApprovalOrderLists,
  invalidateDatasetLists,
  invalidateImageBuildLists,
  invalidateImageLists,
  invalidateModelDownloadLists,
  invalidateSystemBilling,
} from './pagination-cache.ts'

test('mutations invalidate every matching page, filter and related count', async () => {
  const client = new QueryClient()
  const cases = [
    {
      invalidate: () => invalidateImageLists(client),
      resources: ['imagelink-user', 'imagelink-admin'],
      related: [['images', 'Jupyter'], ['allImageTags']],
    },
    {
      invalidate: () => invalidateImageBuildLists(client),
      resources: ['imagepack-user', 'imagepack-admin'],
      related: [
        [...imageBuildFinishedCountKey, 'account-a'],
        ['imagepack', 'quota'],
      ],
    },
    {
      invalidate: () => invalidateModelDownloadLists(client),
      resources: ['model-downloads'],
      related: [['model-downloads-summary', 'dataset']],
    },
    {
      invalidate: () => invalidateApprovalOrderLists(client),
      resources: ['approval-orders-admin', 'approval-orders-me'],
      related: [['approval-order-summary'], ['approvalorders', 'byName', 'job-1']],
    },
    {
      invalidate: () => invalidateDatasetLists(client, 'sharefile'),
      resources: ['admin-datasets'],
      related: [
        ['data', 'sharefile', 'page', { page: 2, owner: 'mine' }],
        ['data', 'mount-candidates', 'account-a'],
        ['data', 'mount-candidates', 'account-b'],
      ],
    },
  ]
  for (const { invalidate, resources, related } of cases) {
    client.clear()
    const unrelated = ['remote-list', 'admin-users', { page: 1 }]
    const keys: QueryKey[] = resources.flatMap((resource) => [
      ['remote-list', resource, { page: 1, search: 'a' }],
      ['remote-list', resource, { page: 2, search: 'b' }],
    ])
    keys.push(...related)
    for (const key of [...keys, unrelated]) client.setQueryData(key, [])
    await invalidate()
    for (const key of keys) {
      assert.equal(client.getQueryState(key)?.isInvalidated, true, JSON.stringify(key))
    }
    assert.equal(client.getQueryState(unrelated)?.isInvalidated, false)
  }
})

for (const scenario of [
  {
    label: 'approval orders',
    resource: 'approval-orders-admin',
    summary: 'approval-order-summary',
    invalidate: invalidateApprovalOrderLists,
  },
  {
    label: 'model downloads',
    resource: 'model-downloads',
    summary: 'model-downloads-summary',
    invalidate: invalidateModelDownloadLists,
  },
]) {
  test(
    scenario.label + ' refresh completes while a scoped summary is still fetching',
    async (t) => {
      const client = new QueryClient()
      const listKey = ['remote-list', scenario.resource, { page: 1 }]
      const summaryKey = [scenario.summary, 'active-account-scope']
      client.setQueryData(listKey, [{ id: 1, status: 'Pending' }])
      client.setQueryData(summaryKey, { totalPending: 1 })

      const listObserver = new QueryObserver(client, {
        queryKey: listKey,
        staleTime: Infinity,
        queryFn: async () => [{ id: 1, status: 'Approved' }],
      })
      const summaryObserver = new QueryObserver(client, {
        queryKey: summaryKey,
        staleTime: Infinity,
        queryFn: ({ signal }) =>
          new Promise<{ totalPending: number }>((_, reject) => {
            signal.addEventListener('abort', () => reject(signal.reason), { once: true })
          }),
      })
      const unsubscribeList = listObserver.subscribe(() => {})
      const unsubscribeSummary = summaryObserver.subscribe(() => {})
      t.after(() => {
        unsubscribeList()
        unsubscribeSummary()
        client.clear()
      })

      const refresh = scenario.invalidate(client)
      const finished = await Promise.race([refresh.then(() => true), setImmediate(false)])
      assert.deepEqual(listObserver.getCurrentResult().data, [{ id: 1, status: 'Approved' }])
      assert.equal(summaryObserver.getCurrentResult().isFetching, true)
      assert.equal(finished, true, 'list completion must not await the summary request')
    }
  )
}

test('global billing writes invalidate derived account and user views across roles', async (t) => {
  const client = new QueryClient()
  t.after(() => client.clear())
  const affected = [
    ['system-config', 'billing-status'],
    ['system-config', 'billing-status', 'price-preview'],
    ['admin', 'system-config', 'billing-status'],
    ['admin', 'users', 'billing-summary'],
    ['context', 'billing-summary', 'overview'],
    ['admin', 'users', 'alice', 'billing-accounts', 'tooltip'],
    ['account', 4, 'billing-config', 'admin'],
    ['account', 6, 'billing-config', 'user'],
    ['account', 4, 'billing-members', 'admin', 'scope-a', [5]],
    ['account', 6, 'billing-members', 'user', 'scope-b', [7]],
  ]
  const unrelated = ['account', 4, 'users', 'admin', { page: 1 }]
  for (const key of [...affected, unrelated]) client.setQueryData(key, 'cached')
  await invalidateSystemBilling(client)
  for (const key of affected)
    assert.equal(client.getQueryState(key)?.isInvalidated, true, JSON.stringify(key))
  assert.equal(client.getQueryState(unrelated)?.isInvalidated, false)
})

test('image build refresh completes while the finished count is still fetching', async (t) => {
  const client = new QueryClient()
  const listKey = ['remote-list', 'imagepack-user', { page: 2 }]
  const activeCountKey = [...imageBuildFinishedCountKey, 'account-a']
  const inactiveCountKey = [...imageBuildFinishedCountKey, 'account-b']
  client.setQueryData(listKey, [101, 102])
  client.setQueryData(activeCountKey, 2)
  client.setQueryData(inactiveCountKey, 5)

  const list = new QueryObserver(client, {
    queryKey: listKey,
    staleTime: Infinity,
    queryFn: async () => [102],
  })
  const count = new QueryObserver(client, {
    queryKey: activeCountKey,
    staleTime: Infinity,
    queryFn: ({ signal }) =>
      new Promise<number>((_, reject) => {
        signal.addEventListener('abort', () => reject(signal.reason), { once: true })
      }),
  })
  const unsubscribeList = list.subscribe(() => {})
  const unsubscribeCount = count.subscribe(() => {})
  t.after(() => {
    unsubscribeList()
    unsubscribeCount()
    client.clear()
  })

  const refresh = invalidateImageBuildLists(client)
  const finished = await Promise.race([refresh.then(() => true), setImmediate(false)])
  assert.deepEqual(list.getCurrentResult().data, [102])
  assert.equal(count.getCurrentResult().isFetching, true)
  assert.equal(client.getQueryState(inactiveCountKey)?.isInvalidated, true)
  assert.equal(client.getQueryData(inactiveCountKey), 5)
  assert.equal(finished, true, 'image build completion must not await the count request')
})
