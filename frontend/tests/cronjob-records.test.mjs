// Copyright 2026 The Crater Project Team, RAIDS-Lab
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import vm from 'node:vm'
import ts from 'typescript'

import {
  buildRemoteQueryKey,
  buildRemoteSearchParams,
} from '../src/components/query-table/remote-state.ts'

function loadModule(path, imports) {
  const source = readFileSync(new URL('../src/' + path, import.meta.url), 'utf8')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX },
  })
  const exports = {}
  vm.runInNewContext(outputText, { exports, require: (name) => imports[name] ?? {} })
  return exports
}

function loadCronJobAPI(client) {
  return loadModule('services/api/vcjob.ts', {
    jotai: { getDefaultStore: () => ({ get: () => '' }) },
    '@/components/query-table/remote-state': { buildRemoteSearchParams },
    '@/services/client': client,
  })
}

test('manual cleanup allows 150 seconds and lets the card handle timeouts', async () => {
  const result = { data: { executionId: 17, status: 'success' } }
  const api = loadCronJobAPI({
    apiRequest: (request, _message, errorHandling) => {
      assert.equal(errorHandling, 'caller')
      return request()
    },
    apiClient: {
      post: (path, options) => {
        assert.equal(path, 'v1/admin/operations/cronjob/custom%20cleanup/run')
        assert.equal(options.timeout, 150_000)
        return { json: async () => result }
      },
    },
  })
  assert.equal(await api.apiAdminRunCleanupPolicy('custom cleanup'), result)
})

test('an open detail reads the selected ID and polls until the run finishes', async () => {
  const calls = []
  const running = { ID: 27, status: 'running' }
  const finished = {
    ID: 27,
    status: 'partial_failure',
    jobData: {
      deleted: ['cleaned-job'],
      reminded: ['reminded-job'],
      failed: [{ job: 'failed-job', stage: 'delete', reason: 'delete_failed' }],
    },
  }
  let items = [{ ID: 101, status: 'running' }, running]
  const api = loadCronJobAPI({
    apiV1Get: (path, options) => {
      calls.push({ path, signal: options.signal, search: String(options.searchParams) })
      return { data: { items } }
    },
  })
  let query
  const { default: renderDetail } = loadModule(
    'routes/admin/cronjobs/-components/cronjob-record-detail.tsx',
    {
      '@tanstack/react-query': {
        useQuery: (options) => {
          query = options
          return { isPending: true }
        },
      },
      'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
      'react/jsx-runtime': { jsx: () => null, jsxs: () => null },
      '@/components/query-table/remote-state': { buildRemoteQueryKey },
      '@/services/api/vcjob': api,
    }
  )
  renderDetail({ executionId: 27, formatDate: (date) => date, onClose: () => {} })
  assert.equal(query.queryKey[1], 'admin-cronjob-records')
  const { signal } = new AbortController()
  assert.equal(await query.queryFn({ signal }), running)
  assert.equal(query.refetchInterval({ state: { data: running } }), 5_000)

  items = [finished]
  assert.equal(await query.queryFn({ signal }), finished)
  assert.equal(query.refetchInterval({ state: { data: finished } }), false)

  items = [{ ID: 101, status: 'running' }]
  assert.equal(await query.queryFn({ signal }), null)
  assert.deepEqual(
    calls,
    Array.from({ length: 3 }, () => ({
      path: 'admin/operations/cronjob/record/list',
      signal,
      search: 'page=1&page_size=1&id=27',
    }))
  )
})
