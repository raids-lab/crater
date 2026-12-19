import { createInstance } from 'i18next'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { createRequire } from 'node:module'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import ts from 'typescript'

const require = createRequire(import.meta.url)
async function compile(path, dependencies = {}) {
  const source = await readFile(new URL('../src/' + path, import.meta.url), 'utf8')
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
const resource = await compile('utils/resource.ts')
const request = await compile('utils/resource-request.ts')
const billing = await compile('utils/billing.ts', {
  './resource': resource,
  './resource-request': request,
})
const visibility = await compile('utils/billing-visibility.ts')

for (const [name, raw, expected] of [
  ['memory', '1.5Gi', 1.5],
  ['memory', '0.5Gi', 0.5],
  ['memory', '1.5Ti', 1536],
  ['memory', '512Mi', 0.5],
  ['memory', '1048576Ki', 1],
  ['memory', '1073741824', 1],
  ['memory', '1G', 1e9 / 2 ** 30],
  ['memory', '1e9', 1e9 / 2 ** 30],
  ['memory', '0', 0],
  ['cpu', '500m', 0.5],
  ['cpu', '250000u', 0.25],
  ['nvidia.com/gpu', '2', 2],
  ['memory', '1oops', undefined],
  ['memory', '-1Gi', undefined],
])
  test(`quantity ${name} ${raw}`, () =>
    assert.equal(resource.convertKResourceToResource(name, raw), expected))

const gpuResource = {
  cpu: 2,
  memory: 0.5,
  gpu: { model: 'nvidia.com/gpu', count: 2 },
  network: { enabled: true, model: 'rdma/shared' },
  vgpu: { enabled: true, models: [{ label: 'nvidia.com/gpucores', value: 50 }] },
}
for (const count of [0, 2, NaN]) {
  test(`resource submission and preview rules for GPU count ${count}`, () => {
    const result = request.convertToResourceList({
      ...gpuResource,
      gpu: { ...gpuResource.gpu, count },
    })
    assert.equal(result.cpu, '2')
    assert.equal(result.memory, '0.5Gi')
    assert.equal(result['rdma/shared'], count > 0 ? '1' : undefined)
    assert.equal(result['nvidia.com/gpucores'], count > 0 ? '50' : undefined)
    assert.equal(result['nvidia.com/gpu'], count > 0 ? '2' : undefined)
  })
}

test('missing GPU model and disabled extensions are omitted', () => {
  assert.equal(
    request.convertToResourceList({ ...gpuResource, gpu: { count: 2 } })['rdma/shared'],
    undefined
  )
  const result = request.convertToResourceList({
    ...gpuResource,
    network: { enabled: false },
    vgpu: { enabled: false },
  })
  assert.equal(result['rdma/shared'], undefined)
  assert.equal(result['nvidia.com/gpucores'], undefined)
})
const prices = {
  cpu: { label: 'CPU', unitPrice: 3 },
  memory: { label: '内存', unitPrice: 0.2 },
  'nvidia.com/gpu': { label: 'GPU', unitPrice: 5 },
}
const mixed = { cpu: '2', memory: '512Mi', 'nvidia.com/gpu': '2' }

test('shared CPU/memory/GPU example costs 8.05 points for half an hour', () => {
  const [summary] = billing.summarizeBillingPriceEntries([{ resourceList: mixed }], prices)
  assert.equal(summary.subtotalPerHour / 2, 8.05)
})
test('distributed quote equals aggregate submission and responds to replica counts', () => {
  for (const replicas of [1, 3]) {
    const summaries = billing.summarizeBillingPriceEntries(
      [
        { label: 'PS', resourceList: { cpu: '1', memory: '1Gi' }, multiplier: 1 },
        { label: 'Worker', resourceList: mixed, multiplier: replicas },
      ],
      prices
    )
    const total = summaries.reduce((sum, summary) => sum + summary.subtotalPerHour, 0)
    assert.ok(Math.abs(total - (3.2 + replicas * 16.1)) < 1e-10)
    assert.ok(Math.abs(summaries[1].unitCostPerHour - 16.1) < 1e-10)
  }
})
test('unknown prices and quantities do not become free', () => {
  for (const raw of ['0.5Gi', 'invalid']) {
    const [summary] = billing.summarizeBillingPriceEntries(
      [{ resourceList: { cpu: '2', memory: raw } }],
      { cpu: prices.cpu }
    )
    assert.equal(summary.subtotalPerHour, undefined)
    assert.equal(summary.knownSubtotalPerHour, 6)
  }
  const [empty] = billing.summarizeBillingPriceEntries(
    [{ resourceList: request.convertToResourceList({}) }],
    prices
  )
  assert.equal(empty.subtotalPerHour, undefined)
  const [free] = billing.summarizeBillingPriceEntries([{ resourceList: { memory: '0.5Gi' } }], {
    memory: { label: '内存', unitPrice: 0 },
  })
  assert.equal(free.subtotalPerHour, 0)
})

async function renderPreview(
  status,
  pricesQuery,
  entries = [{ resourceList: mixed }],
  language = 'zh'
) {
  let queryIndex = 0
  let retries = 0
  const localeDir = language === 'zh' ? 'zhCN' : 'enUS'
  const translation = JSON.parse(
    await readFile(
      new URL(`../src/i18n/locales/${localeDir}/translation.json`, import.meta.url),
      'utf8'
    )
  )
  const i18n = createInstance()
  await i18n.init({ lng: language, resources: { [language]: { translation } } })
  const { BillingPricePreview } = await compile('components/custom/billing-price-preview.tsx', {
    'react-i18next': { useTranslation: () => ({ t: i18n.t, i18n }) },
    '@tanstack/react-query': {
      useQuery: () => ({
        refetch: () => retries++,
        ...(queryIndex++ === 0 ? status : pricesQuery),
      }),
    },
    '@/services/query/billing': { billingStatusQueryOptions: () => ({}) },
    '@/services/api/billing': {},
    '@/utils/billing': billing,
    '@/utils/billing-visibility': visibility,
    '@/lib/utils': { cn: (...classes) => classes.join(' ') },
    '@/components/ui/badge': { Badge: ({ children }) => createElement('span', {}, children) },
    '@/components/ui/button': {
      Button: ({ children, onClick }) => {
        if (status.triggerRetry) onClick()
        return createElement('button', {}, children)
      },
    },
  })
  return { html: renderToStaticMarkup(createElement(BillingPricePreview, { entries })), retries }
}
const active = { isSuccess: true, data: { featureEnabled: true, active: true, jobFreeMinutes: 15 } }
for (const [name, query, text] of [
  ['loading', { isPending: true }, '正在加载资源价格'],
  ['failed', { isError: true }, '无法加载资源价格'],
  ['failed refresh', { isError: true, data: prices }, '无法加载资源价格'],
  ['missing price', { isSuccess: true, data: { cpu: prices.cpu } }, '完整报价暂不可用'],
])
  test(`quote state ${name}`, async () => {
    const { html } = await renderPreview(active, query)
    assert.match(html, new RegExp(text))
    assert.doesNotMatch(html, /当前所申请的资源免费|作业预估总价/)
  })
test('failed quote offers retry and explicit zero is free', async () => {
  const retry = await renderPreview({ ...active, triggerRetry: true }, { isError: true })
  assert.equal(retry.retries, 1)
  const free = await renderPreview(
    active,
    { isSuccess: true, data: { memory: { label: '内存', unitPrice: 0 } } },
    [{ resourceList: { memory: '1Gi' } }]
  )
  assert.match(free.html, /当前所申请的资源免费/)
})

test('quote totals and free-duration information use the selected language', async () => {
  const { html } = await renderPreview(active, { isSuccess: true, data: prices }, undefined, 'en')
  assert.match(html, /Estimated job total/)
  assert.match(html, /15 free minutes/)
  assert.doesNotMatch(html, /作业预估总价|免费时长/)
})
test('inactive billing preserves visibility', async () => {
  const { html } = await renderPreview(
    { ...active, data: { featureEnabled: true, active: false } },
    {}
  )
  assert.equal(html, '')
})

test('a GPU request needs a model while zero GPUs allow a complete quote', async () => {
  const formResource = { cpu: 2, memory: 2 }
  const pendingEntry = billing.quoteResourceRequest({ ...formResource, gpu: { count: 2 } })
  const { html } = await renderPreview(active, { isSuccess: true, data: prices }, [pendingEntry])
  assert.match(html, /请补齐资源配置/)
  assert.match(html, /已知资源小计/)
  assert.doesNotMatch(html, /作业预估总价|当前所申请的资源免费/)

  const entry = billing.quoteResourceRequest({ ...formResource, gpu: { count: 0 } })
  const [summary] = billing.summarizeBillingPriceEntries([entry], prices)
  assert.equal(summary.subtotalPerHour, 6.4)
})

test('zero, fractional and unfinished replica counts cannot produce a complete quote', async () => {
  for (const multiplier of [0, 1.5, NaN]) {
    const { html } = await renderPreview(active, { isSuccess: true, data: prices }, [
      { label: 'Master', resourceList: mixed, multiplier: 1 },
      { label: 'Worker', resourceList: mixed, multiplier },
    ])
    assert.match(html, /副本数须为正整数/)
    assert.doesNotMatch(html, /作业预估总价|当前所申请的资源免费/)
  }
})

test('a positive low price stays visible in the unit price and hourly total', async () => {
  const { html } = await renderPreview(
    active,
    { isSuccess: true, data: { memory: { label: '内存', unitPrice: 0.001 } } },
    [{ resourceList: { memory: '0.5Gi' } }]
  )
  assert.match(html, /0[.,]001/)
  assert.match(html, /0[.,]0005/)
  assert.doesNotMatch(html, /当前所申请的资源免费/)
})
