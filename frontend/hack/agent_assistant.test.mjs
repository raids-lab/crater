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
import i18next from 'i18next'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'

const source = await readFile(
  new URL('../src/components/agent/agent-response-progress.ts', import.meta.url),
  'utf8'
)
const { outputText } = ts.transpileModule(source, {
  compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
})
const {
  getAgentResponseProgress: progress,
  getSavedAgentProgress,
  getWaitingPlatformModelMessage,
} = await import(`data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`)
const statusSource = await readFile(
  new URL('../src/components/agent/agent-tool-status.ts', import.meta.url),
  'utf8'
)
const { outputText: statusOutput } = ts.transpileModule(statusSource, {
  compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
})
const { resolveAvailableToolStatus, resolveToolStatus, resolveToolGroupStatus } = await import(
  `data:text/javascript;base64,${Buffer.from(statusOutput).toString('base64')}`
)
const valueSource = await readFile(
  new URL('../src/components/agent/form-patch-values.ts', import.meta.url),
  'utf8'
)
const { outputText: valuesOutput } = ts.transpileModule(valueSource, {
  compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
})
const {
  matchesValueType,
  formatAgentFormPatchPreview,
  projectAgentFormValue,
  preservePrivateAgentMounts,
} = await import(`data:text/javascript;base64,${Buffer.from(valuesOutput).toString('base64')}`)

async function loadAgentModule(filename, dependencies) {
  const source = await readFile(
    new URL(`../src/components/agent/${filename}.ts`, import.meta.url),
    'utf8'
  )
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
  })
  const exports = {}
  runInNewContext(outputText, {
    exports,
    require: (name) => {
      assert.ok(Object.prototype.hasOwnProperty.call(dependencies, name), name)
      return dependencies[name]
    },
  })
  return exports
}

test('form snapshots expose only mount descriptors and proposals keep hidden mounts', () => {
  const workspace = { type: 1, subPath: 'user/project', mountPath: '/workspace' }
  const privateMount = { type: 1, subPath: 'user/.ssh', mountPath: '/home/tester/.ssh' }
  const mounts = [{ ...workspace, unknownImportedField: 'discarded' }, privateMount]
  assert.deepEqual(projectAgentFormValue('volume-mount-array', mounts), [workspace])
  assert.equal(projectAgentFormValue('volume-mount-array', [privateMount]), undefined)
  assert.deepEqual(projectAgentFormValue('volume-mount-array', []), [])
  const replacement = { ...workspace, subPath: 'user/other' }
  assert.deepEqual(
    preservePrivateAgentMounts(mounts, [
      replacement,
      { ...replacement, mountPath: privateMount.mountPath },
    ]),
    [replacement, privateMount]
  )
})

test('form feedback maps validation and submit state without publishing raw errors', async () => {
  const { getAgentFieldErrorCode, getAgentSubmissionFeedback } = await loadAgentModule(
    'agent-form-feedback',
    {
      '@/services/error_code': { ERROR_JOB_ADMISSION_FAILED: 40905, ERROR_USER_BANNED: 40303 },
      '@/hooks/use-job-create-billing-block': { isJobCreateBillingBlocked: () => false },
    }
  )
  assert.equal(getAgentFieldErrorCode('tensorboardLogDir', { type: 'custom' }), 'absolute_path')
  assert.equal(getAgentFieldErrorCode('nodeSelector.nodes', { type: 'custom' }), 'node_required')
  assert.equal(
    getAgentFieldErrorCode('volumeMounts', [
      { mountPath: { type: 'too_small', message: 'hidden value' } },
    ]),
    'below_minimum'
  )
  assert.equal(getAgentFieldErrorCode('jobName', undefined), undefined)
  assert.equal(getAgentSubmissionFeedback({ status: 'idle' }), undefined)
  assert.equal(getAgentSubmissionFeedback({ status: 'pending' }).status, 'pending')
  assert.equal(getAgentSubmissionFeedback({ status: 'success' }).status, 'succeeded')
  assert.deepEqual(
    JSON.parse(
      JSON.stringify(
        getAgentSubmissionFeedback({
          status: 'error',
          error: { data: { code: 40905, msg: 'hidden value' }, stack: 'hidden stack' },
        })
      )
    ),
    { status: 'failed', code: 'admission_failed', backendCode: 40905 }
  )
})

