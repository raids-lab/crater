// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { MutationObserver, QueryClient } from '@tanstack/react-query'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'
import * as React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import * as jsx from 'react/jsx-runtime'
import ts from 'typescript'
import { z } from 'zod'

import * as accountScope from '../src/services/query/account-list-scope.ts'
import * as cache from '../src/services/query/pagination-cache.ts'

const translate = (key, values) => (values?.count === undefined ? key : key + '=' + values.count)
const element = ({ children }) => children
const defaults = new Proxy({}, { get: () => element })

function load(path, imports = {}) {
  const source = readFileSync(new URL('../src/' + path, import.meta.url), 'utf8')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      jsx: ts.JsxEmit.ReactJSX,
      target: ts.ScriptTarget.ES2022,
    },
  })
  const runtime = {
    react: { ...React, default: React },
    'react/jsx-runtime': jsx,
    'react-i18next': { useTranslation: () => ({ t: translate }) },
    ...imports,
  }
  const exports = {}
  new Function('exports', 'require', outputText)(exports, (name) => runtime[name] ?? defaults)
  return exports
}

test('a remote table shows a total only for the current page response and preserves local row counts', () => {
  const { DataTablePagination } = load('components/query-table/pagination.tsx')
  const { RemoteDataTable } = load('components/query-table/remote.tsx', {
    '@tanstack/react-table': {
      getCoreRowModel: () => null,
      useReactTable: (options) => ({
        options,
        getPageCount: () => options.pageCount,
        getState: () => options.state,
        getFilteredSelectedRowModel: () => ({ rows: [] }),
        getFilteredRowModel: () => ({ rows: options.data }),
      }),
    },
    '@/hooks/use-remote-table-state': { useClampRemoteTablePage: () => {} },
    './shell': { DataTableShell: DataTablePagination },
  })
  const render = (query) =>
    renderToStaticMarkup(
      React.createElement(RemoteDataTable, {
        query,
        state: { pagination: { pageIndex: 0, pageSize: 10 }, search: '', params: {} },
        columns: [],
      })
    )
  for (const query of [
    { isPending: true },
    { isError: true },
    { isError: true, data: { items: [1], total: 110 } },
    { isPlaceholderData: true, data: { items: [1], total: 110 } },
  ]) {
    assert.doesNotMatch(render(query), /dataTablePagination.totalItems=/)
  }
  for (const total of [0, 201]) {
    assert.match(
      render({ isSuccess: true, data: { items: [], total } }),
      new RegExp('totalItems=' + total)
    )
  }
  const localTable = {
    options: {},
    getPageCount: () => 1,
    getState: () => ({ pagination: { pageIndex: 0, pageSize: 10 } }),
    getFilteredRowModel: () => ({ rows: [1, 2, 3] }),
    getFilteredSelectedRowModel: () => ({ rows: [] }),
  }
  assert.match(
    renderToStaticMarkup(React.createElement(DataTablePagination, { table: localTable })),
    /totalItems=3/
  )
})

