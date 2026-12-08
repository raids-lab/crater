import assert from 'node:assert/strict'
import { test } from 'node:test'

import {
  buildDeviceFloors,
  compactDeviceList,
  deviceHealthTone,
  occupantIdentity,
} from '../src/components/devices/device-floors.ts'

const card = (index, occupants = [], extra = {}) => ({
  id: `physical-card-${index}`,
  index: String(index),
  inventoryStatus: 'identified',
  occupancy: occupants.length ? 'occupied' : 'free',
  vendor: 'ascend',
  model: '910B',
  bindings: [],
  conditions: [],
  health: 'reported_healthy',
  presence: 'present',
  occupants,
  ...extra,
})
const docker = (containerId, container, extra = {}) => ({
  kind: 'docker',
  bindings: [{ source: 'docker', kind: 'docker', containerId, container, deviceIds: [], ...extra }],
})
const pod = (podUID, name, extra = {}) => ({
  kind: 'kubernetes',
  bindings: [
    {
      source: 'kubelet',
      kind: 'kubernetes',
      namespace: 'ns',
      pod: name,
      podUID,
      container: 'main',
      deviceIds: [],
      ...extra,
    },
  ],
})

test('one container spanning several cards becomes one floor over exactly those cards', () => {
  const shared = docker('c-shared', 'dev')
  const kube = pod('uid-1', 'vllm')
  const devices = [
    card(0, [shared]),
    card(1, [docker('c-shared', 'dev')]),
    card(4, [docker('c-shared', 'dev'), kube]),
    card(5, [docker('c-shared', 'dev'), pod('uid-1', 'vllm')]),
    card(6),
  ]
  const floors = buildDeviceFloors(devices)
  assert.equal(floors.length, 2)
  const [kubeFloor, dockerFloor] = floors
  assert.deepEqual(dockerFloor.deviceIds, [
    'physical-card-0',
    'physical-card-1',
    'physical-card-4',
    'physical-card-5',
  ])
  // Kubernetes holds the real cards 4 and 5, never the first two positions.
  assert.deepEqual(kubeFloor.deviceIds, ['physical-card-4', 'physical-card-5'])
  assert.equal(kubeFloor.category, 'kubectl')
  assert.equal(dockerFloor.category, 'docker')
})

test('layers list Crater jobs first and bare processes last', () => {
  const crater = pod('uid-c', 'job-pod', {
    crater: true,
    job: { jobName: 'sg-123', name: 'train' },
  })
  const host = {
    kind: 'host',
    bindings: [{ source: 'process', kind: 'host', pid: 42, deviceIds: [] }],
  }
  const floors = buildDeviceFloors([card(0, [crater, docker('c1', 'a'), host, pod('uid-k', 'k')])])
  assert.deepEqual(
    floors.map((f) => f.category),
    ['allocated', 'kubectl', 'docker', 'direct']
  )
})

test('a Crater job with several pods on the node is one party', () => {
  const job = { jobName: 'sg-9', name: 'dist' }
  const floors = buildDeviceFloors([
    card(0, [pod('uid-a', 'w-0', { crater: true, job })]),
    card(1, [pod('uid-b', 'w-1', { crater: true, job })]),
  ])
  assert.equal(floors.length, 1)
  assert.equal(floors[0].occupant.bindings.length, 2)
})

test('redacted occupants without a stable id are never merged across cards', () => {
  const hidden = () => ({
    kind: 'docker',
    bindings: [{ source: 'docker', kind: 'docker', redacted: true, deviceIds: [] }],
  })
  assert.equal(occupantIdentity(hidden()), undefined)
  const floors = buildDeviceFloors([card(0, [hidden()]), card(1, [hidden()])])
  assert.equal(floors.length, 2)
  assert.equal(
    floors.every((f) => !f.stable && f.deviceIds.length === 1),
    true
  )
  // Names alone are not identities for runtime containers.
  assert.equal(
    occupantIdentity({ kind: 'docker', bindings: [{ container: 'same-name' }] }),
    undefined
  )
  // A redacted occupant that still carries its container id stays one party.
  const redactedWithId = () => docker('c-x', undefined, { redacted: true })
  assert.equal(
    buildDeviceFloors([card(0, [redactedWithId()]), card(1, [redactedWithId()])]).length,
    1
  )
})

test('sparse indexes are listed as they are, with consecutive runs compressed', () => {
  assert.equal(compactDeviceList([0, 1, 2, 3, 6, 7].map((i) => card(i))), '0–3, 6, 7')
  assert.equal(compactDeviceList([4, 5].map((i) => card(i))), '4, 5')
  assert.equal(
    compactDeviceList([card(2), { ...card(''), pciAddress: '0000:81:00.0' }]),
    '2, 0000:81:00.0'
  )
})

test('card health separates faults, warnings and collector notes', () => {
  assert.equal(deviceHealthTone(card(0)), 'ok')
  assert.equal(deviceHealthTone(card(0, [], { health: 'fault_reported' })), 'fault')
  assert.equal(deviceHealthTone(card(0, [], { presence: 'missing', health: 'unknown' })), 'fault')
  assert.equal(
    deviceHealthTone(
      card(0, [], { conditions: [{ severity: 'warning', evidenceKind: 'metric' }] })
    ),
    'warning'
  )
  assert.equal(
    deviceHealthTone(
      card(0, [], {
        health: 'unknown',
        conditions: [{ severity: 'warning', evidenceKind: 'observation' }],
      })
    ),
    'unknown'
  )
})
