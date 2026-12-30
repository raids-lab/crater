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

import { loadAgentModule } from './agent_test_module.mjs'

const status = await loadAgentModule('agent-tool-status')
const catalog = JSON.parse(await readFile(new URL('../src/components/agent/form-capabilities.json', import.meta.url), 'utf8'))
const capabilities = await loadAgentModule('form-capabilities', {
  './agent-tool-status': status,
  './form-capabilities.json': { default: catalog },
})
const { agentMessageNeedsConfirmation, agentNavigationFormTarget, isAgentNavigationBlocked, isAgentNavigationUnfinished,
  needsAgentFormOptions } = capabilities
const agentContext = await loadAgentModule('agent-context')
const pageContext = await loadAgentModule('agent-page-context')

const jupyter = '/portal/jobs/new/jupyter-job'
const images = '/portal/env/images'
const navigation = (id, path, assistForm = false) => ({
  type: 'tool-navigate_to_page',
  toolCallId: id,
  state: 'input-available',
  input: { path, assistForm },
})

async function navigationHarness(parts, runtime, disableWebIDE = false) {
  const events = []
  const notices = []
  const effects = []
  const continuations = []
  const message = { id: 'answer', role: 'assistant', parts }
  const route = { pathname: jupyter }
  let now = 1000
  let account = 'account-a'
  let locked = false
  let beforeSave = () => {}
  const dependencies = {
    react: {
      useRef: (current) => ({ current }),
      useState: () => [undefined, () => {}],
      useEffect: (effect) => effects.push(effect),
    },
    jotai: {
      useAtomValue: () => undefined,
      useSetAtom: () => () => {},
      useStore: () => ({ get: () => runtime }),
    },
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    sonner: { toast: { error: (text) => notices.push(text), success: () => {} } },
    '@tanstack/react-query': {
      useQueryClient: () => ({ fetchQuery: async () => ({ disableWebIDE }) }),
    },
    '@/services/query/job': {},
    '@tanstack/react-router': {
      useNavigate: () => async ({ to }) => {
        route.pathname = to
        events.push('navigate:' + to)
      },
      useRouter: () => ({ state: { location: route } }),
    },
    '@/services/api/agent': {
      apiSaveAgentToolOutput: async (_, _id, { toolCallId, output }) => {
        beforeSave(output)
        events.push('save:' + toolCallId)
        const part = parts.find((candidate) => candidate.toolCallId === toolCallId)
        part.state = 'output-available'
        part.output = output
        return { data: { message, output } }
      },
    },
    '@/utils/store': {},
    './agent-context': agentContext,
    './agent-page-context': pageContext,
    './agent-tool-card': {},
    './agent-tool-status': status,
    './form-capabilities': capabilities,
  }
  const { useAgentActions } = await loadAgentModule('use-agent-actions', {
    ...dependencies,
    './use-agent-job-clone': await loadAgentModule('use-agent-job-clone', {
      ...dependencies,
      './agent-message-content': {},
      '@/components/job/new-job-button': {
        getNewJobLink: () => ({ to: catalog.forms.webIDEJob.route }),
      },
      '@/services/api/vcjob': {
        JobType: { WebIDE: 'webide' },
        apiJobGetDetail: async (jobName) => ({ data: { jobName, jobType: 'webide' } }),
      },
    }),
  }, 'ts', {
    Date: { now: () => now },
    window: { setTimeout: () => 1, clearTimeout: () => {} },
  })
  const actions = useAgentActions({
    identity: 'user',
    open: true,
    pathname: jupyter,
    formRuntime: runtime,
    conversation: { currentID: () => 'conversation', isCurrent: () => true },
    chat: {
      messages: [message],
      liveReply: message.id,
      busy: false,
      lock() {
        if (locked) return
        locked = true
        return () => { locked = false }
      },
      isLocked: () => locked,
      mergeToolMessage: () => {},
      continueForm: (toolCallId) => { continuations.push(toolCallId); return true },
    },
    currentScope: () => ({ userId: 1, account, conversationId: 'conversation' }),
    pageContext: () => undefined,
  })
  return {
    actions, events, notices, continuations,
    navigate: actions.navigateFromTool,
    setBeforeSave: (fn) => { beforeSave = fn },
    switchAccount: () => { account = 'account-b' },
    elapse: (delay) => { now += delay },
    async poll() {
      effects[0]()
      await new Promise((resolve) => setImmediate(resolve))
    },
  }
}

