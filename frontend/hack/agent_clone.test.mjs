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
import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import * as jsxRuntime from 'react/jsx-runtime'

import { loadAgentModule } from './agent_test_module.mjs'

const cloneDependencies = {
  './agent-context': await loadAgentModule('agent-context'),
  './agent-page-context': await loadAgentModule('agent-page-context'),
  './agent-tool-status': await loadAgentModule('agent-tool-status'),
}

test('manual and automatic clone preparation require a patch proved on the current form', async () => {
  const { useAgentJobClone } = await loadAgentModule('use-agent-job-clone', {
    ...cloneDependencies,
    react: { useRef: (current) => ({ current }), useState: () => [undefined, () => {}] },
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    sonner: { toast: { info: () => {}, error: (message) => assert.fail(message) } },
    '@/components/job/new-job-button': {},
    '@/services/api/vcjob': {},
    './form-capabilities': { agentNavigationFormTarget: () => 'job.single' },
  })
  const path = '/portal/jobs/new/single-job'
  const source = 'sg-clone-source'
  const part = {
    type: 'tool-navigate_to_page',
    toolCallId: 'clone',
    state: 'output-available',
    input: { path, cloneJobName: source, cloneEdit: true },
    output: { status: 'accepted' },
  }
  const patch = {
    type: 'tool-propose_form_patch',
    toolCallId: 'patch',
    state: 'output-available',
    input: { sourceToolCallId: part.toolCallId, instanceId: 'prior' },
    output: { status: 'accepted', application: 'pending' },
  }
  const message = { id: 'answer', parts: [part, patch] }
  const writes = []
  let proved = false
  let prepared = 0
  let retryLoads = 0
  let loadStatus = 'ready'
  const runtime = {
    instanceId: 'current',
    account: 'public',
    capability: { id: 'job.single', route: path, schemaVersion: 1 },
    submission: {
      sourceJob: source,
      loadStatus: () => loadStatus,
      retryLoad: () => retryLoads++,
      prepare: async () => ({ revision: `rev-${++prepared}`, summary: { name: 'clone' } }),
      matches: () => true,
    },
    hasAppliedPatch: (id) => proved && id === 'patch',
  }
  const clone = useAgentJobClone({
    identity: 'user',
    messages: [message],
    scope: () => ({ conversationId: 'test', userId: 1, account: 'public' }),
    pathname: () => path,
    form: () => runtime,
    runAction: (action) => action(),
    clearPending: () => {},
    save: async (_messageId, _part, output) => {
      writes.push(output)
      return output
    },
  })
  const ensureBlocked = async () => {
    assert.equal(
      clone.advance(message, false, () => assert.fail('unexpected application')),
      false
    )
    assert.equal(clone.actions(message.id, part).readiness, 'waiting-edit')
    await assert.rejects(clone.actions(message.id, part).prepare(), /waitingEdit/)
  }
  await ensureBlocked()
  patch.output.application = 'applied'
  await ensureBlocked()
  patch.input.instanceId = runtime.instanceId
  await ensureBlocked()
  assert.equal(prepared, 0)
  loadStatus = 'error'
  await clone.actions(message.id, part).prepare()
  assert.equal(retryLoads, 1)
  assert.equal(prepared, 0)
  loadStatus = 'ready'
  proved = true
  await clone.actions(message.id, part).prepare()
  assert.equal(writes[0].submission.patchToolCallId, 'patch')
  assert.equal(writes[0].submission.instanceId, runtime.instanceId)
  proved = false
  await clone.actions(message.id, part).prepare(true)
  assert.equal(writes[1].submission.keepCurrent, true)
  assert.equal(writes[1].submission.patchToolCallId, undefined)
})

