// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { QueryClient, queryOptions } from '@tanstack/react-query'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { renderToStaticMarkup } from 'react-dom/server'
import * as jsx from 'react/jsx-runtime'
import ts from 'typescript'

import { buildRemoteSearchParams } from '../src/components/query-table/remote-state.ts'
import * as accountScope from '../src/services/query/account-list-scope.ts'

function loadModule(path, imports) {
  const source = readFileSync(new URL('../src/' + path, import.meta.url), 'utf8')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: {
      jsx: ts.JsxEmit.ReactJSX,
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2022,
    },
  })
  const exports = {}
  new Function('exports', 'require', outputText)(exports, (name) => imports[name] ?? {})
  return exports
}

test('switching accounts discards an in-flight node response and prevents stale refetches', async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const first = Promise.withResolvers()
  const requests = []
  const responseB = { data: [{ name: 'node-b' }] }
  const cluster = loadModule('services/api/cluster.ts', {
    '@/services/client': {
      apiV1Get: (path, { signal }) => {
        requests.push({ path, signal })
        return requests.length === 1 ? first.promise : Promise.resolve(responseB)
      },
    },
  })
  const { queryNodes } = loadModule('services/query/node.ts', {
    '@tanstack/react-query': { queryOptions },
    '@/services/api/cluster': cluster,
    '@/services/query/account-list-scope': accountScope,
  })
  let active = 'a'
  const options = (scope) => queryNodes(true, { scope, isCurrentScope: () => active === scope })
  const a = options('a')
  const b = options('b')
  const pending = client.fetchQuery(a)
  active = 'b'
  await client.fetchQuery(b)
  first.resolve(responseB)
  await assert.rejects(pending, { name: 'AbortError' })
  await assert.rejects(client.fetchQuery(a), { name: 'AbortError' })
  assert.deepEqual(
    requests.map(({ path }) => path),
    ['nodes', 'nodes']
  )
  assert.ok(requests.every(({ signal }) => signal instanceof AbortSignal))
  assert.equal(client.getQueryData(a.queryKey), undefined)
  assert.deepEqual(client.getQueryData(b.queryKey), responseB)
  client.clear()
})

test('node occupation reads account 201 in one snapshot while a 202nd account is added', async () => {
  const createAccount = (id) => ({
    id,
    name: id === 1 ? 'default' : 'account-' + id,
    nickname: 'Account ' + id,
    space: 'space-' + id,
  })
  const accounts = Array.from({ length: 201 }, (_, i) => createAccount(i + 1))
  const requests = []
  const { signal } = new AbortController()
  const api = loadModule('services/api/account.ts', {
    '@/components/query-table/remote-state': { buildRemoteSearchParams },
    '@/services/client': {
      apiV1Get: async (path, options) => {
        const params = new URLSearchParams(options.searchParams)
        requests.push({ path, params, signal: options.signal })
        const snapshot = [...accounts]
        if (requests.length === 1) accounts.push(createAccount(202))
        if (!params.has('page')) return { data: snapshot }
        const page = Number(params.get('page'))
        const size = Number(params.get('page_size'))
        return {
          data: {
            items: snapshot.slice((page - 1) * size, page * size),
            total: snapshot.length,
            page,
            page_size: size,
          },
        }
      },
    },
  })
  const first = await api.apiAdminAccountListAll(signal)
  assert.equal(requests.length, 1)
  assert.deepEqual(first.data, accounts.slice(0, 201))
  const { selectNodeOccupationAccounts } = loadModule('services/query/account.ts', {
    '../api/account': api,
  })
  assert.deepEqual(selectNodeOccupationAccounts(first), accounts.slice(1, 201))
  assert.deepEqual(selectNodeOccupationAccounts({ data: [accounts[0]] }), [])
  const next = await api.apiAdminAccountListAll(signal)
  assert.deepEqual(next.data, accounts)
  assert.deepEqual(selectNodeOccupationAccounts(next).at(-1), createAccount(202))
  assert.equal(requests.length, 2)
  for (const request of requests) {
    assert.equal(request.path, 'admin/accounts')
    assert.equal(request.params.toString(), 'sort=id')
    assert.equal(request.signal, signal)
  }
})

test('the account picker offers eligible accounts, distinguishes empty from error, and retries', () => {
  const { default: AccountSelect } = loadModule(
    'routes/admin/cluster/nodes/-components/account-list.tsx',
    {
      'react/jsx-runtime': jsx,
      'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
      '@/components/ui/button': { Button: 'button' },
      '@/components/ui/select': {
        Select: ({ children }) => children,
        SelectTrigger: 'span',
        SelectValue: () => null,
        SelectContent: 'div',
        SelectItem: 'option',
      },
    }
  )
  const selected = []
  const render = (accounts) =>
    AccountSelect({
      accounts,
      value: '',
      onChange: (name) => selected.push(name),
    })
  assert.match(renderToStaticMarkup(render({ isPending: true })), /role="status".*common.loading/)
  assert.match(renderToStaticMarkup(render({ data: [] })), /role="status".*accountSelect.empty/)
  let retries = 0
  const failure = render({ isError: true, refetch: () => retries++ })
  assert.match(renderToStaticMarkup(failure), /role="alert".*dataList.loadError.*dataList.retry/)
  failure.props.children[1].props.onClick()
  assert.equal(retries, 1)

  const account = { name: 'account-201', nickname: 'Account 201' }
  const picker = render({ data: [account] })
  assert.match(renderToStaticMarkup(picker), /<option value="account-201">Account 201<\/option>/)
  picker.props.onValueChange('account-201')
  assert.deepEqual(selected, ['account-201'])
})
