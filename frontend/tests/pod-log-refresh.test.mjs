// Copyright 2026 The Crater Project Team, RAIDS-Lab
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import ts from 'typescript'

const interval = 10_000
const source = readFileSync(
  new URL('../src/components/codeblock/use-pod-container-selection.ts', import.meta.url),
  'utf8'
)
const { outputText } = ts.transpileModule(source, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
})

function harness() {
  let selection
  let queryOptions
  let response
  const imports = {
    react: {
      useState: () => [
        selection,
        (next) => {
          selection = next
        },
      ],
    },
    '@tanstack/react-query': {
      useQuery: (options) => {
        queryOptions = options
        return { data: response && options.select(response) }
      },
    },
    '@/services/api/tool': {},
    '@/lib/constants': { REFETCH_INTERVAL: interval },
  }
  const exports = {}
  new Function('exports', 'require', outputText)(exports, (name) => imports[name])
  return {
    render(containers, pod = 'test-pod', pollUntilReady = true) {
      response = containers && { data: { containers } }
      return exports.usePodContainerSelection('test-namespace', pod, pollUntilReady)
    },
    refetchInterval() {
      return queryOptions.refetchInterval({
        state: { status: response ? 'success' : 'pending', data: response },
      })
    },
  }
}

for (const name of ['custom', 'jupyter']) {
  test(`${name} logs use the running state when the same container finishes starting`, () => {
    const page = harness()
    const waiting = { name, state: { waiting: { reason: 'ContainerCreating' } } }
    const running = { name, state: { running: {} } }

    assert.equal(page.render([]).selectedContainer, undefined)
    assert.equal(page.refetchInterval(), interval)
    assert.equal(page.render([waiting]).selectedContainer, waiting)
    assert.equal(page.refetchInterval(), interval)

    assert.equal(page.render([running]).selectedContainer, running)
    assert.equal(page.refetchInterval(), false)
  })
}

test('an explicit container follows fresh data and does not carry over to another Pod', () => {
  const page = harness()
  const primary = { name: 'primary', state: { running: {} } }
  const sidecar = { name: 'sidecar', state: { waiting: {} } }
  const refreshed = { ...sidecar, state: { running: {} } }

  page.render([primary, sidecar]).setSelectedContainer(sidecar)
  assert.equal(page.render([primary, sidecar]).selectedContainer, sidecar)
  assert.equal(page.refetchInterval(), interval)
  assert.equal(page.render([primary, refreshed]).selectedContainer, refreshed)
  assert.equal(page.refetchInterval(), false)
  assert.equal(page.render([primary, refreshed], 'another-pod').selectedContainer, primary)
})

test('terminal dialogs do not poll container startup', () => {
  const page = harness()
  page.render([{ name: 'jupyter', state: { waiting: {} } }], 'test-pod', false)
  assert.equal(page.refetchInterval(), false)
})