test('disabled WebIDE ends navigation and clones without waiting for an unavailable form', async () => {
  const path = catalog.forms.webIDEJob.route
  for (const mode of ['clone', 'new', 'resume']) {
    const part = navigation(mode, path, true)
    if (mode !== 'new') part.input.cloneJobName = 'vsc-source'
    if (mode === 'resume') {
      part.state = 'output-available'
      part.output = { status: 'accepted', assistanceStatus: 'waiting' }
    }
    const h = await navigationHarness([part], undefined, true)
    if (mode === 'new') await h.navigate('answer', part, path)
    if (mode === 'resume') await h.actions.cloneActions('answer', part).prepare()
    await h.poll()
    assert.deepEqual(h.events, ['save:' + mode])
    assert.deepEqual(h.notices, ['systemConfig.jobCreation.webIDEDisabled'])
    assert.equal(isAgentNavigationUnfinished(part), false)
    if (mode === 'resume') assert.equal(part.output.submission.phase, 'canceled')
    else assert.equal(part.output.status, 'rejected')
  }
  const allowed = navigation('allowed', path, true)
  allowed.input.cloneJobName = 'vsc-source'
  const h = await navigationHarness([allowed])
  await h.poll()
  assert.deepEqual(h.events, ['save:allowed', 'navigate:' + path])
  assert.equal(allowed.output.assistanceStatus, 'waiting')
})

test('pure Jupyter and image-list navigation skips unopened forms and preserves card order', async () => {
  const first = navigation('jupyter', jupyter)
  const second = navigation('images', images)
  const readResult = {
    type: 'tool-list_nodes',
    toolCallId: 'nodes',
    state: 'output-available',
    output: [{ name: 'worker' }],
  }
  const harness = await navigationHarness([readResult, first, second])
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
  const harness = await navigationHarness([part])
  await harness.navigate('answer', part, images)
  assert.deepEqual(harness.events, [`navigate:${images}`, 'save:legacy'])
  assert.deepEqual(harness.notices, [])
})

test('form navigation saves a waiting action immediately without blocking the next readiness check', async () => {
  const part = navigation('assist', jupyter, true)
  const harness = await navigationHarness([part])
  await harness.navigate('answer', part, jupyter)
  assert.deepEqual(harness.events, [`navigate:${jupyter}`, 'save:assist'])
  assert.equal(part.output.assistanceStatus, 'waiting')
  assert.deepEqual(harness.notices, [])
})

test('missing options leave the same action waiting rather than marking its assistance complete', async () => {
  const part = navigation('assist', jupyter, true)
  const harness = await navigationHarness([part], false)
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
    const harness = await navigationHarness([part])
    await harness.navigate('answer', part, path)
    assert.deepEqual(harness.events, [`navigate:${path}`, 'save:build'])
    assert.deepEqual(harness.notices, [])
    assert.equal(part.output.capabilityId, undefined)
    assert.equal(isAgentNavigationUnfinished(part), false)
  }
})

async function pollHarness(status = 'waiting') {
  const first = navigation('first', jupyter, true)
  first.state = 'output-available'
  first.output = { status: 'accepted', path: jupyter, assistanceStatus: status }
  const second = navigation('second', images)
  let ready = false
  const runtime = {
    instanceId: 'form',
    account: 'account-a',
    capability: { id: 'job.jupyter', route: jupyter },
    optionsReady: () => ready,
    optionsStatus: () => (ready ? 'ready' : 'loading'),
  }
  const harness = await navigationHarness([first, second], runtime)
  return { ...harness, first, second, runtime, ready: () => { ready = true } }
}

