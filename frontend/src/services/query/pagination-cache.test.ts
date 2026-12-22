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
  invalidateResourceBillingPrices,
  invalidateResourceLists,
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
    ['admin', 'resources', 'billing-prices'],
    ['resources', 'billing-price-preview'],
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

for (const [operation, invalidate, keys] of [
  [
    'price update',
    invalidateResourceBillingPrices,
    [
      ['admin', 'resources', 'billing-prices'],
      ['resources', 'billing-price-preview'],
    ],
  ],
  [
    'resource catalog updates',
    invalidateResourceLists,
    [
      ['resource', 'list'],
      ['resources', 'list'],
      ['resources', 'list', true],
      ['resource', 'networks', 1],
      ['resource', 'vgpu', 1],
      ['resources', 'networks', 'list', 1],
      ['resources', 'vgpu', 'list', 1],
      ['gpu', 'node-1', 'detail'],
      ['admin', 'resources', 'billing-prices'],
      ['resources', 'billing-price-preview'],
    ],
  ],
] as const) {
  test(`${operation} invalidates the affected resource queries`, async (t) => {
    const client = new QueryClient()
    t.after(() => client.clear())
    const unrelated = ['job', 'detail', 'unrelated']
    for (const key of [...keys, unrelated]) client.setQueryData(key, 'cached')
    await invalidate(client)
    for (const key of keys)
      assert.equal(client.getQueryState(key)?.isInvalidated, true, JSON.stringify(key))
    assert.equal(client.getQueryState(unrelated)?.isInvalidated, false)
  })
}

test('resource sync refetches new configured prices for an active admin query', async (t) => {
  const client = new QueryClient()
  t.after(() => client.clear())
  const key = ['admin', 'resources', 'billing-prices']
  let prices = [{ id: 1, unitPrice: 2.5 }]
  const fetchPrices = async () => prices
  const observer = new QueryObserver(client, {
    queryKey: key,
    queryFn: fetchPrices,
    staleTime: Infinity,
  })
  const unsubscribe = observer.subscribe(() => {})
  t.after(unsubscribe)
  await observer.refetch()
  prices = [...prices, { id: 2, unitPrice: 0 }]
  await invalidateResourceLists(client)
  assert.deepEqual(observer.getCurrentResult().data, prices)
})

test('billing activation changes refresh status and effective prices while configured prices persist', async (t) => {
  const client = new QueryClient()
  t.after(() => client.clear())
  let active = false
  const fetchEffectivePrice = async () => (active ? 2.5 : 0)
  const fetchBillingStatus = async () => (active ? 1 : 0)
  const options = [
    { queryKey: ['admin', 'resources', 'billing-prices'], queryFn: async () => 2.5 },
    { queryKey: ['resources', 'billing-price-preview'], queryFn: fetchEffectivePrice },
    {
      queryKey: ['system-config', 'billing-status', 'price-preview'],
      queryFn: fetchBillingStatus,
    },
    {
      queryKey: ['admin', 'system-config', 'billing-status'],
      queryFn: fetchBillingStatus,
    },
  ]
  const observers = options.map(
    (option) => new QueryObserver(client, { ...option, staleTime: Infinity })
  )
  for (const observer of observers) t.after(observer.subscribe(() => {}))
  await Promise.all(observers.map((observer) => observer.refetch()))
  for (const enabled of [false, true, false]) {
    active = enabled
    await invalidateSystemBilling(client)
    assert.equal(observers[0].getCurrentResult().data, 2.5)
    assert.equal(observers[1].getCurrentResult().data, enabled ? 2.5 : 0)
    assert.equal(observers[2].getCurrentResult().data, enabled ? 1 : 0)
    assert.equal(observers[3].getCurrentResult().data, enabled ? 1 : 0)
  }
})