test('a job response attaches only the backend identifier to its originating chat and account', async () => {
  const atoms = Object.fromEntries(
    ['atomAgentConversationScope', 'atomAgentCreatedJob', 'atomUserContext', 'atomUserInfo'].map(
      (name) => [name, Symbol(name)]
    )
  )
  const origin = { userId: 7, account: 'dev', conversationId: 'conversation-A' }
  const state = new Map([
    [atoms.atomAgentConversationScope, origin],
    [atoms.atomUserContext, { queue: 'dev' }],
    [atoms.atomUserInfo, { id: 7 }],
  ])
  const { useAgentJobSubmission, createdAgentJob } = await loadAgentModule(
    'use-agent-job-submission',
    {
      jotai: { useStore: () => state },
      react: { useRef: (current) => ({ current }) },
      '@/utils/store': atoms,
      '@tanstack/react-query': { useQueryClient: () => ({ invalidateQueries: async () => {} }) },
      sonner: { toast: { success: () => {} } },
      '@/utils/toast': { showErrorToast: () => {} },
    }
  )
  const { callbacks: tracker } = useAgentJobSubmission({ afterCreate: () => {} })
  const values = { jobName: 'display-only' }
  const captured = tracker.onMutate({ values })
  assert.ok(captured.submittedAt > 0)
  assert.equal(tracker.onMutate({ values, confirmation: () => {} }), undefined)
  assert.equal(createdAgentJob(captured, { name: 'display-only' }), undefined)
  state.set(atoms.atomAgentConversationScope, { ...origin, conversationId: 'conversation-B' })
  const response = {
    data: { metadata: { name: 'sg-server-generated-17' }, spec: { command: 'hidden' } },
  }
  await tracker.onSuccess(response, { values }, captured)
  assert.deepEqual(JSON.parse(JSON.stringify(state.get(atoms.atomAgentCreatedJob))), {
    ...origin,
    submittedAt: captured.submittedAt,
    kind: 'job',
    jobName: 'sg-server-generated-17',
  })
  state.delete(atoms.atomAgentCreatedJob)
  state.set(atoms.atomUserContext, { queue: 'other' })
  await tracker.onSuccess(response, { values }, captured)
  assert.equal(state.has(atoms.atomAgentCreatedJob), false)
})

test('form patch previews render every environment variable and preserve long values', () => {
  assert.equal(
    formatAgentFormPatchPreview([
      { name: 'OMP_NUM_THREADS', value: '4' },
      { name: 'PYTHONUNBUFFERED', value: '1' },
      { name: 'NCCL_DEBUG_SUBSYS', value: 'INIT\nNET' },
    ]),
    'OMP_NUM_THREADS=4\nPYTHONUNBUFFERED=1\nNCCL_DEBUG_SUBSYS="INIT\\nNET"'
  )
  const command = `cd /workspace/${'experiment-'.repeat(30)}\npython train.py`
  assert.equal(formatAgentFormPatchPreview(command), command)
  assert.deepEqual(JSON.parse(formatAgentFormPatchPreview([{ mountPath: '/workspace' }])), [
    { mountPath: '/workspace' },
  ])
})
test('frontend and Agent accept the same field value examples', async () => {
  const fixtures = JSON.parse(
    await readFile(
      new URL('../../crater-agent/src/form-patch-values.test.json', import.meta.url),
      'utf8'
    )
  )
  for (const fixture of fixtures)
    assert.equal(
      matchesValueType(fixture.value, fixture.type),
      fixture.valid,
      JSON.stringify(fixture)
    )
})

