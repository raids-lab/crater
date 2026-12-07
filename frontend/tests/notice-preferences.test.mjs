// Copyright 2026 The Crater Project Team, RAIDS-Lab
import assert from 'node:assert/strict'
import { test } from 'node:test'

import {
  NOTICE_SESSION_CLOSED_PREFIX,
  filterVisibleNotices,
  noticePreferenceKey,
  pruneHiddenNoticeKeys,
  resetNoticeSessionState,
} from '../src/utils/notice-preferences.ts'

const notices = [
  { id: 1, updatedAt: '2026-12-07T10:00:00Z' },
  { id: 2, updatedAt: '2026-12-07T11:00:00Z' },
]

test('notice preference keys include the edit timestamp so edits reappear', () => {
  assert.equal(noticePreferenceKey(notices[0]), `1:${notices[0].updatedAt}`)
  const hidden = [noticePreferenceKey(notices[0])]
  assert.deepEqual(filterVisibleNotices(notices, hidden), [notices[1]])

  const edited = { id: 1, updatedAt: '2026-12-07T12:00:00Z' }
  assert.deepEqual(
    filterVisibleNotices([edited, notices[1]], hidden),
    [edited, notices[1]],
    'an edited notice must not match its old hidden key'
  )
})

test('pruning removes stale keys for edited or withdrawn notices', () => {
  const firstKey = noticePreferenceKey(notices[0])
  const secondKey = noticePreferenceKey(notices[1])
  const edited = { id: 1, updatedAt: '2026-12-07T12:00:00Z' }

  assert.deepEqual(pruneHiddenNoticeKeys([firstKey, secondKey], [edited, notices[1]]), [secondKey])
  assert.deepEqual(pruneHiddenNoticeKeys([firstKey, secondKey], [notices[1]]), [secondKey])
  assert.deepEqual(pruneHiddenNoticeKeys([firstKey], [notices[0]]), [firstKey])
})

test('login/logout reset removes only session notice dismissal keys', () => {
  const values = new Map([
    [`${NOTICE_SESSION_CLOSED_PREFIX}:alice`, 'true'],
    [`${NOTICE_SESSION_CLOSED_PREFIX}:bob`, 'true'],
    ['crater-notice-hidden-keys:alice', '["1:2026-12-07T10:00:00Z"]'],
  ])
  globalThis.window = {
    sessionStorage: {
      get length() {
        return values.size
      },
      key(index) {
        return [...values.keys()][index] ?? null
      },
      removeItem(key) {
        values.delete(key)
      },
    },
  }
  try {
    resetNoticeSessionState()
    assert.equal(values.size, 1)
    assert.ok(values.has('crater-notice-hidden-keys:alice'))
  } finally {
    delete globalThis.window
  }
})
