// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { QueryClient, QueryObserver } from '@tanstack/react-query'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'

// Render inert UI components while exercising the real query caches.
function loadRestoreDialog(
  client,
  { checkTarget = () => {}, restore = async () => {}, error = null } = {}
) {
  let mutation
  let closed = false
  const alerts = []
  const toasts = []
  const component = (_, props) => {
    if (props.role === 'alert') alerts.push(props.children)
    return null
  }
  const dependencies = {
    'react/jsx-runtime': { jsx: component, jsxs: component },
    '@tanstack/react-query': {
      useQueryClient: () => client,
      useMutation: (options) => {
        mutation = options
        return { error, isPending: false, mutate() {} }
      },
    },
    react: { useState: (value) => [value, () => {}] },
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    sonner: { toast: { success() {} } },
    '@/components/ui/button': { Button: component },
    '@/components/ui/dialog': Object.fromEntries(
      [
        'Dialog',
        'DialogContent',
        'DialogDescription',
        'DialogFooter',
        'DialogHeader',
        'DialogTitle',
      ].map((name) => [name, component])
    ),
    '@/components/ui/textarea': { Textarea: component },
    '@/services/api/admin/user': { apiAdminUserRestore: restore },
    '@/services/client': {
      getApiErrorData: (err) => err?.data,
      markApiErrorHandled: (err) => {
        err.isHandledByBiz = true
      },
    },
    '@/services/error_code': { ERROR_DIRECTORY_IDENTITY_MISMATCH: 40310 },
    '@/utils/toast': { showErrorToast: (err) => toasts.push(err) },
  }
  const source = readFileSync(
    new URL('../src/routes/admin/users/-components/user-restore-dialog.tsx', import.meta.url),
    'utf8'
  )
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX },
  })
  const exports = {}
  runInNewContext(outputText, {
    exports,
    require(name) {
      assert.ok(name in dependencies, `Unexpected dependency: ${name}`)
      return dependencies[name]
    },
  })
  exports.UserRestoreDialog({
    user: { id: 7, name: 'restored-user', space: 'original-space' },
    checkTarget,
    onClose: () => {
      closed = true
    },
  })
  return { mutation, alerts, toasts, isClosed: () => closed }
}

test('restored user and original credit appear in active lists without a page reload', async () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  const user = { id: 7, name: 'restored-user' }
  const credit = { userId: 7, totalAvailable: 42 }
  const queries = [
    { key: ['remote-list', 'admin-users', { page: 1 }], before: [], after: [user] },
    { key: ['admin', 'userlist'], before: [], after: [user] },
    { key: ['admin', 'users', 'billing-summary'], before: [], after: [credit] },
    { key: ['usersOutOfProject'], before: [], after: [user] },
  ]
  let restored = false
  const subscriptions = queries.map((query) => {
    client.setQueryData(query.key, query.before)
    const observer = new QueryObserver(client, {
      queryKey: query.key,
      queryFn: async () => (restored ? query.after : query.before),
    })
    return observer.subscribe(() => {})
  })
  try {
    const { mutation, isClosed } = loadRestoreDialog(client)
    restored = true
    await mutation.onSuccess()
    for (const query of queries) assert.deepEqual(client.getQueryData(query.key), query.after)
    assert.equal(isClosed(), true)
  } finally {
    subscriptions.forEach((unsubscribe) => unsubscribe())
    client.clear()
  }
})

test('changing the selected table page prevents recovery of a stale row', () => {
  const client = new QueryClient()
  const staleRow = new DOMException('Table selection changed', 'AbortError')
  let restoreCalls = 0
  const { mutation } = loadRestoreDialog(client, {
    checkTarget: () => {
      throw staleRow
    },
    restore: async () => {
      restoreCalls++
    },
  })
  assert.throws(
    () => mutation.mutationFn(),
    (error) => error === staleRow
  )
  assert.equal(restoreCalls, 0)
  client.clear()
})

test('identity mismatch stays in the open dialog without a second toast', () => {
  const client = new QueryClient()
  const error = { data: { code: 40310 } }
  const { mutation, alerts, toasts, isClosed } = loadRestoreDialog(client, { error })
  mutation.onError(error)
  assert.deepEqual(alerts, ['userRestore.identityMismatch'])
  assert.equal(error.isHandledByBiz, true)
  assert.equal(isClosed(), false)
  assert.deepEqual(toasts, [])
  const failure = { data: { code: 50002 } }
  mutation.onError(failure)
  assert.deepEqual(toasts, [failure])
  client.clear()
})
