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
    fileName: path,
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
    'react-i18next': {
      useTranslation: () => ({
        t: (key, data) => (data?.points ? `${data.points} points / ${data.unit} / h` : key),
        i18n: { resolvedLanguage: 'en' },
      }),
    },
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
    '@/utils/billing': {
      billingResourceUnit: (name) =>
        ({ cpu: 'billing.unit.core', memory: 'billing.unit.gib' })[name],
      formatBillingUnitPrice: (price) => price.toFixed(2),
    },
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
        resourceName: 'memory',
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
        resourceName: 'memory',
        unitPrice: price,
        isLoading: false,
        isError: false,
      })
    )
    assert.ok(html.includes(`${price.toFixed(2)} points / billing.unit.gib / h`))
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

test('the quote uses the submitted resource conversion and GPU gates', async () => {
  const resource = await compile('../src/utils/resource.ts', {})
  const { convertToResourceList } = await compile('../src/utils/form.ts', {})
  const { estimateBillingPrice } = await compile('../src/utils/billing.ts', {
    './resource': resource,
  })
  const prices = {
    cpu: { label: 'CPU', unitPrice: 3 },
    memory: { label: 'Memory', unitPrice: 0.2 },
    'nvidia.com/gpu': { label: 'GPU', unitPrice: 5 },
    'rdma.test/shared': { label: 'RDMA', unitPrice: 0.75 },
    'vgpu.test/cores': { label: 'vGPU', unitPrice: 0.1 },
  }
  const config = {
    cpu: 2,
    memory: 1,
    gpu: { count: 2, model: 'nvidia.com/gpu' },
    network: { enabled: true, model: 'rdma.test/shared' },
    vgpu: { enabled: true, models: [{ label: 'vgpu.test/cores', value: 3 }] },
  }
  const submitted = convertToResourceList(config)
  assert.deepEqual(
    { ...submitted },
    {
      cpu: '2',
      memory: '1Gi',
      'nvidia.com/gpu': '2',
      'rdma.test/shared': '1',
      'vgpu.test/cores': '3',
    }
  )
  assert.equal(estimateBillingPrice(submitted, prices).pointsPerHour, 17.25)
  const cpuOnly = convertToResourceList({ ...config, gpu: { ...config.gpu, count: 0 } })
  assert.deepEqual({ ...cpuOnly }, { cpu: '2', memory: '1Gi' })
  assert.equal(estimateBillingPrice(cpuOnly, prices).pointsPerHour, 6.2)
})

test('Kubernetes quantities and price availability produce distinct quote states', async () => {
  const resource = await compile('../src/utils/resource.ts', {})
  const { estimateBillingPrice } = await compile('../src/utils/billing.ts', {
    './resource': resource,
  })
  const prices = {
    cpu: { label: 'CPU', unitPrice: 3 },
    memory: { label: 'Memory', unitPrice: 0.2 },
    'nvidia.com/gpu': { label: 'GPU', unitPrice: 5 },
  }
  for (const memory of ['512Mi', '0.5Gi', '524288Ki', '536870912', '536870912e0']) {
    const quote = estimateBillingPrice({ cpu: '2000m', memory, 'nvidia.com/gpu': '2' }, prices)
    assert.equal(quote.state, 'ready')
    assert.equal(quote.pointsPerHour / 2, 8.05)
  }
  assert.equal(resource.convertKResourceToResource('cpu', '250m'), 0.25)
  assert.equal(resource.convertKResourceToResource('memory', '1.5Gi'), 1.5)
  assert.equal(resource.convertKResourceToResource('memory', '1G'), 1_000_000_000 / 2 ** 30)
  assert.equal(resource.convertKResourceToResource('cpu', '2.5e-1'), 0.25)
  assert.equal(estimateBillingPrice({ cpu: '2Kg' }, prices).state, 'incomplete')
  assert.equal(estimateBillingPrice(undefined, prices).state, 'incomplete')
  const missing = estimateBillingPrice({ cpu: '1', 'rdma.test/shared': '1' }, prices)
  assert.equal(missing.state, 'missing')
  assert.deepEqual([...missing.names], ['rdma.test/shared'])
  const free = estimateBillingPrice({ cpu: '1' }, { cpu: { label: 'CPU', unitPrice: 0 } })
  assert.equal(free.state, 'ready')
  assert.equal(free.pointsPerHour, 0)
})

test('distributed quotes multiply each role by its submitted replica count', async () => {
  const resource = await compile('../src/utils/resource.ts', {})
  const { aggregateResourceLists, convertToResourceList, defaultResource } = await compile(
    '../src/utils/form.ts',
    {}
  )
  const { estimateBillingPrice } = await compile('../src/utils/billing.ts', {
    './resource': resource,
  })
  const gpu = { count: 1, model: 'nvidia.com/gpu' }
  const requests = aggregateResourceLists([
    {
      resources: convertToResourceList({ ...defaultResource, cpu: 4, memory: 16, gpu }),
      replicas: 1,
    },
    {
      resources: convertToResourceList({
        ...defaultResource,
        cpu: 8,
        memory: 32,
        gpu: { ...gpu, count: 2 },
      }),
      replicas: 2,
    },
  ])
  assert.deepEqual({ ...requests }, { cpu: '20', memory: '80Gi', 'nvidia.com/gpu': '5' })
  const prices = {
    cpu: { label: 'CPU', unitPrice: 3 },
    memory: { label: 'Memory', unitPrice: 0.2 },
    'nvidia.com/gpu': { label: 'GPU', type: 'gpu', unitPrice: 5 },
  }
  const quote = estimateBillingPrice(requests, prices)
  assert.equal(quote.state, 'ready')
  assert.equal(quote.pointsPerHour, 101)
  assert.deepEqual(
    Array.from(quote.items, ({ amount, unit }) => [amount, unit]),
    [
      [20, 'billing.unit.core'],
      [80, 'billing.unit.gib'],
      [5, 'billing.unit.card'],
    ]
  )
})
