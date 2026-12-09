// Copyright 2026 The Crater Project Team, RAIDS-Lab
import assert from 'node:assert/strict'
import { test } from 'node:test'

import {
  NOTICE_HIDDEN_KEYS_PREFIX,
  filterVisibleNotices,
  noticePreferenceKey,
  pruneHiddenNoticeKeys,
} from '../src/utils/notice-preferences.ts'

const notices = [
  { id: 1, updatedAt: '2026-12-07T10:00:00Z' },
  { id: 2, updatedAt: '2026-12-07T11:00:00Z' },
  { id: 3, updatedAt: '2026-12-07T12:00:00Z' },
]

test('hiding one announcement keeps the others visible', () => {
  assert.equal(NOTICE_HIDDEN_KEYS_PREFIX, 'crater-notice-hidden-keys')
  assert.equal(noticePreferenceKey(notices[0]), `1:${notices[0].updatedAt}`)
  const hidden = [noticePreferenceKey(notices[0])]
  assert.deepEqual(filterVisibleNotices(notices, hidden), [notices[1], notices[2]])
})

test('a new or edited announcement reappears while untouched hidden ones stay hidden', () => {
  const firstKey = noticePreferenceKey(notices[0])
  const secondKey = noticePreferenceKey(notices[1])
  const edited = { id: 1, updatedAt: '2026-12-08T10:00:00Z' }
  const appended = { id: 4, updatedAt: '2026-12-08T11:00:00Z' }
  const hidden = [firstKey, secondKey]

  assert.deepEqual(filterVisibleNotices([edited, notices[1], appended], hidden), [
    edited,
    appended,
  ])
  assert.deepEqual(pruneHiddenNoticeKeys(hidden, [edited, notices[1]]), [secondKey])
  assert.deepEqual(pruneHiddenNoticeKeys(hidden, [edited]), [])
})
