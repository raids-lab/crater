// Copyright 2026 The Crater Project Team, RAIDS-Lab
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import vm from 'node:vm'
import ts from 'typescript'

const source = readFileSync(
  new URL(
    '../src/routes/admin/operation-logs/-components/operation-type-filter.tsx',
    import.meta.url
  ),
  'utf8'
)

const expectedGroups = [
  [
    'operationLog.typeGroups.users',
    ['ApproveUser', 'AutoActivateUser', 'UpdateUserApprovalConfig', 'restore_user'],
  ],
  ['operationLog.typeGroups.jobs', ['AdminJobExec', 'DeleteJob', 'UpdateVPA']],
  [
    'operationLog.typeGroups.nodes',
    ['SetExclusive', 'CancelExclusive', 'SetUnschedulable', 'CancelUnschedulable', 'DrainNode'],
  ],
  [
    'operationLog.typeGroups.agent',
    ['UpdateLLMConfig', 'ResetLLMConfig', 'UpdateAgentExecutionPolicy'],
  ],
  [
    'operationLog.typeGroups.approvalOrders',
    ['SubmitApprovalOrder', 'EditApprovalOrder', 'WithdrawApprovalOrder'],
  ],
  ['operationLog.typeGroups.notices', ['PublishNotice', 'UpdateNotice', 'WithdrawNotice']],
  ['idleData.title', ['DataReclaim']],
]

const children = (node) => [node?.props?.children].flat(Infinity).filter(Boolean)
const descendants = (node) => [node, ...children(node).flatMap(descendants)]
const text = (node) => (typeof node === 'string' ? node : children(node).map(text).join(''))

function renderFilter(locale, value = 'all') {
  const translations = JSON.parse(
    readFileSync(new URL(`../src/i18n/locales/${locale}/translation.json`, import.meta.url), 'utf8')
  )
  const t = (key) => translations[key] ?? key
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX },
  })
  const exports = {}
  vm.runInNewContext(outputText, {
    exports,
    require: (name) => {
      if (name === 'react/jsx-runtime') {
        const jsx = (type, props) => ({ type, props })
        return { jsx, jsxs: jsx }
      }
      if (name === 'react-i18next') return { useTranslation: () => ({ t }) }
      return new Proxy({}, { get: (_, key) => key })
    },
  })
  const labels = Object.fromEntries(
    expectedGroups.flatMap(([, types]) =>
      types.map((type) => [type, t(`operationLog.type.${type}`)])
    )
  )
  const calls = []
  const tree = exports.OperationTypeFilter({
    value,
    labels,
    onValueChange: (next) => calls.push(next),
  })
  return { tree, t, labels, calls }
}

for (const locale of ['zhCN', 'enUS', 'ja', 'ko']) {
  test(`${locale}: all supported operation types are selectable`, () => {
    const { tree, t, labels, calls } = renderFilter(locale)
    const nodes = descendants(tree)
    const groups = nodes.filter((node) => node.type === 'DropdownMenuSub')
    assert.equal(groups.length, expectedGroups.length)
    for (const [index, [labelKey, types]] of expectedGroups.entries()) {
      assert.notEqual(t(labelKey), labelKey)
      const group = descendants(groups[index])
      const trigger = group.find((node) => node.type === 'DropdownMenuSubTrigger')
      assert.equal(text(trigger), t(labelKey))
      assert.equal(trigger.props.value, undefined)
      assert.equal(trigger.props.onSelect, undefined)
      assert.equal(trigger.props.onClick, undefined)
      const items = group.filter((node) => node.type === 'DropdownMenuRadioItem')
      assert.deepEqual(
        items.map((node) => node.props.value),
        types
      )
      assert.deepEqual(
        items.map(text),
        types.map((type) => labels[type])
      )
      for (const type of types) assert.notEqual(labels[type], `operationLog.type.${type}`)
    }
    const items = nodes.filter((node) => node.type === 'DropdownMenuRadioItem')
    assert.deepEqual(
      items.map((node) => node.props.value),
      ['all', ...expectedGroups.flatMap(([, types]) => types)]
    )
    assert.equal(new Set(items.map((node) => node.props.value)).size, items.length)
    assert.equal(text(items[0]), t('operationLog.filters.allTypes'))
    const radio = nodes.find((node) => node.type === 'DropdownMenuRadioGroup')
    assert.equal(radio.props.value, 'all')
    assert.equal(calls.length, 0)
    for (const item of items) radio.props.onValueChange(item.props.value)
    assert.deepEqual(
      calls,
      items.map((node) => node.props.value)
    )
  })

  test(`${locale}: an existing selected operation remains visible and selected`, () => {
    const { tree, labels } = renderFilter(locale, 'UpdateLLMConfig')
    const nodes = descendants(tree)
    assert.equal(text(nodes.find((node) => node.type === 'Button')), labels.UpdateLLMConfig)
    assert.equal(
      nodes.find((node) => node.type === 'DropdownMenuRadioGroup').props.value,
      'UpdateLLMConfig'
    )
  })
}

test('the log page keeps the existing single-type filter and all-types reset semantics', () => {
  const route = readFileSync(
    new URL('../src/routes/admin/operation-logs/index.tsx', import.meta.url),
    'utf8'
  )
  assert.match(
    route,
    /<OperationTypeFilter\s+value=\{getFilterValue\('operation_type'\) \|\| 'all'\}/
  )
  assert.match(route, /onValueChange=\{\(value\) => setFilterValue\('operation_type', value\)\}/)
  assert.match(route, /if \(value && value !== 'all'\)/)
})
