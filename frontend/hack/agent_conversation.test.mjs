import assert from 'node:assert/strict'
import test from 'node:test'
import { webcrypto } from 'node:crypto'

import { loadAgentModule } from './agent_test_module.mjs'

test('saved histories cannot replace a newer selection or an already-started turn', async () => {
  const effects = []
  const selected = []
  const outstanding = new Map()
  const { useAgentConversation } = await loadAgentModule('use-agent-conversation', {
    react: {
      useRef: (current) => ({ current }),
      useState: (initial) => [typeof initial === 'function' ? initial() : initial, () => {}],
      useEffect: (effect) => effects.push(effect),
    },
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    sonner: { toast: { error: (message) => assert.fail(message) } },
    '@/services/api/agent': {
        apiDeleteAgentConversation: async (identity, id) => {
          assert.equal(identity, 'user')
          assert.equal(id, 'b')
        },
      apiGetAgentConversations: async () => ({ data: [{ id: 'a' }, { id: 'b' }] }),
      apiGetAgentConversationMessages: (identity, id) => {
        assert.equal(identity, 'user')
        return new Promise((resolve) => {
          outstanding.set(id, (data) => resolve({ data }))
        })
      },
    },
  }, 'ts', { crypto: webcrypto })
  const conversation = useAgentConversation({
    identity: 'user',
    userId: 1,
    enabled: true,
    open: true,
    streamInProgress: () => false,
    onReset: (messages) => selected.push(messages[0]?.id ?? 'empty'),
  })
  effects[0]()
  await new Promise((resolve) => setImmediate(resolve))
  assert.deepEqual(selected, ['empty'])
  const first = conversation.select({ id: 'a' })
  const second = conversation.select({ id: 'b' })
  outstanding.get('b')([{ id: 'message-b' }])
  await second
  outstanding.get('a')([{ id: 'message-a' }])
  await first
  assert.equal(conversation.currentID(), 'b')
  assert.deepEqual(selected, ['empty', 'message-b'])

  const next = conversation.select({ id: 'a' })
  conversation.beginTurn()
  outstanding.get('a')([{ id: 'message-a' }])
  await next
  assert.equal(conversation.currentID(), 'b')
  const saved = conversation.readHistory('b')
  await conversation.remove('b')
  outstanding.get('b')([{ id: 'message-b' }])
  assert.equal(await saved, undefined)
  assert.deepEqual(selected, ['empty', 'message-b', 'empty'])
})

test('a later turn cannot request the first title again while it is being generated', async () => {
  const requests = []
  let resolveTitle
  let conversations
  const { useAgentConversation } = await loadAgentModule(
    'use-agent-conversation',
    {
      react: {
        useRef: (current) => ({ current }),
        useState: (initial) => {
          let value = typeof initial === 'function' ? initial() : initial
          return [
            value,
            (next) => {
              value = typeof next === 'function' ? next(value) : next
              if (Array.isArray(value)) conversations = value
            },
          ]
        },
        useEffect: () => {},
      },
      'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
      sonner: { toast: { error: (message) => assert.fail(message) } },
      '@/services/api/agent': {
        apiGenerateAgentConversationTitle: (...args) => {
          requests.push(args)
          return new Promise((resolve) => {
            resolveTitle = resolve
          })
        },
      },
    },
    'ts',
    { crypto: webcrypto }
  )
  const conversation = useAgentConversation({ identity: 'user', userId: 1 })
  const id = conversation.currentID()
  conversation.beginTurn('first request')
  conversation.finishTitle(id, true)
  conversation.beginTurn()
  conversation.finishTitle(id, true)
  assert.deepEqual(requests, [['user', id, 'first request']])
  assert.equal(conversations[0].title, '')

  resolveTitle({ data: { title: 'Generated title' } })
  await new Promise((resolve) => setImmediate(resolve))
  assert.equal(conversations[0].title, 'Generated title')
})
