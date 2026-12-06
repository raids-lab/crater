import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import * as jsx from 'react/jsx-runtime'
import ts from 'typescript'

const source = readFileSync(
  new URL('../src/routes/admin/more/-components/user-approval-settings.tsx', import.meta.url),
  'utf8'
)
const { outputText } = ts.transpileModule(source, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX },
})

function settings(initialEnabled = true) {
  let confirmation = false
  let pending = false
  let mutation
  let refreshes = 0
  const calls = []
  const config = { data: { enabled: initialEnabled }, isPending: false }
  const runtime = {
    'react/jsx-runtime': jsx,
    react: { useState: () => [confirmation, (value) => (confirmation = value)] },
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    sonner: { toast: { success: () => {} } },
    '@tanstack/react-query': {
      useQuery: () => config,
      useQueryClient: () => ({ invalidateQueries: async () => refreshes++ }),
      useMutation: (options) => {
        mutation = options
        return {
          isPending: pending,
          mutate: (enabled) => {
            calls.push(enabled)
            pending = true
          },
        }
      },
    },
  }
  const exports = {}
  new Function('exports', 'require', outputText)(
    exports,
    (name) => runtime[name] ?? new Proxy({}, { get: (_, key) => key })
  )
  const nodes = (node) => [
    node,
    ...[node?.props?.children]
      .flat(Infinity)
      .filter((child) => child && typeof child === 'object')
      .flatMap(nodes),
  ]
  return {
    calls,
    find: (type) => nodes(exports.UserApprovalSettings()).find((node) => node.type === type).props,
    finish: async (success) => {
      if (success) {
        config.data = { enabled: calls.at(-1) }
        await mutation.onSuccess()
      } else {
        await mutation.onError()
      }
      pending = false
    },
    refreshes: () => refreshes,
  }
}

test('disabling approval requires confirmation and cancel preserves the setting', () => {
  const page = settings()
  page.find('Switch').onCheckedChange(false)
  assert.deepEqual(page.calls, [])
  assert.equal(page.find('AlertDialog').open, true)
  assert.equal(page.find('Switch').checked, true)
  page.find('AlertDialog').onOpenChange(false)
  assert.equal(page.find('AlertDialog').open, false)
  assert.equal(page.find('Switch').checked, true)
  assert.deepEqual(page.calls, [])
})

test('confirmed disable locks controls until the server update completes', async () => {
  const page = settings()
  page.find('Switch').onCheckedChange(false)
  let prevented = false
  page.find('AlertDialogAction').onClick({ preventDefault: () => (prevented = true) })
  assert.equal(prevented, true)
  assert.deepEqual(page.calls, [false])
  for (const type of ['Switch', 'AlertDialogAction', 'AlertDialogCancel']) {
    assert.equal(page.find(type).disabled, true)
  }
  page.find('AlertDialog').onOpenChange(false)
  assert.equal(page.find('AlertDialog').open, true)
  await page.finish(true)
  assert.equal(page.find('Switch').checked, false)
  assert.equal(page.find('AlertDialog').open, false)
  assert.equal(page.find('Switch').disabled, false)
  assert.equal(page.refreshes(), 1)
})

test('failed disable refreshes server state and leaves confirmation available', async () => {
  const page = settings()
  page.find('Switch').onCheckedChange(false)
  page.find('AlertDialogAction').onClick({ preventDefault() {} })
  await page.finish(false)
  assert.equal(page.find('Switch').checked, true)
  assert.equal(page.find('Switch').disabled, false)
  assert.equal(page.find('AlertDialog').open, true)
  assert.equal(page.refreshes(), 1)
})

test('enabling approval submits directly', () => {
  const page = settings(false)
  page.find('Switch').onCheckedChange(true)
  assert.deepEqual(page.calls, [true])
  assert.equal(page.find('AlertDialog').open, false)
})