test('download summary cards separate an unknown count from a real zero and label stale counts', () => {
  const status = load('components/metrics/statistics-query-status.tsx', {
    './statistics-query-state': load('components/metrics/statistics-query-state.ts'),
  })
  let summary
  const { ModelDownloadsPage } = load('components/model/model-downloads-page.tsx', {
    '@/hooks/use-account-list-scope': {
      useAccountListScope: () => ({ scope: 'active-account', isCurrentScope: () => true }),
    },
    '@/hooks/use-remote-table-state': {
      default: () => ({ params: {}, columnFilters: [], search: '', pagination: { pageSize: 10 } }),
      useClampRemoteTablePage: () => {},
    },
    '@/components/model/use-download-token-action': load(
      'components/model/use-download-token-action.ts',
      {
        '@/hooks/use-remote-row-action': load('hooks/use-remote-row-action.ts'),
        '@tanstack/react-query': { useMutation: () => ({}) },
      }
    ),
    '@/services/query/account-list-scope': {
      accountListQueryKey: (parts) => parts,
      accountListQueryOptions: (queryKey) => ({ queryKey }),
    },
    '@/components/query-table/remote-state': { buildRemoteQueryKey: () => ['list'] },
    '@/components/metrics/statistics-query-status': status,
    '@/lib/utils': { cn: () => '' },
    '@tanstack/react-query': {
      useQueryClient: () => ({}),
      useMutation: () => ({}),
      useQuery: ({ queryKey }) =>
        queryKey[0] === 'list' ? { isSuccess: true, data: { items: [], total: 0 } } : summary,
    },
    '@tanstack/react-table': {
      getCoreRowModel: () => null,
      useReactTable: () => ({ getHeaderGroups: () => [], getRowModel: () => ({ rows: [] }) }),
    },
  })
  const render = (state) => {
    summary = state
    return renderToStaticMarkup(React.createElement(ModelDownloadsPage))
  }
  for (const [state, label] of [
    [{ isPending: true }, 'common.loading'],
    [{ isError: true }, 'statistics.loadError'],
  ]) {
    const html = render(state)
    assert.equal((html.match(/tabular-nums">—</g) ?? []).length, 5)
    assert.match(html, new RegExp(label))
    assert.match(html, /modelDownload.list.empty/)
  }
  const stale = render({ data: { Ready: 2 }, isError: true })
  assert.match(stale, /statistics.refreshError/)
  assert.match(stale, /dataList.retry/)
  assert.equal((stale.match(/tabular-nums">2</g) ?? []).length, 2)
  assert.equal((render({ data: {} }).match(/tabular-nums">0</g) ?? []).length, 5)
})

test('admin user selectors expose a retry and show the complete set only after a successful read', () => {
  const queryField = load('components/form/list-query-field.tsx')
  let result
  let options
  const { AdminUserSelect } = load('components/form/admin-user-select.tsx', {
    '@tanstack/react-query': {
      useQuery: (config) => {
        options = config
        return result
      },
    },
    '@/components/form/list-query-field': queryField,
    '@/components/custom/select-box': {
      default: ({ options }) => options.map((option) => option.label).join('|'),
    },
  })
  const render = (state) => {
    result = state
    return renderToStaticMarkup(React.createElement(AdminUserSelect))
  }
  assert.match(render({ isPending: true }), /common.loading/)
  assert.match(render({ isError: true, data: [{ label: 'old candidate' }] }), /dataList.retry/)
  assert.doesNotMatch(
    render({ isError: true, data: [{ label: 'old candidate' }] }),
    /old candidate/
  )
  const users = Array.from({ length: 201 }, (_, i) => ({
    id: i + 1,
    name: 'user-' + (i + 1),
    attributes: {},
  }))
  assert.match(
    render({ isSuccess: true, data: options.select({ data: users }) }),
    /user-200\|user-201$/
  )
  assert.equal(render({ isSuccess: true, data: [] }), '')
})

test('partially successful member batches wait for all writes and invalidate pages, candidates and billing', async (t) => {
  const client = new QueryClient()
  t.after(() => client.clear())
  const keys = [
    ['account', 7, 'users', 'admin', 'scope', { page: 1 }],
    ['account', 7, 'users', 'admin', 'scope', { page: 2 }],
    ['account', 7, 'billing-members', 'admin', 'scope', [5]],
    ['usersOutOfProject', 7, 'admin', 'scope'],
  ]
  keys.forEach((key) => client.setQueryData(key, []))
  const writes = []
  let complete
  const batchError = new Error('one member already exists')
  let batch
  let candidates
  const { AccountMemberTable } = load('components/account/account-member-table.tsx', {
    '@tanstack/react-query': {
      useQueryClient: () => client,
      useQuery: (config) => {
        if (config.queryKey?.[0] === 'usersOutOfProject') candidates = config
        return { isPending: true }
      },
      useMutation: (config) => {
        if (config.onSettled) batch = config
        return {}
      },
    },
    i18next: { t: translate },
    zod: { z },
    jotai: { useAtomValue: () => null, useSetAtom: () => () => {} },
    '@/hooks/use-admin': { default: () => true },
    '@/utils/billing-visibility': { isBillingVisible: () => false },
    '@/hooks/use-remote-table-state': { default: () => ({ params: {}, search: '' }) },
    '@/hooks/use-remote-row-action': load('hooks/use-remote-row-action.ts'),
    '@/hooks/use-account-list-scope': {
      useAccountListScope: () => ({ scope: 'scope', isCurrentScope: () => true }),
    },
    '@/services/query/account-list-scope': accountScope,
    '@/services/query/pagination-cache': cache,
    '@/services/query/account': { queryAccountByID: () => ({}) },
    '@/services/query/billing': {
      billingStatusQueryOptions: () => ({ queryKey: ['system-config', 'billing-status'] }),
    },
    '@/components/query-table/remote': { RemoteDataTable: () => null },
    '@/services/api/account': {
      Access: { RO: 1, RW: 2 },
      apiUserOutOfProjectList: async (id, signal) => ({ data: [id, signal] }),
      apiAddUser: (_, user) => {
        writes.push(user.id)
        return user.id === 1
          ? Promise.reject(batchError)
          : new Promise((resolve) => {
              complete = resolve
            })
      },
    },
    '@/services/client': { handleApiErrorByCode: () => {} },
  })
  renderToStaticMarkup(React.createElement(AccountMemberTable, { accountId: 7 }))
  assert.deepEqual(candidates.queryKey, ['usersOutOfProject', 7, 'admin', 'scope'])
  const signal = new AbortController().signal
  assert.deepEqual(await candidates.queryFn({ signal }), [7, signal])
  const observer = new MutationObserver(client, batch)
  const pending = observer.mutate([{ id: 1 }, { id: 2 }])
  await setImmediate()
  assert.deepEqual(writes, [1, 2])
  assert.equal(observer.getCurrentResult().isPending, true)
  assert.ok(keys.every((key) => !client.getQueryState(key).isInvalidated))
  complete()
  await assert.rejects(pending, batchError)
  assert.ok(keys.every((key) => client.getQueryState(key).isInvalidated))
})

test('deleting an admin user invalidates the paged list and the selectors in both account views', async (t) => {
  const client = new QueryClient()
  t.after(() => client.clear())
  const affected = [
    ['remote-list', 'admin-users', { page: 2 }],
    ['admin', 'userlist'],
    ['usersOutOfProject', 7, 'admin', 'scope-a'],
    ['usersOutOfProject', 9, 'user', 'scope-b'],
  ]
  const unrelated = ['remote-list', 'admin-accounts', { page: 1 }]
  for (const key of [...affected, unrelated]) client.setQueryData(key, [8])
  const mutations = []
  const { Route } = load('routes/admin/users/index.tsx', {
    '@/hooks/use-user-fields': { useUserFields: () => ({ fields: {}, label: (key) => key }) },
    '@/services/user-fields': { userFieldKeys: [], visibleUserFields: () => [] },
    '@tanstack/react-router': { createFileRoute: () => (config) => config },
    '@tanstack/react-query': {
      useQueryClient: () => client,
      useQuery: () => ({ isPending: true }),
      useMutation: (options) => {
        mutations.push(options)
        return {}
      },
    },
    '@/services/api/auth': { Role: { Admin: 1, User: 2 } },
    '@/services/api/account': load('services/api/account.ts'),
    '@/hooks/use-remote-table-state': { default: () => ({ params: {}, search: '' }) },
    '@/hooks/use-remote-row-action': load('hooks/use-remote-row-action.ts'),
    '@/components/query-table/remote-state': { buildRemoteQueryKey: () => [] },
    '@/components/query-table/remote': { RemoteDataTable: () => null },
    jotai: { useAtomValue: () => null },
    sonner: { toast: { success: () => {} } },
  })
  renderToStaticMarkup(React.createElement(Route.component))
  await mutations[0].onSuccess(undefined, { user: { name: 'removed-user' } })
  for (const key of affected) assert.equal(client.getQueryState(key).isInvalidated, true)
  assert.equal(client.getQueryState(unrelated).isInvalidated, false)
})

test('approval sends the registered user ID when the LDAP name contains URL delimiters', async () => {
  const user = {
    id: 42,
    name: 'ldap#user?name',
    role: '2',
    status: '1',
    attributes: { nickname: 'LDAP user' },
  }
  const calls = []
  let table
  let approval
  const { Route } = load('routes/admin/users/index.tsx', {
    '@/hooks/use-user-fields': { useUserFields: () => ({ fields: {}, label: (key) => key }) },
    '@/services/user-fields': { userFieldKeys: [], visibleUserFields: () => [] },
    react: { ...React, default: React, useLayoutEffect: (effect) => effect() },
    '@tanstack/react-router': { createFileRoute: () => (config) => config },
    '@tanstack/react-query': {
      useQueryClient: () => ({}),
      useQuery: ({ queryKey }) =>
        queryKey[0] === 'users'
          ? { isSuccess: true, data: { items: [user], total: 1 } }
          : { isPending: true },
      useMutation: ({ mutationFn }) => ({
        mutate: (variables) => {
          approval = mutationFn(variables)
        },
      }),
    },
    '@/services/api/auth': { Role: { Admin: 3, User: 2 } },
    '@/services/api/account': load('services/api/account.ts'),
    '@/services/api/admin/user': load('services/api/admin/user.ts', {
      '@/services/client': {
        apiV1Put: async (path) => {
          calls.push(path)
        },
      },
    }),
    '@/hooks/use-remote-table-state': { default: () => ({ params: {}, search: '' }) },
    '@/hooks/use-remote-row-action': load('hooks/use-remote-row-action.ts'),
    '@/components/query-table/remote-state': { buildRemoteQueryKey: () => ['users'] },
    '@/components/query-table/remote': {
      RemoteDataTable: (props) => {
        table = props
        return null
      },
    },
    jotai: { useAtomValue: () => null },
  })
  renderToStaticMarkup(React.createElement(Route.component))
  const action = table.columns.find((column) => column.id === 'actions')
  const cell = action.cell({ row: { original: user } })
  const descendants = (node) => [
    node,
    ...[node?.props?.children]
      .flat(Infinity)
      .filter((child) => child && typeof child === 'object')
      .flatMap(descendants),
  ]
  const approve = descendants(cell).find(
    (node) => node.props?.children === 'userApproval.approveAction'
  )
  assert.ok(approve)
  approve.props.onClick()
  await approval
  assert.deepEqual(calls, ['admin/users/approval/42'])
})
