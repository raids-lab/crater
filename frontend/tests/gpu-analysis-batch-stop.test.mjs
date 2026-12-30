// Copyright 2026 The Crater Project Team, RAIDS-Lab
import assert from 'node:assert/strict'
import { test } from 'node:test'

import { summarizeConfirmStopResults } from '../src/utils/gpu-analysis-batch.ts'

const fulfilled = (data) => ({ status: 'fulfilled', value: { data } })
const rejected = (message) => ({ status: 'rejected', reason: new Error(message) })

test('summarizes stopped, already stopped, warning and failed batch results', () => {
  const summary = summarizeConfirmStopResults([
    fulfilled({ jobName: 'a', stopped: true, alreadyStopped: false, warning: 'notice failed' }),
    fulfilled({ jobName: 'b', stopped: true, alreadyStopped: false }),
    fulfilled({ jobName: 'c', stopped: false, alreadyStopped: true }),
    fulfilled({ jobName: 'd', stopped: false, alreadyStopped: true, warning: 'no new notice' }),
    rejected('request failed'),
  ])

  assert.deepEqual(summary, {
    stoppedIndexes: [0, 1],
    alreadyStopped: 2,
    notificationFailures: 1,
    requestFailures: 1,
  })
})

test('all already-stopped or failed results copy no jobs', () => {
  const summary = summarizeConfirmStopResults([
    fulfilled({ jobName: 'a', stopped: false, alreadyStopped: true }),
    rejected('request failed'),
  ])

  assert.deepEqual(summary.stoppedIndexes, [])
  assert.equal(summary.alreadyStopped, 1)
  assert.equal(summary.requestFailures, 1)
})
