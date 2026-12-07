/**
 * Copyright 2026 The Crater Project Team, RAIDS-Lab
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'

const compilerOptions = { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 }
const capabilitySource = await readFile(
  new URL('../src/components/agent/form-capabilities.ts', import.meta.url),
  'utf8'
)
const catalog = await readFile(
  new URL('../src/components/agent/form-capabilities.json', import.meta.url),
  'utf8'
)
const { outputText } = ts.transpileModule(
  capabilitySource.replace(
    "import catalog from './form-capabilities.json'",
    `const catalog = ${catalog}`
  ),
  { compilerOptions }
)
const {
  needsAgentFormOptions,
  agentNavigationFormTarget,
  isAgentNavigationBlocked,
  isAgentNavigationDestination,
  isAgentNavigationUnfinished,
} = await import(`data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`)
const panelSource = await readFile(
  new URL('../src/components/agent/crater-agent-panel.tsx', import.meta.url),
  'utf8'
)
const panelAST = ts.createSourceFile(
  'panel.tsx',
  panelSource,
  ts.ScriptTarget.Latest,
  true,
  ts.ScriptKind.TSX
)

// Exercise the production event handlers without mounting the entire chat panel.
function panelHandler(name, dependencies) {
  let initializer
  function visit(node) {
    if (ts.isVariableDeclaration(node) && node.name.getText(panelAST) === name) {
      initializer = node.initializer
    }
    ts.forEachChild(node, visit)
  }
  visit(panelAST)
  assert.ok(initializer, name)
  const compiled = ts.transpileModule(
    `const implementation = ${initializer.getText(panelAST)}; implementation;`,
    { compilerOptions }
  )
  return runInNewContext(compiled.outputText, { ...dependencies })
}

const jupyter = '/portal/jobs/new/jupyter-job'
const images = '/portal/env/images'
const navigation = (id, path, assistForm = false) => ({
  type: 'tool-navigate_to_page',
  toolCallId: id,
  state: 'input-available',
  input: { path, assistForm },
})

function navigationHarness(parts, ready = true) {
  const events = []
  const notices = []
  const dependencies = {
    messages: [{ id: 'answer', parts }],
    t: (key) => key,
    isAgentNavigationBlocked,
    isAgentNavigationDestination,
    needsAgentFormOptions,
    agentNavigationFormTarget,
    identity: 'user',
    cloneTarget: () => undefined,
    isRecord: (value) => typeof value === 'object' && value !== null && !Array.isArray(value),
    formRuntimeRef: { current: undefined },
    actionContextRef: { current: undefined },
    pendingFormActionRef: { current: undefined },
    clearActionContext: () => {},
    withToolAction: (action) => action(),
    navigate: async ({ to }) => {
      events.push(`navigate:${to}`)
    },
    waitForFormOptions: async () => {
      events.push('wait')
      return ready
    },
    toast: { error: (message) => notices.push(message) },
    saveToolOutput: async (_, part, output) => {
      events.push(`save:${part.toolCallId}`)
      part.state = 'output-available'
      part.output = output
    },
  }
  dependencies.queueFormAction = (messageID, toolCallID, path, capabilityID) => {
    dependencies.pendingFormActionRef.current = {
      messageID,
      toolCallID,
      path,
      capabilityID,
      automatic: true,
    }
  }
  dependencies.ensureNavigationOrder = panelHandler('ensureNavigationOrder', dependencies)
  return { events, notices, dependencies, navigate: panelHandler('navigateFromTool', dependencies) }
}

test('pure Jupyter and image-list navigation skips unopened forms and preserves card order', async () => {
  const first = navigation('jupyter', jupyter)
  const second = navigation('images', images)
  const readResult = {
    type: 'tool-list_nodes',
    toolCallId: 'nodes',
    state: 'output-available',
    output: [{ name: 'worker' }],
  }
  const harness = navigationHarness([readResult, first, second])
  await assert.rejects(harness.navigate('answer', second, images), /navigationWaiting/)
  assert.deepEqual(harness.events, [])
  await harness.navigate('answer', first, jupyter)
  await harness.navigate('answer', second, images)
  assert.deepEqual(harness.events, [
    `navigate:${jupyter}`,
    'save:jupyter',
    `navigate:${images}`,
    'save:images',
  ])
  assert.deepEqual(harness.notices, [])
})

test('old navigation cards without assistForm also skip form loading', async () => {
  const part = navigation('legacy', images)
  delete part.input.assistForm
  const harness = navigationHarness([part])
  await harness.navigate('answer', part, images)
  assert.deepEqual(harness.events, [`navigate:${images}`, 'save:legacy'])
  assert.deepEqual(harness.notices, [])
})

test('form navigation saves a waiting action immediately without blocking the next readiness check', async () => {
  const part = navigation('assist', jupyter, true)
  const harness = navigationHarness([part])
  await harness.navigate('answer', part, jupyter)
  assert.deepEqual(harness.events, [`navigate:${jupyter}`, 'save:assist'])
  assert.equal(part.output.assistanceStatus, 'waiting')
  assert.equal(harness.dependencies.pendingFormActionRef.current.toolCallID, 'assist')
  assert.deepEqual(harness.notices, [])
})

test('missing options leave the same action waiting rather than marking its assistance complete', async () => {
  const part = navigation('assist', jupyter, true)
  const harness = navigationHarness([part], false)
  await harness.navigate('answer', part, jupyter)
  assert.deepEqual(harness.notices, [])
  assert.equal(part.output.assistanceStatus, 'waiting')
})

test('image-build navigation never opens or waits for a form, including old cards', async () => {
  const path = '/portal/env/registry'
  assert.equal(needsAgentFormOptions({ assistForm: true }, path), false)
  assert.equal(agentNavigationFormTarget({ assistForm: true }, path), undefined)
  for (const assistForm of [false, true]) {
    const part = navigation('build', path, assistForm)
    const harness = navigationHarness([part])
    await harness.navigate('answer', part, path)
    assert.deepEqual(harness.events, [`navigate:${path}`, 'save:build'])
    assert.deepEqual(harness.notices, [])
    assert.equal(part.output.capabilityId, undefined)
    assert.equal(isAgentNavigationUnfinished(part), false)
  }
})

function pollHarness(status = 'waiting') {
  const first = navigation('first', jupyter, true)
  first.state = 'output-available'
  first.output = { status: 'accepted', path: jupyter, assistanceStatus: status }
  const second = navigation('second', images)
  let ready = false
  let calls = 0
  const dependencies = {
    open: true,
    busy: false,
    messages: [{ id: 'answer', role: 'assistant', parts: [first, second] }],
    interactionLockedRef: { current: false },
    jobClone: { advance: () => false, actions: () => undefined },
    liveCloneMessageRef: { current: undefined },
    cloneTarget: () => undefined,
    readAgentSubmission: () => undefined,
    formActionTimer: { current: undefined },
    checkFormActionRef: { current: () => {} },
    window: { clearTimeout: () => {}, setTimeout: () => 1 },
    toolExecutingRef: { current: false },
    isAgentNavigationUnfinished,
    isRecord: (value) => typeof value === 'object' && value !== null,
    agentNavigationFormTarget,
    pendingFormActionRef: { current: undefined },
    pathnameRef: { current: jupyter },
    continuedNavigationRef: { current: new Set() },
    continuationRef: { current: undefined },
    formRuntimeRef: {
      current: {
        instanceId: 'form',
        capability: { id: 'job.jupyter' },
        optionsReady: () => ready,
        optionsStatus: () => (ready ? 'ready' : 'loading'),
      },
    },
    withToolAction: (action) => action(),
    saveToolOutput: async (_, part, output) => {
      part.output = output
    },
    toast: { error: () => {} },
    setRequestLocked: () => {},
    clearError: () => {},
    setCancelled: () => {},
    setResponseOutcome: () => {},
    sendMessage: () => {
      calls += 1
    },
  }
  let assignment
  function visit(node) {
    if (ts.isBinaryExpression(node) && node.left.getText(panelAST) === 'checkFormActionRef.current')
      assignment = node.right
    ts.forEachChild(node, visit)
  }
  visit(panelAST)
  assert.ok(assignment)
  const compiled = ts.transpileModule(`const poll = ${assignment.getText(panelAST)}; poll;`, {
    compilerOptions,
  })
  const poll = runInNewContext(compiled.outputText, dependencies)
  return {
    first,
    second,
    dependencies,
    poll,
    ready: () => {
      ready = true
    },
    calls: () => calls,
  }
}

test('first form resumes with a second unresolved navigation and only unlocks it after apply or skip', () => {
  const h = pollHarness()
  h.ready()
  h.poll()
  assert.equal(h.calls(), 1)
  assert.equal(h.dependencies.continuationRef.current, 'first')
  assert.equal(isAgentNavigationBlocked([h.first, h.second], 'second'), true)
  h.first.output.assistanceStatus = 'completed'
  assert.equal(isAgentNavigationBlocked([h.first, h.second], 'second'), false)
})

test('candidate timeout preserves retry and late readiness resumes the original action once', () => {
  const h = pollHarness()
  h.poll()
  h.dependencies.pendingFormActionRef.current.startedAt = 0
  h.poll()
  assert.equal(h.first.output.assistanceStatus, 'options-error')
  assert.equal(h.calls(), 0)
  h.ready()
  h.poll()
  h.dependencies.interactionLockedRef.current = false
  h.poll()
  assert.equal(h.calls(), 1)
})

test('candidate query errors keep a continue entry and do not generate with missing options', async () => {
  const h = pollHarness()
  h.dependencies.formRuntimeRef.current.optionsStatus = () => 'error'
  h.poll()
  assert.equal(h.first.output.assistanceStatus, 'options-error')
  assert.equal(h.calls(), 0)
  assert.equal(isAgentNavigationBlocked([h.first, h.second], 'second'), true)
  let refetches = 0
  h.dependencies.formRuntimeRef.current.retryOptions = async () => {
    refetches += 1
    h.ready()
  }
  h.dependencies.withToolAction = (action) => action()
  h.dependencies.ensureNavigationOrder = () => {}
  h.dependencies.navigate = async () => {}
  h.dependencies.queueFormAction = (_, toolCallID, path, capabilityID) => {
    h.dependencies.pendingFormActionRef.current = {
      messageID: 'answer',
      toolCallID,
      path,
      capabilityID,
      automatic: true,
    }
  }
  const retry = panelHandler('continueFormAction', h.dependencies)
  await retry('answer', h.first)
  assert.equal(refetches, 1)
  h.poll()
  assert.equal(h.calls(), 1)
})

for (const status of ['failed', 'canceled']) {
  test(`${status}: no automatic retry loop; original card can be resumed explicitly`, () => {
    const h = pollHarness(status)
    h.ready()
    h.poll()
    assert.equal(h.calls(), 0)
    h.dependencies.pendingFormActionRef.current.automatic = true
    h.poll()
    assert.equal(h.calls(), 1)
  })
}

test('matching route but different form capability cannot start a continuation', () => {
  const h = pollHarness()
  h.ready()
  h.dependencies.formRuntimeRef.current.capability.id = 'job.webide'
  h.poll()
  assert.equal(h.calls(), 0)
})

test('form application waits for durable confirmation and leaves all values untouched on 503', async () => {
  const runtime = {
    instanceId: 'instance',
    account: 'account-a',
    capability: { id: 'job.jupyter', schemaVersion: 1 },
    apply: async (_patches, beforeApply) => {
      await beforeApply(['gpu'])
      applied += 1
      return ['gpu']
    },
  }
  let applied = 0
  let fail = true
  let switchAccount = false
  let confirmations = 0
  const queueRef = { current: 'account-a' }
  const apply = panelHandler('applyFormPatch', {
    formRuntime: runtime,
    formRuntimeRef: { current: runtime },
    messages: [],
    isRecord: (value) => !!value && typeof value === 'object',
    currentScope: () => ({ userId: 1, account: queueRef.current, conversationId: 'conversation' }),
    userIdRef: { current: 1 },
    activeConversationIDRef: { current: 'conversation' },
    queueRef,
    withToolAction: (action) => action(),
    t: (key) => key,
    toast: { success: () => {} },
    saveToolOutput: async () => {
      confirmations += 1
      if (fail) throw new Error('503')
      if (switchAccount) queueRef.current = 'account-b'
      return { status: 'accepted' }
    },
  })
  const part = { input: { instanceId: 'instance', capabilityId: 'job.jupyter', schemaVersion: 1 } }
  await assert.rejects(apply('answer', part, []), /503/)
  assert.equal(applied, 0)
  fail = false
  await apply('answer', part, [])
  assert.equal(applied, 1)
  switchAccount = true
  await assert.rejects(apply('answer', part, []), /formChanged/)
  assert.equal(applied, 1, 'an account switch while saving must not apply an old proposal')
  await assert.rejects(apply('answer', part, []), /formChanged/)
  assert.equal(confirmations, 3, 'an old account proposal must not save another confirmation')
})

test('image builds retain manual forms and template buttons without Agent registration', async () => {
  for (const name of ['pip-apt', 'dockerfile', 'envd', 'envd-raw']) {
    const source = await readFile(
      new URL(`../src/components/image/registry/${name}-sheet.tsx`, import.meta.url),
      'utf8'
    )
    assert.doesNotMatch(source, /useAgentFormCapability|AgentActionButton|defineAgentFormFields/)
    assert.match(source, /FormImportButton/)
    assert.match(source, /FormExportButton/)
    assert.match(source, /form\.handleSubmit\(onSubmit\)/)
  }
})

test('navigation keeps identity checks and cannot open an administrator page as a user', async () => {
  const part = navigation('forbidden', '/admin/jobs')
  const harness = navigationHarness([part])
  await assert.rejects(harness.navigate('answer', part, '/admin/jobs'), /navigationNotAllowed/)
  assert.deepEqual(harness.events, [])
})

test('resolved, canceled, failed, or incomplete navigation does not deadlock later cards', () => {
  const first = navigation('first', jupyter)
  const second = navigation('second', images)
  assert.equal(isAgentNavigationBlocked([first, second], 'first'), false)
  assert.equal(isAgentNavigationBlocked([first, second], 'second'), true)
  for (const state of ['output-available', 'output-error', 'input-streaming']) {
    assert.equal(isAgentNavigationBlocked([{ ...first, state }, second], 'second'), false)
  }
  assert.equal(
    isAgentNavigationBlocked(
      [{ ...first, state: 'output-available', output: { status: 'rejected' } }, second],
      'second'
    ),
    false
  )
  assert.equal(
    isAgentNavigationBlocked([{ ...first, type: 'tool-navigate_to_job_detail' }, second], 'second'),
    true
  )
  assert.equal(
    isAgentNavigationBlocked([first, { ...second, type: 'tool-propose_form_patch' }], 'second'),
    false
  )
  assert.equal(isAgentNavigationBlocked([first], 'stale-tool'), true)
  assert.equal(needsAgentFormOptions({ assistForm: true }, '/portal/overview'), false)
})

for (const locale of ['zhCN', 'enUS', 'ja', 'ko']) {
  test(`${locale}: navigation feedback is translated`, async () => {
    const translation = JSON.parse(
      await readFile(
        new URL(`../src/i18n/locales/${locale}/translation.json`, import.meta.url),
        'utf8'
      )
    )
    for (const key of ['craterAgent.formNotReady', 'craterAgent.navigationWaiting']) {
      assert.equal(typeof translation[key], 'string')
      assert.ok(translation[key].trim())
    }
  })
}
