// Copyright 2026 The Crater Project Team, RAIDS-Lab
import assert from 'node:assert/strict'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'

import {
  accountScope,
  advance,
  httpError,
  interval,
  job,
  load,
  observe,
  pod,
  podReads,
  queryClient,
  queryOptions,
  status,
} from './helpers/pod-logs.mjs'

function jobPodsOptions(apiJobGetPods) {
  return load('services/query/job.ts', {
    '@tanstack/react-query': { queryOptions },
    '@/services/api/vcjob': { JobStatus: status, apiJobGetPods },
    '@/lib/constants': { REFETCH_INTERVAL: interval },
    './pod': podReads,
    './account-list-scope': accountScope,
  }).queryJobPods
}

test('active jobs recover Pod polling after an error and refresh running Pods at a lower rate', async (t) => {
  const client = queryClient(t)
  let calls = 0
  const options = jobPodsOptions(async () => {
    if (++calls === 1) throw httpError(503)
    return { data: [{ name: pod.name, phase: 'Running' }] }
  })
  const pods = observe(t, client, options(job, status.Running))
  await setImmediate()
  assert.equal(pods.getCurrentResult().isError, true)
  await advance(t)
  assert.equal(pods.getCurrentResult().data[0].name, pod.name)
  await advance(t)
  assert.equal(calls, 2)
  await advance(t)
  await advance(t)
  assert.equal(calls, 3)
})

test('a first running Pod does not stop discovery of all four replicas', async (t) => {
  const client = queryClient(t)
  let calls = 0
  let podCount = 1
  const options = jobPodsOptions(async () => {
    calls += 1
    return {
      data: Array.from({ length: podCount }, (_, index) => ({
        name: 'worker-' + index,
        phase: 'Running',
      })),
    }
  })
  const pods = observe(t, client, options(job, status.NotStarted))
  await setImmediate()
  assert.equal(pods.getCurrentResult().data.length, 1)
  podCount = 2
  await advance(t)
  assert.equal(pods.getCurrentResult().data.length, 2)

  pods.setOptions(options(job, status.Running))
  podCount = 4
  await advance(t)
  assert.equal(calls, 2)
  await advance(t)
  await advance(t)
  assert.equal(pods.getCurrentResult().data.length, 4)
  assert.equal(calls, 3)
})

test('entering a terminal job state fetches the Pod list after an in-flight startup read', async (t) => {
  const client = queryClient(t)
  let finishStartup
  const startup = new Promise((resolve) => (finishStartup = resolve))
  const requests = []
  const options = jobPodsOptions(async (name, signal) => {
    requests.push({ name, signal })
    if (requests.length === 1) return startup
    return { data: [{ name: pod.name, phase: 'Succeeded' }] }
  })
  const pods = observe(t, client, options(job, status.NotStarted))
  await setImmediate()
  assert.equal(requests.length, 1)

  pods.setOptions(options(job, status.Terminated))
  await setImmediate()
  assert.equal(requests[0].signal.aborted, true)
  assert.equal(pods.getCurrentResult().data[0].phase, 'Succeeded')

  finishStartup({ data: [] })
  await advance(t)
  assert.equal(pods.getCurrentResult().data[0].name, pod.name)
  assert.equal(requests.length, 2)
})
