import assert from 'node:assert/strict'
import test from 'node:test'

import { isBillingQueryEnabled } from '../src/utils/billing-visibility.ts'

const enabled = { featureEnabled: true, active: true }

test('only Volcano lists query the billing endpoint', () => {
  assert.equal(isBillingQueryEnabled('vcjobs', enabled), true)
  assert.equal(isBillingQueryEnabled('aijobs', enabled), false)
  assert.equal(isBillingQueryEnabled('spjobs', enabled), false)
})

test('billing query stays disabled when the feature is unavailable', () => {
  assert.equal(isBillingQueryEnabled('vcjobs', null), false)
  assert.equal(isBillingQueryEnabled('vcjobs', { featureEnabled: true, active: false }), false)
})
