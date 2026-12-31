// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { createRequire } from 'node:module'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import ts from 'typescript'

const require = createRequire(import.meta.url)
const cellPath = '../src/routes/admin/cluster/resources/-components/unit-price-cell.tsx'
const routePath = '../src/routes/admin/cluster/resources/index.tsx'
const compile = async (path, dependencies) => {
  const source = await readFile(new URL(path, import.meta.url), 'utf8')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2022,
      jsx: ts.JsxEmit.ReactJSX,
    },
  })
  const module = { exports: {} }
  runInNewContext('(function(require, module, exports) {' + outputText + '\n})', {})(
    (name) => dependencies[name] ?? require(name),
    module,
    module.exports
  )
  return module.exports
}

async function cellHarness() {
  const writes = []
  const controls = []
  const passthrough = ({ children }) => children
  const { UnitPriceCell } = await compile(cellPath, {
    '@tanstack/react-query': {
      useQueryClient: () => ({}),
      useMutation: () => ({ mutate: (price) => writes.push(price), isPending: false }),
    },
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    sonner: { toast: { success() {} } },
    '@/components/ui/button': {
      Button: (props) => {
        controls.push(props)
        return createElement('button', { disabled: props.disabled }, props.children)
      },
    },
    '@/components/ui/input': {
      Input: (props) => createElement('input', { value: props.value, readOnly: true }),
    },
    '@/components/ui/popover': {
      Popover: passthrough,
      PopoverContent: passthrough,
      PopoverTrigger: passthrough,
    },
    '@/services/api/billing': {},
    '@/services/query/pagination-cache': {},
    '@/utils/billing': { formatBillingQuotePoints: (price) => price.toFixed(2) },
  })
  return { UnitPriceCell, writes, controls }
}

for (const [name, overrides, message] of [
  ['loading', { isLoading: true }, 'loading'],
  ['initial fetch failure', { isError: true }, 'loadError'],
  ['failed refresh with cached price', { isError: true, unitPrice: 2.5 }, 'loadError'],
  ['missing record', {}, 'missing'],
  ['invalid price', { unitPrice: NaN }, 'missing'],
]) {
  test(`unknown resource price is not editable: ${name}`, async () => {
    const { UnitPriceCell, writes, controls } = await cellHarness()
    const html = renderToStaticMarkup(
      createElement(UnitPriceCell, {
        resourceId: 1,
        unitPrice: undefined,
        isLoading: false,
        isError: false,
        ...overrides,
      })
    )
    assert.match(html, new RegExp(`resources.unitPrice.${message}`))
    assert.doesNotMatch(html, /<button|<input|0\.00/)
    assert.equal(controls.length, 0)
    assert.equal(writes.length, 0)
  })
}

for (const price of [0, 2.5]) {
  test(`a successfully loaded price of ${price} remains editable`, async () => {
    const { UnitPriceCell, writes, controls } = await cellHarness()
    const html = renderToStaticMarkup(
      createElement(UnitPriceCell, {
        resourceId: 1,
        unitPrice: price,
        isLoading: false,
        isError: false,
      })
    )
    assert.match(html, new RegExp(price.toFixed(2)))
    const save = controls.find((props) => props.disabled === false)
    assert.ok(save)
    save.onClick()
    assert.deepEqual(writes, [price])
  })
}

// Exercise the route's actual success callbacks so cache tests also cover wiring.
function successCallback(source, mutationName, scope) {
  const ast = ts.createSourceFile(
    'resource.tsx',
    source,
    ts.ScriptTarget.Latest,
    true,
    ts.ScriptKind.TSX
  )
  let callback
  function visit(node) {
    if (
      ts.isVariableDeclaration(node) &&
      node.name.getText(ast).includes(mutationName) &&
      node.initializer &&
      ts.isCallExpression(node.initializer)
    ) {
      callback = node.initializer.arguments[0].properties.find(
        (p) => p.name?.getText(ast) === 'onSuccess'
      )?.initializer
    }
    ts.forEachChild(node, visit)
  }
  visit(ast)
  assert.ok(callback, mutationName)
  const compiled = ts.transpileModule(`(${callback.getText(ast)})`, {
    compilerOptions: { target: ts.ScriptTarget.ES2022 },
  }).outputText
  return runInNewContext(compiled, scope)
}

for (const mutation of ['deleteResource', 'syncNvidiaLabel']) {
  test(`${mutation} refreshes resource and price caches after success`, async () => {
    const source = await readFile(new URL(routePath, import.meta.url), 'utf8')
    let refreshed = false
    const callback = successCallback(source, mutation, {
      queryClient: {},
      invalidateResourceLists: async () => {
        refreshed = true
      },
      toast: { success: () => assert.equal(refreshed, true) },
      t: (key) => key,
    })
    await callback()
    assert.equal(refreshed, true)
  })
}

test('price update refreshes admin prices and user previews before showing success', async () => {
  const source = await readFile(new URL(cellPath, import.meta.url), 'utf8')
  let refreshed = false
  let closed = false
  const callback = successCallback(source, 'updateUnitPrice', {
    queryClient: {},
    invalidateResourceBillingPrices: async () => {
      refreshed = true
    },
    toast: { success: () => assert.equal(refreshed, true) },
    t: (key) => key,
    setOpen: (open) => {
      closed = !open
    },
  })
  await callback()
  assert.equal(refreshed, true)
  assert.equal(closed, true)
})
