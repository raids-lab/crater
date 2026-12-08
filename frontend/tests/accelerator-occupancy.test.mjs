import assert from 'node:assert/strict'
import { test } from 'node:test'

import {
  addOccupancy,
  emptyOccupancy,
  nodeResourceOccupancy,
} from '../src/services/accelerator-occupancy.ts'

const resource = 'huawei.com/Ascend910'
const node = { capacity: { [resource]: '8' }, allocatable: { [resource]: '8' } }
const occupant = (kind, crater = false) => ({ kind, bindings: [{ crater }] })
const card = (id, occupants) => ({
  id,
  inventoryStatus: 'identified',
  vendor: 'ascend',
  model: '910B3-Ascend-V1',
  bindings: [],
  occupancy: occupants.length ? 'occupied' : 'free',
  occupants,
})

test('two Docker occupants of eight cards still occupy eight physical cards', () => {
  const devices = Array.from({ length: 8 }, (_, i) =>
    card(`${i}`, [occupant('docker'), occupant('docker')])
  )
  const result = nodeResourceOccupancy(node, resource, [resource], { devices, stale: false })
  assert.equal(result.used, 8)
  assert.equal(result.docker, 8)
  assert.deepEqual(result.segments, [{ kinds: ['docker'], value: 8 }])
})

test('shared sources each appear in legends while the bar counts the card once', () => {
  const devices = [
    card('shared', [
      occupant('kubernetes', true),
      occupant('kubernetes'),
      occupant('docker'),
      occupant('host'),
    ]),
  ]
  const result = nodeResourceOccupancy(node, resource, [resource], { devices, stale: false })
  assert.deepEqual(
    [result.used, result.allocated, result.docker, result.kubectl, result.direct],
    [1, 1, 1, 1, 1]
  )
  assert.deepEqual(result.segments, [
    { kinds: ['allocated', 'docker', 'kubectl', 'direct'], value: 1 },
  ])
  const sum = emptyOccupancy()
  addOccupancy(sum, result)
  addOccupancy(sum, result)
  assert.equal(sum.used, 2)
  assert.equal(sum.segments[0].value, 2)
  assert.equal(result.segments[0].value, 1)
})

test('multi-model nodes match the existing resource rows without duplication', () => {
  const names = ['nvidia.com/2080ti', 'nvidia.com/titanxp']
  const multiNode = {
    capacity: Object.fromEntries(names.map((name) => [name, '1'])),
    allocatable: {},
  }
  const device = {
    ...card('gpu', [occupant('host')]),
    vendor: 'nvidia',
    model: 'NVIDIA GeForce RTX 2080 Ti',
  }
  const observation = { devices: [device], stale: false }
  assert.equal(nodeResourceOccupancy(multiNode, names[0], names, observation).used, 1)
  assert.equal(nodeResourceOccupancy(multiNode, names[1], names, observation), undefined)
})

test('unmatched identities and stale observations do not fabricate occupancy', () => {
  const device = { ...card('pci', [occupant('docker')]), inventoryStatus: 'unmatched' }
  assert.equal(
    nodeResourceOccupancy(node, resource, [resource], { devices: [device], stale: false }),
    undefined
  )
  assert.equal(
    nodeResourceOccupancy(node, resource, [resource], { devices: [card('gpu', [])], stale: true }),
    undefined
  )
  assert.equal(nodeResourceOccupancy(node, resource, [resource]), undefined)
})