test('first form resumes with a second unresolved navigation and only unlocks it after apply or skip', async () => {
  const h = await pollHarness()
  h.ready()
  await h.poll()
  assert.deepEqual(h.continuations, ['first'])
  assert.equal(isAgentNavigationBlocked([h.first, h.second], 'second'), true)
  h.first.output.assistanceStatus = 'completed'
  assert.equal(isAgentNavigationBlocked([h.first, h.second], 'second'), false)
})

test('candidate timeout preserves retry and late readiness resumes the original action once', async () => {
  const h = await pollHarness()
  await h.poll()
  h.elapse(9_000)
  await h.poll()
  assert.equal(h.first.output.assistanceStatus, 'options-error')
  assert.deepEqual(h.continuations, [])
  h.ready()
  await h.poll()
  await h.poll()
  assert.deepEqual(h.continuations, ['first'])
})

test('candidate query errors keep a continue entry and do not generate with missing options', async () => {
  const h = await pollHarness()
  h.runtime.optionsStatus = () => 'error'
  await h.poll()
  assert.equal(h.first.output.assistanceStatus, 'options-error')
  assert.deepEqual(h.continuations, [])
  assert.equal(isAgentNavigationBlocked([h.first, h.second], 'second'), true)
  let refetches = 0
  h.runtime.retryOptions = async () => { refetches += 1; h.ready() }
  await h.actions.continueFormAction('answer', h.first)
  assert.equal(refetches, 1)
  await h.poll()
  assert.deepEqual(h.continuations, ['first'])
})

for (const status of ['failed', 'canceled']) {
  test(status + ': no automatic retry loop; original card can be resumed explicitly', async () => {
    const h = await pollHarness(status)
    h.ready()
    await h.poll()
    assert.deepEqual(h.continuations, [])
    await h.actions.continueFormAction('answer', h.first)
    await h.poll()
    assert.deepEqual(h.continuations, ['first'])
  })
}

test('matching route but different form capability cannot start a continuation', async () => {
  const h = await pollHarness()
  h.ready()
  h.runtime.capability.id = 'job.webide'
  await h.poll()
  assert.deepEqual(h.continuations, [])
})

test('form application waits for durable confirmation and leaves all values untouched on 503', async () => {
  let applied = 0
  let confirmations = 0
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
  const part = {
    toolCallId: 'patch', type: 'tool-propose_form_patch', state: 'input-available',
    input: { instanceId: 'instance', capabilityId: 'job.jupyter', schemaVersion: 1 },
  }
  const h = await navigationHarness([part], runtime)
  const apply = () => h.actions.applyFormPatch('answer', part, [])
  h.setBeforeSave(() => { confirmations += 1; throw new Error('503') })
  await assert.rejects(apply(), /503/)
  assert.equal(applied, 0)
  h.setBeforeSave(() => { confirmations += 1 })
  await apply()
  assert.equal(applied, 1)
  h.setBeforeSave(() => { confirmations += 1; h.switchAccount() })
  await assert.rejects(apply(), /formChanged/)
  assert.equal(applied, 1, 'an account switch while saving must not apply an old proposal')
  await assert.rejects(apply(), /formChanged/)
  assert.equal(confirmations, 3, 'an old account proposal must not save another confirmation')
})

test('clone receipt phases order navigation while a consumed or unknown result leaves chat available', () => {
  const clone = navigation('clone', jupyter, true)
  clone.input.cloneJobName = 'jpt-user-261207-example'
  clone.state = 'output-available'
  const second = navigation('second', images)
  for (const phase of ['prepared', 'confirmed', 'submitting', 'submitted', 'failed', 'unknown', 'canceled']) {
    clone.output = { status: 'accepted', assistanceStatus: 'completed', submission: { phase } }
    assert.equal(isAgentNavigationUnfinished(clone), ['prepared', 'confirmed'].includes(phase), phase)
    assert.equal(isAgentNavigationBlocked([clone, second], 'second'), ['prepared', 'confirmed'].includes(phase), phase)
    assert.equal(agentMessageNeedsConfirmation({ parts: [clone] }), false, phase)
  }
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
  const harness = await navigationHarness([part])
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
