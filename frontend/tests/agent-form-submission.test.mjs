import assert from 'node:assert/strict'
import test from 'node:test'

import { bindAgentFormSubmission } from '../src/components/agent/agent-form-submission.ts'

function createFormFixture() {
  const values = {
    jobName: 'test-clone',
    task: {
      taskName: 'worker',
      replicas: 1,
      resource: { cpu: 2, memory: 4, gpu: { count: 0 }, vgpu: { enabled: false } },
      image: { imageLink: 'registry.example.test/ubuntu:22' },
      command: 'secret-command-value',
    },
    envs: [{ name: 'API_TOKEN', value: 'sensitive' }],
    volumeMounts: [{ mountPath: '/workspace/project' }],
  }
  const sourceJob = 'sg-user-261207-first'
  const calls = []
  const adapter = {
    sourceJob,
    loadStatus: () => 'ready',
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
  return { runtime: bindAgentFormSubmission(form, sourceJob, () => adapter), values, calls }
}

const staleError = () => new Error('form changed')

test('clone confirmation uses validated values once, with a credential-free local preview', async () => {
  const { runtime, values, calls } = createFormFixture()
  const prepared = await runtime.prepare()
  assert.equal(prepared.summary.tasks[0].hasCommand, true)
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
  assert.equal(updated.summary.tasks[0].gpu.count, 2)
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
