import assert from 'node:assert/strict'
import test from 'node:test'

import { buildAgentAuditTimeline } from '../src/components/agent/agent-audit-timeline.ts'

test('audit turns retain message order, action continuations, and earlier executions', () => {
  const messages = [
    { id: 'legacy-reply', role: 'assistant', text: 'A retained answer' },
    { id: 'question', role: 'user', text: 'Open my job' },
    { id: 'reply', role: 'assistant', text: 'Confirm navigation', runId: 'answer' },
    { id: 'follow-up', role: 'user', text: 'Read the logs' },
  ]
  const runs = [
    { id: 'replaced', triggerMessageId: 'old-question', status: 'canceled', superseded: true },
    { id: 'unknown', triggerMessageId: 'lost-question', status: 'completed' },
    { id: 'answer', triggerMessageId: 'question', status: 'completed' },
    { id: 'navigation', triggerMessageId: 'reply', status: 'completed', formAssistance: true },
    { id: 'timeout', triggerMessageId: 'follow-up', status: 'failed' },
  ]
  const { turns, earlierRuns, unmatchedRuns } = buildAgentAuditTimeline({ messages, runs })

  assert.deepEqual(
    turns.map(({ sequence, entries }) => [sequence, entries.map(({ message }) => message.id)]),
    [
      [undefined, ['legacy-reply']],
      [1, ['question', 'reply']],
      [2, ['follow-up']],
    ]
  )
  const [question, reply] = turns[1].entries
  assert.deepEqual(
    question.executions.map(({ run }) => run.id),
    ['answer']
  )
  assert.deepEqual(
    reply.executions.map(({ run }) => run.id),
    ['navigation']
  )
  assert.equal(reply.runSequence, 3)
  assert.deepEqual(
    earlierRuns.map(({ run }) => run.id),
    ['replaced']
  )
  assert.deepEqual(
    unmatchedRuns.map(({ run }) => run.id),
    ['unknown']
  )
  assert.equal(turns[2].entries[0].executions[0].missingReply, true)
})

test('audit distinguishes a saved partial reply from canceled executions without a reply', () => {
  const { turns } = buildAgentAuditTimeline({
    messages: [
      { id: 'question', role: 'user', text: 'Inspect my job' },
      { id: 'partial', role: 'assistant', text: 'Found an event', runId: 'with-text' },
      {
        id: 'structured',
        role: 'assistant',
        text: '',
        runId: 'no-text',
        tools: [{ name: 'logs' }],
      },
    ],
    runs: [
      { id: 'with-text', triggerMessageId: 'question', status: 'canceled' },
      { id: 'no-text', triggerMessageId: 'question', status: 'canceled' },
      { id: 'form-check', triggerMessageId: 'partial', status: 'failed', formAssistance: true },
    ],
  })
  const [question, partial, structured] = turns[0].entries
  assert.deepEqual(
    question.executions.map(({ missingReply }) => missingReply),
    [false, true]
  )
  assert.equal(partial.executions[0].missingReply, false)
  assert.deepEqual(structured.message.tools, [{ name: 'logs' }])
})