test('a lost confirmation can be recovered only for the same current draft', async () => {
  for (const changesWhileConfirming of [false, true]) {
    let draft
    const { useAgentJobClone } = await loadAgentModule('use-agent-job-clone', {
      ...cloneDependencies,
      react: {
        useRef: (current) => ({ current }),
        useState: () => [
          draft,
          (value) => {
            draft = value
          },
        ],
      },
      'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
      sonner: { toast: { info: () => {} } },
      '@/components/job/new-job-button': {},
      '@/services/api/vcjob': {},
      './form-capabilities': { agentNavigationFormTarget: () => 'job.single' },
    })
    const path = '/portal/jobs/new/single-job'
    const source = 'sg-clone-source'
    const revision = 'prepared-revision'
    const part = {
      type: 'tool-navigate_to_page',
      toolCallId: 'clone',
      state: 'output-available',
      input: { path, cloneJobName: source },
      output: { status: 'accepted' },
    }
    const message = { id: 'answer', parts: [part] }
    let createRequests = 0
    let currentFormMatches = true
    const runtime = {
      instanceId: 'form',
      account: 'public',
      capability: { id: 'job.single', route: path, schemaVersion: 1 },
      submission: {
        sourceJob: source,
        loadStatus: () => 'ready',
        prepare: async () => ({ revision, summary: { name: 'clone' } }),
        matches: () => currentFormMatches,
        submit: async (_, confirm) => {
          const ref = await confirm('verified-digest')
          assert.equal(ref.revision, revision)
          createRequests++
          return { metadata: { name: 'sg-created-job' } }
        },
      },
    }
    const options = {
      identity: 'user',
      messages: [message],
      scope: () => ({ conversationId: 'chat', account: 'public', userId: 1 }),
      pathname: () => path,
      form: () => runtime,
      runAction: (action) => action(),
      clearPending: () => {},
      save: async (_, current, output) => {
        current.output = output
        if (output.submission.phase === 'confirmed') {
          currentFormMatches = !changesWhileConfirming
          throw new Error('confirmation response did not arrive')
        }
        return output
      },
      synchronize: async () => [message],
    }
    await useAgentJobClone(options).actions('answer', part).prepare()
    const submit = useAgentJobClone(options).actions('answer', part).submit()
    if (changesWhileConfirming) await assert.rejects(submit, /formChanged/)
    else await submit
    assert.equal(createRequests, changesWhileConfirming ? 0 : 1)
  }
})

test('all four locales cover clone phases, resource differences and template recovery', async () => {
  const loadLocale = async (name) => {
    const file = new URL('../src/i18n/locales/' + name + '/translation.json', import.meta.url)
    return JSON.parse(await readFile(file, 'utf8'))
  }
  const placeholders = (value) => value.match(/\{\{[^}]+\}\}/g)?.sort() ?? []
  const english = await loadLocale('enUS')
  const keys = Object.keys(english).filter((key) => key.startsWith('craterAgent.clone.'))
  keys.push('templateInfo.loadFailed', 'templateInfo.retry')
  for (const locale of ['zhCN', 'enUS', 'ja', 'ko']) {
    const translation = await loadLocale(locale)
    for (const key of keys) {
      assert.ok(translation[key]?.trim(), locale + ': ' + key)
      assert.deepEqual(placeholders(translation[key]), placeholders(english[key]), locale + ': ' + key)
    }
  }
})

test('an unknown clone can suspend verification without reopening its submit controls', async () => {
  let ended = false
  const buttons = new Map()
  const { AgentCloneCard } = await loadAgentModule('agent-clone-card', {
    'lucide-react': {},
    react: { useState: () => [ended, (value) => { ended = value }] },
    'react/jsx-runtime': jsxRuntime,
    'react-i18next': { useTranslation: () => ({
      t: (key, params) => params?.jobName ? key + ' ' + params.jobName : key,
    }) },
    '@/components/badge/resource-badges': {},
    '@/components/ui/button': { Button: ({ children, onClick }) => {
      buttons.set(children, onClick)
      return React.createElement('button', {}, children)
    } },
    './agent-action-card': {
      ConfirmationToolCard: ({ children }) => children,
      ToolActions: () => assert.fail('unknown submissions cannot be confirmed again'),
    },
    './agent-tool-status': cloneDependencies['./agent-tool-status'],
  }, 'tsx')
  const reserved = 'sg-user-261207-clone'
  const props = {
    source: 'sg-user-261207-original',
    output: { submission: { phase: 'unknown', jobName: reserved } },
    actions: { readiness: 'open', reconcile: () => {} },
    status: 'unavailable',
  }
  const render = () => {
    buttons.clear()
    return renderToStaticMarkup(React.createElement(AgentCloneCard, props))
  }
  assert.ok(render().includes(reserved))
  assert.ok(buttons.has('craterAgent.clone.reconcile'))
  buttons.get('craterAgent.clone.endTracking')()
  assert.ok(render().includes(reserved))
  assert.equal(buttons.has('craterAgent.clone.reconcile'), false)
  buttons.get('craterAgent.clone.resumeTracking')()
  render()
  assert.ok(buttons.has('craterAgent.clone.reconcile'))
})