test('GPU proposals clear inherited RDMA and vGPU after durable consent', async () => {
  const source = await readFile(
    new URL('../src/components/agent/use-agent-form-capability.ts', import.meta.url),
    'utf8'
  )
  const ast = ts.createSourceFile('capability.ts', source, ts.ScriptTarget.Latest, true)
  let register
  function visit(node) {
    if (ts.isCallExpression(node) && node.expression.getText(ast) === 'useEffect')
      register = node.arguments[0]
    ts.forEachChild(node, visit)
  }
  visit(ast)
  assert.ok(register)
  const gpu = 'task.resource.gpu.model'
  const network = 'task.resource.network.enabled'
  const defaults = {
    [network]: true,
    'task.resource.network.model': 'default-network',
    'task.resource.vgpu.enabled': true,
    'task.resource.vgpu.models': [{ label: 'old-vgpu', value: 2 }],
  }
  const values = { ...defaults, [gpu]: 'old' }
  let subscription
  let runtime
  const compiled = ts.transpileModule(`const register = ${register.getText(ast)}; register();`, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  runInNewContext(compiled.outputText, {
    fields: [
      { path: gpu, label: 'GPU', valueType: 'string' },
      { path: network, label: 'RDMA', valueType: 'boolean' },
    ],
    capability: { id: 'job.jupyter' },
    account: 'dev',
    pathname: '/portal/jobs/new/jupyter-job',
    crypto: { randomUUID: () => 'instance' },
    t: (key) => key,
    form: {
      getValues: (path) =>
        Array.isArray(path) ? path.map((field) => values[field]) : values[path],
      subscribe: ({ callback }) => {
        subscription = callback
        return () => {}
      },
      setValue: (path, value) => {
        values[path] = value
      },
      trigger: async () => true,
    },
    setRuntime: (value) => {
      runtime = value
    },
    resourcesRef: { current: [{ name: 'new', label: 'New GPU', amountSingleMax: 1 }] },
    imagesRef: { current: [] },
    resourceErrorRef: { current: false },
    imageErrorRef: { current: false },
    adapterRef: { current: undefined },
    submissionSource: 'sg-source',
    submissionLoadId: 'load',
    submitAdapterRef: { current: { loadId: 'load', isReady: () => true } },
    bindAgentFormSubmission: () => ({ invalidate: () => {} }),
    changeRevision: () => {},
    gpuDependentDefaults: {
      'network.enabled': false,
      'network.model': '',
      'vgpu.enabled': false,
      'vgpu.models': [],
    },
    matchesValueType,
    resolveUniqueOption: (options, value) => options.find((option) => option.value === value),
  })
  const patches = [
    { path: gpu, value: 'new', reason: 'Requested' },
    { path: network, value: true, reason: 'Requested' },
  ]
  assert.equal(runtime.preview(patches)[0], 'craterAgent.gpuDependenciesReset')
  const before = JSON.stringify(values)
  await assert.rejects(
    runtime.apply(patches, async () => {
      throw new Error('503 confirmation unavailable')
    }),
    /503/
  )
  assert.equal(JSON.stringify(values), before)
  let confirm
  const waiting = runtime.apply(
    patches,
    () =>
      new Promise((resolve) => {
        confirm = resolve
      }),
    'patch-id'
  )
  assert.equal(JSON.stringify(values), before, 'pending confirmation must not mutate values')
  confirm()
  await waiting
  assert.equal(values[gpu], 'new')
  assert.equal(values[network], true, 'an explicit dependent field takes precedence')
  assert.equal(values['task.resource.network.model'], '')
  assert.equal(values['task.resource.vgpu.enabled'], false)
  assert.deepEqual(JSON.parse(JSON.stringify(values['task.resource.vgpu.models'])), [])
  assert.equal(runtime.hasAppliedPatch('patch-id'), true)
  values[gpu] = 'another'
  subscription()
  values[gpu] = 'new'
  assert.equal(
    runtime.hasAppliedPatch('patch-id'),
    false,
    'editing a proven value invalidates its application'
  )
  assert.equal(runtime.preview(patches).length, 0)
})

test('default and explicit Jupyter image queries share the same cache key', async () => {
  const source = await readFile(new URL('../src/services/query/image.ts', import.meta.url), 'utf8')
  const ast = ts.createSourceFile('image.ts', source, ts.ScriptTarget.Latest, true)
  let initializer
  function visit(node) {
    if (ts.isVariableDeclaration(node) && node.name.getText(ast) === 'queryBaseImages')
      initializer = node.initializer
    ts.forEachChild(node, visit)
  }
  visit(ast)
  assert.ok(initializer)
  const { outputText } = ts.transpileModule(`const query = ${initializer.getText(ast)}; query;`, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  const requested = []
  const query = runInNewContext(outputText, {
    JobType: { Jupyter: 'jupyter' },
    queryOptions: (options) => options,
    apiJTaskImageList: (type) => requested.push(type),
  })
  const implicit = query()
  const explicit = query('jupyter')
  assert.equal(JSON.stringify(implicit.queryKey), JSON.stringify(explicit.queryKey))
  implicit.queryFn()
  explicit.queryFn()
  assert.deepEqual(requested, ['jupyter', 'jupyter'])
})
const auditSource = await readFile(
  new URL('../src/components/agent/llm-config-audit.ts', import.meta.url),
  'utf8'
)
const { outputText: auditOutput } = ts.transpileModule(auditSource, {
  compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
})
const { getLLMConfigAuditRows } = await import(
  `data:text/javascript;base64,${Buffer.from(auditOutput).toString('base64')}`
)
const welcomeSource = await readFile(
  new URL('../src/components/agent/agent-welcome.tsx', import.meta.url),
  'utf8'
)

test('welcome renders only the scenario descriptions and prompts returned for the active scope', () => {
  assert.match(
    welcomeSource,
    /apiGetAgentCapabilities\(identity, locale, discoveryContext, pageRoute\)/
  )
  assert.match(welcomeSource, /identity,\s+accountKey,\s+locale/s)
  assert.match(welcomeSource, /capabilities\.slice\(0, 4\)/)
  assert.match(welcomeSource, /capabilities\.map/)
  assert.match(welcomeSource, /capability\.description/)
  assert.match(welcomeSource, /onSelectExample\(capability\.example\)/)
  assert.doesNotMatch(welcomeSource, /<details open|overflow-y-auto|agentWelcomeExampleIDs/)
})

const user = { id: 'user-1', role: 'user', parts: [{ type: 'text', text: 'List my jobs' }] }
const answer = (parts) => ({ id: 'assistant-1', role: 'assistant', parts })
const text = (state = 'done') => ({ type: 'text', text: 'Answer', state })
const tool = (state, output) => ({ type: 'tool-list_jobs', toolCallId: 'call-1', state, output })

test('submission and empty streams have progress before any assistant text exists', () => {
  assert.equal(progress([user], 'submitted').phase, 'waiting')
  assert.equal(progress([user], 'submitted').messageID, undefined)
  assert.equal(progress([user], 'streaming').phase, 'processing')
  assert.equal(progress([user, answer([])], 'streaming').messageID, 'assistant-1')
})

test('reasoning-only streams show processing without disclosing model reasoning', () => {
  const result = progress(
    [user, answer([{ type: 'reasoning', text: 'private-model-reasoning' }])],
    'streaming'
  )
  assert.equal(result.phase, 'processing')
  assert.equal(JSON.stringify(result).includes('private-model-reasoning'), false)
})

test('approved reasoning signals drive the thinking phase only while streaming', () => {
  const reasoning = {
    type: 'reasoning',
    text: '',
    state: 'streaming',
    providerMetadata: { crater: { reasoningDisplay: true } },
  }
  assert.equal(progress([user, answer([reasoning])], 'streaming').phase, 'thinking')
  assert.equal(progress([user, answer([reasoning])], 'ready', 'stopped').phase, 'stopped')
  assert.equal(
    progress([user, answer([{ ...reasoning, state: 'done' }])], 'streaming').phase,
    'processing'
  )
})

test('streaming text and automatic tools select the actual active phase', () => {
  assert.equal(progress([user, answer([text('streaming')])], 'streaming').phase, 'responding')
  for (const state of ['input-streaming', 'input-available']) {
    assert.equal(progress([user, answer([text(), tool(state)])], 'streaming').phase, 'tools')
  }
  assert.equal(
    progress([user, answer([text(), tool('output-available', {})])], 'streaming').phase,
    'processing'
  )
})

test('completed generation does not expose tool counters or evidence in progress', () => {
  const result = progress(
    [
      user,
      answer([
        tool('output-available', { status: 'success' }),
        tool('output-error'),
        tool('output-available', { status: 'partial-error' }),
        tool('output-available', { status: 'error' }),
      ]),
    ],
    'ready',
    'complete'
  )
  assert.equal(result.phase, 'complete')
  assert.deepEqual(Object.keys(result).sort(), ['messageID', 'phase'])
})

test('single and grouped tool cards surface partial evidence, including reuse', () => {
  const result = (output) => resolveToolStatus('output-available', output)
  assert.equal(result({ executionStatus: 'executed', dataAvailability: 'partial' }), 'partial')
  assert.equal(result({ executionStatus: 'reused', dataAvailability: 'partial' }), 'partial')
  assert.equal(result({ executionStatus: 'reused', dataAvailability: 'complete' }), 'success')
  assert.equal(
    result({ executionStatus: 'executed', dataAvailability: 'unavailable' }),
    'unavailable'
  )
  assert.equal(result({ executionStatus: 'failed', dataAvailability: 'unavailable' }), 'error')
  assert.equal(result({ status: 'partial-error', succeeded: 1 }), 'partial')
  assert.equal(result({ status: 'partial-error', succeeded: 0 }), 'error')
  assert.equal(result({ items: [] }), 'success')
  assert.equal(resolveToolGroupStatus(['success', 'partial']), 'partial')
  assert.equal(resolveToolGroupStatus(['error', 'success']), 'partial')
  assert.equal(resolveToolGroupStatus(['waiting', 'partial']), 'waiting')
  assert.equal(resolveToolGroupStatus(['success', 'unavailable']), 'partial')
  assert.equal(resolveToolGroupStatus(['skipped', 'unavailable']), 'unavailable')
  assert.equal(resolveToolGroupStatus(['error', 'skipped']), 'error')
})

test('Portal and administrator audit classify the same saved tool evidence', async () => {
  const fixtures = JSON.parse(
    await readFile(
      new URL(
        '../../backend/internal/service/testdata/agent_audit_tool_results.json',
        import.meta.url
      ),
      'utf8'
    )
  )
  for (const { name, output, status } of fixtures) {
    assert.equal(resolveAvailableToolStatus(output), status, name)
  }
})

test('interactive tools await confirmation and rejected actions are not query errors', () => {
  for (const type of [
    'tool-navigate_to_page',
    'tool-navigate_to_job_detail',
    'tool-propose_form_patch',
  ]) {
    const pending = { ...tool('input-available'), type }
    assert.equal(progress([user, answer([pending])], 'ready', 'complete').phase, 'confirmation')
    const rejected = { ...pending, state: 'output-available', output: { status: 'rejected' } }
    const result = progress([user, answer([rejected])], 'ready', 'complete')
    assert.equal(result.phase, 'complete')
  }
})

test('stop and failure terminate progress even with unfinished tool calls', () => {
  for (const parts of [[], [text('streaming'), tool('input-available')]]) {
    for (const outcome of ['stopped', 'failed']) {
      assert.equal(progress([user, answer(parts)], 'ready', outcome).phase, outcome)
    }
  }
  assert.equal(progress([user], 'error').phase, 'failed')
  assert.equal(progress([user], 'ready', 'failed').phase, 'failed')
})

test('restored histories and new turns do not inherit stale progress', () => {
  const old = answer([text(), tool('output-available', {})])
  assert.equal(progress([user, old], 'ready'), undefined)
  assert.equal(progress([], 'ready'), undefined)
  const result = progress([user, old, { ...user, id: 'user-2' }], 'streaming')
  assert.equal(result.messageID, undefined)
  assert.equal(progress([user, old], 'submitted', 'complete').phase, 'waiting')
  assert.equal(progress([user, old], 'submitted', 'complete').messageID, undefined)
  assert.deepEqual(getSavedAgentProgress({ ...user, run: { id: 'active', status: 'running' } }), {
    phase: 'processing',
    messageID: user.id,
  })
  assert.deepEqual(
    getSavedAgentProgress({
      ...user,
      run: { id: 'limited', status: 'failed', error: 'Model is busy' },
    }),
    { phase: 'failed', messageID: user.id, detail: 'Model is busy' }
  )
})

test('only a waiting platform model qualifies for a personal model reminder', () => {
  const pending = answer([])
  const running = { phase: 'processing', messageID: pending.id }
  const platform = { ...pending, metadata: { modelSource: 'platform' } }
  const personal = { ...pending, metadata: { modelSource: 'personal' } }
  assert.equal(getWaitingPlatformModelMessage([platform], running), pending.id)
  assert.equal(getWaitingPlatformModelMessage([personal], running), undefined)
  assert.equal(getWaitingPlatformModelMessage([pending], running), undefined)
  assert.equal(
    getWaitingPlatformModelMessage([platform], { ...running, phase: 'tools' }),
    undefined
  )
  assert.equal(
    getWaitingPlatformModelMessage([platform], { ...running, phase: 'responding' }),
    undefined
  )
})

test('restoring a failed reply keeps its reason with that reply after resending', () => {
  const failed = {
    ...answer([tool('output-error')]),
    run: { id: 'first-run', status: 'failed', error: 'Query failed. Please retry.' },
  }
  const retryUser = { ...user, id: 'user-2' }
  const retry = {
    ...answer([text()]),
    id: 'assistant-2',
    run: { id: 'second-run', status: 'completed' },
  }
  const history = JSON.parse(JSON.stringify([user, failed, retryUser, retry]))
  assert.deepEqual(getSavedAgentProgress(history[1]), {
    phase: 'failed',
    messageID: failed.id,
    detail: 'Query failed. Please retry.',
  })
  assert.equal(getSavedAgentProgress(history[3]), undefined)
  assert.equal(getSavedAgentProgress(answer([text()])), undefined)
  assert.deepEqual(getSavedAgentProgress({ ...retry, run: { status: 'canceled' } }), {
    phase: 'stopped',
    messageID: retry.id,
  })
  assert.deepEqual(progress(history, 'ready', 'complete'), {
    phase: 'complete',
    messageID: retry.id,
  })
})

test('continuation waits for fresh content rather than treating old text as streaming', () => {
  assert.equal(progress([user, answer([text()])], 'streaming', 'complete').phase, 'processing')
})

for (const language of ['zhCN', 'enUS', 'ja', 'ko']) {
  const translation = JSON.parse(
    await readFile(
      new URL(`../src/i18n/locales/${language}/translation.json`, import.meta.url),
      'utf8'
    )
  )
  const instance = i18next.createInstance()
  await instance.init({
    lng: language,
    resources: { [language]: { translation } },
    keySeparator: false,
    interpolation: { escapeValue: false },
  })
  test(`${language}: Agent controls and progress states are translated`, () => {
    const keys = [
      'craterAgent.welcome',
      'craterAgent.close',
      'craterAgent.intro.examples',
      'craterAgent.intro.moreCapabilities',
      'craterAgent.intro.summary',
      'craterAgent.toolGroup',
      'craterAgent.approval.new',
      'craterAgent.approval.edit',
      'craterAgent.approval.confirmCancel',
      'craterAgent.toolStatus.partial',
      'craterAgent.toolStatus.unavailable',
      'craterAgent.fieldGuide.perPod',
      'craterAgent.fieldGuide.environment',
      'craterAgent.fieldGuide.mounts',
      'craterAgent.fieldGuide.workingDir',
      ...[
        'waiting',
        'processing',
        'tools',
        'responding',
        'confirmation',
        'complete',
        'stopped',
        'failed',
      ].map((key) => `craterAgent.progress.phase.${key}`),
    ]
    for (const key of keys) {
      assert.ok(instance.exists(key), key)
      const value = instance.t(key, { count: 1, total: 2, finished: 1 })
      assert.notEqual(value, key)
      assert.equal(value.includes('{{'), false, key)
    }
  })
  test(`${language}: LLM audit details render only allowlisted metadata`, () => {
    const t = instance.t.bind(instance)
    const rows = getLLMConfigAuditRows(
      {
        scope: 'personal',
        userId: 7,
        keySubmitted: true,
        apiKey: 'audit-secret-sentinel',
        encryptedAPIKey: 'encrypted-sentinel',
        baseUrl: 'https://audit-secret-sentinel.example',
        modelName: 'secret-model',
        error: 'provider-echoed-audit-secret-sentinel',
      },
      t
    )
    assert.deepEqual(
      rows.map((row) => row.key),
      ['scope', 'userId', 'keySubmitted']
    )
    assert.equal(rows[2].value, t('operationLog.details.llm.keySubmitted.yes'))
    for (const secret of ['audit-secret-sentinel', 'encrypted-sentinel', 'secret-model']) {
      assert.equal(JSON.stringify(rows).includes(secret), false)
    }
    assert.equal(getLLMConfigAuditRows({ scope: 'platform' }, t).length, 1)
    assert.equal(
      getLLMConfigAuditRows({ scope: 'personal', keySubmitted: false }, t).at(-1).value,
      t('operationLog.details.llm.keySubmitted.no')
    )
    const malformed = getLLMConfigAuditRows(
      {
        scope: 'audit-secret-sentinel',
        userId: 'audit-secret-sentinel',
        keySubmitted: 'audit-secret-sentinel',
      },
      t
    )
    assert.equal(malformed.length, 1)
    assert.equal(malformed[0].value, t('operationLog.details.na'))
    for (const key of [
      'operationLog.type.UpdateLLMConfig',
      'operationLog.type.ResetLLMConfig',
      'operationLog.details.llm.scope',
      'operationLog.details.llm.scope.personal',
      'operationLog.details.llm.scope.platform',
      'operationLog.details.llm.userId',
      'operationLog.details.llm.keySubmitted',
      'operationLog.details.llm.keySubmitted.yes',
      'operationLog.details.llm.keySubmitted.no',
      'operationLog.details.llm.noSecrets',
    ])
      assert.ok(instance.exists(key), key)
  })
}

test('manual and automatic clone preparation require a patch proved on the current form', async () => {
  const { readAgentSubmission } = await import(
    `data:text/javascript;base64,${Buffer.from(statusOutput).toString('base64')}`
  )
  const { useAgentJobClone } = await loadAgentModule('use-agent-job-clone', {
    react: { useRef: (current) => ({ current }), useState: () => [undefined, () => {}] },
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    sonner: { toast: { info: () => {}, error: (message) => assert.fail(message) } },
    '@/components/job/new-job-button': {},
    '@/services/api/vcjob': {},
    './agent-tool-status': { readAgentSubmission },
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
  const { readAgentSubmission } = await import(
    `data:text/javascript;base64,${Buffer.from(statusOutput).toString('base64')}`
  )
  for (const changesWhileConfirming of [false, true]) {
    let draft
    const { useAgentJobClone } = await loadAgentModule('use-agent-job-clone', {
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
      './agent-tool-status': { readAgentSubmission },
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

test('clone summaries compare effective resources and keep sensitive values local', async () => {
  const convertToResourceList = (res) => ({ cpu: String(res.cpu), memory: `${res.memory}Gi` })
  const { agentJobSummary } = await loadAgentModule('agent-form-submission', {
    '@/utils/form': {
      convertToResourceList,
      convertToTaskRequest: (task) => ({
        name: task.taskName,
        replicas: task.replicas,
        resource: convertToResourceList(task.resource),
      }),
      aggregateResourceLists: (tasks) => {
        assert.deepEqual(
          Array.from(tasks, (task) => task.replicas),
          [1, 2]
        )
        return { cpu: '10', memory: '20Gi' }
      },
      buildNodeSelectors: () => [],
    },
  })
  const task = {
    replicas: 1,
    taskName: 'master',
    image: { imageLink: 'registry.invalid/example' },
    resource: {
      cpu: 6,
      memory: 12,
      gpu: { count: 0 },
      network: { enabled: false },
      vgpu: { enabled: false },
    },
    command: 'unchanged-private-command',
    ports: [],
  }
  const source = {
    jobName: 'source',
    ps: task,
    worker: {
      ...task,
      taskName: 'worker',
      replicas: 4,
      resource: { ...task.resource, cpu: 4, memory: 8 },
    },
    envs: [{ name: 'TOKEN', value: 'private-value' }],
  }
  const current = structuredClone(source)
  current.worker.replicas = 2
  current.worker.resource.cpu = 2
  current.worker.resource.memory = 4
  current.ps.resource.network.model = ''
  current.ps.resource.vgpu.models = []
  current.worker.command = 'changed-private-command'
  const summary = agentJobSummary(current, source)
  assert.deepEqual(Array.from(summary.tasks[0].changes), [])
  assert.deepEqual(Array.from(summary.tasks[1].changes), ['replicas', 'cpu', 'memory', 'command'])
  assert.equal(summary.totals.cpu, '10')
  assert.equal(summary.totals.memory, '20Gi')
  assert.doesNotMatch(JSON.stringify(summary), /private-command|private-value/)
})
