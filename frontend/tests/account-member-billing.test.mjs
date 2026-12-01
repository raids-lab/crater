import { QueryClient, QueryObserver } from '@tanstack/react-query'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

import { accountListQueryOptions } from '../src/services/query/account-list-scope.ts'
import * as cache from '../src/services/query/pagination-cache.ts'

function source(path) {
  return readFileSync(new URL('../src/' + path, import.meta.url), 'utf8')
}

test('account member reads and billing reads are independent', async (t) => {
  const table = source('components/account/account-member-table.tsx')
  const members = table.slice(
    table.indexOf('const accountUsersQuery'),
    table.indexOf('const billingUserIds')
  )
  const billing = table.slice(
    table.indexOf('const billingMembersQuery'),
    table.indexOf('const billingByUserId')
  )
  assert.match(members, /listAccountMembers\(accountId, tableState.params, signal\)/)
  assert.doesNotMatch(members, /listBillingMembers|billingEnabled/)
  assert.match(billing, /'billing-members'/)
  assert.match(billing, /listBillingMembers\(accountId, billingUserIds, signal\)/)
  assert.match(billing, /accountUsersQuery.isSuccess && billingUserIds.length > 0/)
  assert.match(table, /query=\{accountUsersQuery\}/)

  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  t.after(() => client.clear())
  const member = { id: 5, name: 'visible-member', role: 1 }
  const isCurrentScope = () => true
  const membersOptions = accountListQueryOptions(
    ['account', 4, 'users', 'admin', 'scope', { page: 1 }],
    isCurrentScope,
    async () => ({ items: [member], total: 1 })
  )
  const billOptions = accountListQueryOptions(
    ['account', 4, 'billing-members', 'admin', 'scope', [5]],
    isCurrentScope,
    async () => {
      throw Object.assign(new Error('billing unavailable'), { status: 500 })
    }
  )
  const memberObserver = new QueryObserver(client, membersOptions)
  const billingObserver = new QueryObserver(client, billOptions)
  await memberObserver.refetch()
  const billingResult = await billingObserver.refetch()
  assert.equal(billingResult.error.status, 500)
  const memberResult = memberObserver.getCurrentResult()
  assert.equal(memberResult.isSuccess, true)
  assert.deepEqual(memberResult.data, { items: [member], total: 1 })
})

test('account mutations refetch the active paginated list and invalidate cached variants', async (t) => {
  const form = source('routes/admin/accounts/-components/account-form-component.tsx')
  const table = source('routes/admin/accounts/-components/account-table.tsx')
  assert.equal(form.match(/invalidateAdminAccountLists\(queryClient\)/g)?.length, 2)
  assert.match(table, /queryKey: \[\.\.\.adminAccountListKey, tableState\.params\]/)
  assert.match(table, /await invalidateAdminAccountLists\(queryClient\)/)

  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } })
  t.after(() => client.clear())
  const params = { page: 2, page_size: 10, search: 'lab', filters: { status: ['active'] } }
  const activeKey = [...cache.adminAccountListKey, params]
  const inactiveKeys = [
    [...cache.adminAccountListKey, { ...params, page: 1 }],
    [...cache.adminAccountListKey, { ...params, page_size: 20, search: 'other' }],
    [...cache.adminAccountListKey, { ...params, filters: { status: ['pending'] } }],
    ['admin', 'accounts'],
    ['admin', 'accounts', 4],
  ]
  const unrelatedKey = ['remote-list', 'admin-users', params]
  for (const key of [activeKey, ...inactiveKeys, unrelatedKey]) {
    client.setQueryData(key, 'cached')
  }
  const requested = []
  const observer = new QueryObserver(client, {
    queryKey: activeKey,
    queryFn: async ({ queryKey }) => {
      requested.push(queryKey)
      return 'updated'
    },
  })
  const unsubscribe = observer.subscribe(() => {})
  t.after(unsubscribe)

  await cache.invalidateAdminAccountLists(client)
  assert.deepEqual(requested, [activeKey])
  assert.equal(observer.getCurrentResult().data, 'updated')
  for (const key of inactiveKeys) {
    assert.equal(client.getQueryState(key).isInvalidated, true)
    assert.equal(client.getQueryData(key), 'cached')
  }
  assert.equal(client.getQueryState(unrelatedKey).isInvalidated, false)
})

test('billing config save and reset refetch the visible account billing rows only', async (t) => {
  const actions = source('components/account/account-billing-actions.tsx')
  const form = source('routes/admin/accounts/-components/account-form-component.tsx')
  assert.equal(actions.match(/invalidateAccountBilling\(queryClient, accountId\)/g)?.length, 2)
  assert.match(form, /await invalidateAccountBilling\(queryClient, account\.id\)/)

  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } })
  t.after(() => client.clear())
  const activeBilling = ['account', 4, 'billing-members', 'user', 'scope-a', [5]]
  const inactivePage = ['account', 4, 'billing-members', 'user', 'scope-a', [6]]
  const activeConfig = ['account', 4, 'billing-config', 'user']
  const otherAccount = ['account', 9, 'billing-members', 'user', 'scope-b', [5]]
  const membership = ['account', 4, 'users', 'user', 'scope-a', { page: 2 }]
  const requested = []

  client.setQueryData(inactivePage, 'cached')
  for (const queryKey of [activeBilling, activeConfig, otherAccount, membership]) {
    client.setQueryData(queryKey, 'cached')
    const observer = new QueryObserver(client, {
      queryKey,
      queryFn: async () => {
        requested.push(queryKey)
        return 'refetched'
      },
    })
    t.after(observer.subscribe(() => {}))
  }

  await cache.invalidateAccountBilling(client, 4)
  assert.equal(requested.length, 2)
  assert.ok(requested.includes(activeBilling))
  assert.ok(requested.includes(activeConfig))
  assert.equal(client.getQueryData(activeBilling), 'refetched')
  assert.equal(client.getQueryData(activeConfig), 'refetched')
  assert.equal(client.getQueryState(inactivePage).isInvalidated, true)
  assert.equal(client.getQueryState(otherAccount).isInvalidated, false)
  assert.equal(client.getQueryState(membership).isInvalidated, false)
})
