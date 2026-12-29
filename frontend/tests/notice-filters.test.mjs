// Copyright 2026 The Crater Project Team, RAIDS-Lab
import assert from 'node:assert/strict'
import { test } from 'node:test'

import { matchesSelectedValues } from '../src/utils/notice-filters.ts'

test('matches a selected array for severity, active and source values', () => {
  assert.equal(matchesSelectedValues('important', ['important', 'urgent']), true)
  assert.equal(matchesSelectedValues('urgent', ['important', 'urgent']), true)
  assert.equal(matchesSelectedValues('normal', ['important', 'urgent']), false)
  assert.equal(matchesSelectedValues('true', ['true', 'false']), true)
  assert.equal(matchesSelectedValues('admin', ['admin', 'system']), true)
  assert.equal(matchesSelectedValues('system', ['admin']), false)
})

test('rejects missing or non-array selections', () => {
  assert.equal(matchesSelectedValues('normal', undefined), false)
  assert.equal(matchesSelectedValues('normal', 'normal'), false)
  assert.equal(matchesSelectedValues('normal', []), false)
})
