// Copyright 2026 The Crater Project Team, RAIDS-Lab
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import vm from 'node:vm'
import ts from 'typescript'

import { buildRemoteSearchParams } from '../src/components/query-table/remote-state.ts'
import { migrateApprovalOrderSorting } from '../src/utils/approval-order-list.ts'

const source = (path) => readFileSync(new URL('../src/' + path, import.meta.url), 'utf8')

test('only the old approval order default resets the saved page, once per list', (t) => {
  const values = new Map()
  globalThis.window = {
    localStorage: {
      getItem: (key) => values.get(key) ?? null,
      setItem: (key, value) => values.set(key, value),
      removeItem: (key) => values.delete(key),
    },
  }
  t.after(() => delete globalThis.window)
  const oldPortalSort = [
    { id: 'status', desc: false },
    { id: 'createdAt', desc: true },
  ]
  for (const role of ['portal', 'admin']) {
    const key = role + '_approvalorder_management'
    for (const [sort, reset] of [
      [undefined, true],
      [[], true],
      [oldPortalSort, role === 'portal'],
      [[{ id: 'name', desc: false }], false],
      [[{ id: 'createdAt', desc: true }], false],
    ]) {
      values.clear()
      if (sort) values.set(key + '-sorting', JSON.stringify(sort))
      values.set(key + '-page-index', '4')
      migrateApprovalOrderSorting(role)
      assert.equal(values.get(key + '-page-index'), reset ? undefined : '4')
      assert.equal(values.get(key + '-sorting'), reset ? undefined : JSON.stringify(sort))

      values.set(key + '-page-index', '2')
      migrateApprovalOrderSorting(role)
      assert.equal(values.get(key + '-page-index'), '2')
    }
  }
})

test('admin user rows retain the full query observer used by the common remote table', () => {
  const users = source('routes/admin/users/index.tsx')
  assert.match(users, /query=\{userQuery\}/)
  assert.match(users, /placeholderData: keepPreviousData/)
})

test('the log query caches the relative range and calculates bounds when the request runs', () => {
  const route = source('routes/admin/operation-logs/index.tsx')
  assert.match(
    route,
    /queryKey: \[\.\.\.buildRemoteQueryKey\('admin-operation-logs', tableState.params\), timeRange\]/
  )
  assert.match(
    route,
    /queryFn:\s*\(\{ signal \}\) =>\s*getOperationLogsPaged\(tableState.params, getOperationLogTimeRange\(timeRange\), signal\)/
  )
})

test('the admin user selector reads the complete array on the same authorized endpoint', async () => {
  const fixture = Array.from({ length: 401 }, (_, i) => ({ id: 401 - i }))
  const calls = []
  const { outputText } = ts.transpileModule(source('services/api/admin/user.ts'), {
    compilerOptions: { module: ts.ModuleKind.CommonJS },
  })
  const api = {}
  vm.runInNewContext(outputText, {
    exports: api,
    require: (name) => {
      if (name === '@/components/query-table/remote-state') return { buildRemoteSearchParams }
      if (name !== '@/services/client') return {}
      return {
        apiV1Get: (path, options) => {
          calls.push({ path, options })
          const query = new URLSearchParams(options.searchParams)
          if (!query.has('page')) return { data: [...fixture] }
          const page = Number(query.get('page'))
          const size = Number(query.get('page_size'))
          if (page === 2) fixture.unshift({ id: 402 })
          return {
            data: {
              items: fixture.slice((page - 1) * size, page * size),
              total: fixture.length,
              page,
              page_size: size,
            },
          }
        },
      }
    },
  })
  const { signal } = new AbortController()
  const result = await api.apiAdminUserListAll(signal)
  assert.deepEqual(result.data, fixture)
  assert.equal(calls.length, 1)
  assert.equal(calls[0].path, 'admin/users')
  assert.equal(calls[0].options.signal, signal)
  assert.equal(new URLSearchParams(calls[0].options.searchParams).toString(), 'sort=-id')
})
