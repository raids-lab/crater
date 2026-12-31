import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import test from 'node:test'
import { zodResolver } from '@hookform/resolvers/zod'
import { createFormControl } from 'react-hook-form'
import ts from 'typescript'
import { z } from 'zod'

import { loadAgentModule } from './agent_test_module.mjs'

const require = createRequire(import.meta.url)
function loadFormModule(path, imports = {}) {
  const source = readFileSync(new URL(`../src/${path}.ts`, import.meta.url), 'utf8')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  })
  const exports = {}
  new Function('exports', 'require', outputText)(exports, (name) => imports[name] ?? require(name))
  return exports
}

const formUtils = loadFormModule('utils/form', {
  './resource-request': loadFormModule('utils/resource-request'),
})
const { agentJobSummary, bindAgentFormSubmission } = loadFormModule(
  'components/agent/agent-form-submission',
  { '@/utils/form': formUtils }
)

function createFormFixture() {
  const values = {
    jobName: 'test-clone',
    task: {
      taskName: 'worker',
      replicas: 1,
      resource: {
        cpu: 2,
        memory: 4,
        gpu: { count: 0, model: 'nvidia.com/v100' },
        network: { enabled: false },
        vgpu: { enabled: false },
      },
      image: { imageLink: 'registry.example.test/ubuntu:22' },
      command: 'secret-command-value',
    },
    envs: [{ name: 'API_TOKEN', value: 'sensitive' }],
    volumeMounts: [{ mountPath: '/workspace/project' }],
  }
  const sourceJob = 'sg-user-261207-first'
  const calls = []
  const source = structuredClone(values)
  const adapter = {
    sourceJob,
    loadId: 'original-load',
    status: 'ready',
    isReady: () => true,
    baseline: () => source,
    submit: async (data, confirm) => {
      const proof = await confirm('digest-of-request-body')
      calls.push({ data, proof })
      return { data: { metadata: { name: 'sg-user-261207-clone' } } }
    },
  }
  const form = {
    getValues: () => values,
    handleSubmit: (fn) => async () => fn(structuredClone(values)),
  }
  return {
    runtime: bindAgentFormSubmission(form, sourceJob, adapter.loadId, () => adapter),
    values,
    calls,
    adapter,
  }
}

const staleError = () => new Error('form changed')

test('forwarding restrictions apply before manual submit, clone preview and confirmation', async () => {
  let disableCustomIngress = true
  const { useJobFormResolver } = await loadAgentModule('../job/job-submit-button', {
    '@hookform/resolvers/zod': { zodResolver },
    '@tanstack/react-query': {
      useQueryClient: () => ({ fetchQuery: async () => ({ disableCustomIngress }) }),
    },
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    'react/jsx-runtime': {},
    'react-hook-form': {},
    'lucide-react': {},
    '@/components/ui/button': {},
    '@/components/button/loadable-button': {},
    '@/services/query/job': {},
  }, 'tsx')
  const { values, adapter, calls } = createFormFixture()
  values.forwards = [{ name: 'http', port: 8080 }]
  const form = createFormControl({
    defaultValues: values,
    resolver: useJobFormResolver(z.object({ forwards: formUtils.forwardsSchema }).passthrough()),
  })
  const clone = bindAgentFormSubmission(form, adapter.sourceJob, adapter.loadId, () => adapter)
  await form.handleSubmit(() => assert.fail('manual submission'))()
  assert.equal(await clone.prepare(), undefined)
  disableCustomIngress = false
  const plan = await clone.prepare()
  disableCustomIngress = true
  await clone.submit(plan.revision, () => assert.fail('unexpected confirmation'), staleError)
  assert.equal(calls.length, 0)
  form.reset({ ...values, forwards: [] })
  assert.ok(await clone.prepare())
})

test('clone confirmation uses validated values once, with a credential-free local preview', async () => {
  const { runtime, values, calls } = createFormFixture()
  const prepared = await runtime.prepare()
  assert.equal(prepared.summary.tasks[0].changes.includes('command'), false)
  assert.deepEqual(prepared.summary.totals, { cpu: '2', memory: '4Gi' })
  assert.doesNotMatch(JSON.stringify(prepared.summary), /secret-command-value|API_TOKEN|sensitive/)
  const confirm = async (digest) => {
    assert.equal(digest, 'digest-of-request-body')
    return { revision: prepared.revision }
  }
  assert.equal(
    (await runtime.submit(prepared.revision, confirm, staleError)).metadata.name,
    'sg-user-261207-clone'
  )
  assert.deepEqual(calls[0].data, values)
  assert.equal(await runtime.submit(prepared.revision, confirm, staleError), undefined)
  assert.equal(calls.length, 1)
})

test('a form edit before confirmation or during the durable claim cannot submit old values', async () => {
  const { runtime, values, calls } = createFormFixture()
  const original = await runtime.prepare()
  values.task.resource.gpu.count = 2
  runtime.invalidate()
  assert.equal(
    await runtime.submit(
      original.revision,
      async () => assert.fail('stale confirmation'),
      staleError
    ),
    undefined
  )
  const updated = await runtime.prepare()
  assert.equal(updated.summary.tasks[0].resources['nvidia.com/v100'], '2')
  await assert.rejects(
    runtime.submit(
      updated.revision,
      async () => {
        values.jobName = 'changed-while-confirming'
        return { revision: updated.revision }
      },
      staleError
    ),
    /form changed/
  )
  assert.equal(calls.length, 0)
})

test('reloading the same source invalidates the preparation even with identical values', async () => {
  const { runtime, adapter } = createFormFixture()
  const prepared = await runtime.prepare()
  adapter.loadId = 'new-load'
  assert.equal(runtime.matches(prepared.revision), false)
  assert.equal(await runtime.prepare(), undefined)
  assert.equal(
    await runtime.submit(prepared.revision, () => assert.fail('stale receipt'), staleError),
    undefined
  )
})

test('DDP summaries use effective requests per role and keep sensitive values local', () => {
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
  assert.deepEqual(
    summary.tasks.map(({ name, replicas }) => ({ name, replicas })),
    [
      { name: 'master', replicas: 1 },
      { name: 'worker', replicas: 2 },
    ]
  )
  assert.deepEqual(summary.tasks[0].changes, [])
  assert.deepEqual(summary.tasks[1].changes, ['replicas', 'cpu', 'memory', 'command'])
  assert.deepEqual(summary.totals, { cpu: '10', memory: '20Gi' })
  assert.doesNotMatch(JSON.stringify(summary), /private-command|private-value/)
})
