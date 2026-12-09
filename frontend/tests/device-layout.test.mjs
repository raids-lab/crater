import assert from 'node:assert/strict'
import { test } from 'node:test'

import {
  deviceDisplayGroups,
  deviceLabel,
  deviceSourceRows,
  uniqueProcesses,
} from '../src/components/devices/device-layout.ts'

const metadata = [{ resourceName: 'huawei.com/Ascend910', label: 'Ascend910' }]

test('one available runtime covers containers without warning about the absent alternative', () => {
  const ok = { status: 'ok' }
  const sources = { discovery: ok, kubelet: ok, processes: ok, health: ok }
  for (const runtime of ['docker', 'podman']) {
    const rows = deviceSourceRows({ ...sources, [runtime]: ok })
    assert.equal(
      rows.every((row) => row.available),
      true
    )
    assert.equal(rows.filter((row) => ['docker', 'podman'].includes(row.name)).length, 1)
  }
  const absent = deviceSourceRows(sources).filter((row) => !row.available)
  assert.deepEqual(absent, [{ name: 'containerRuntimes', available: false }])
  assert.equal(deviceSourceRows({ ...sources, docker: ok, podman: ok }).length, 6)
  assert.deepEqual(
    deviceSourceRows({ ...sources, docker: ok, health: { status: 'unavailable' } }).filter(
      (row) => !row.available
    ),
    [{ name: 'health', available: false }]
  )
})
const device = (index, occupants = []) => ({
  id: `physical-card-${index}`,
  index: String(index),
  inventoryStatus: 'identified',
  vendor: 'ascend',
  model: '910B',
  bindings: [],
  occupants,
})

test('sparse real indices and their occupants survive sorting and resource grouping', () => {
  const occupied = device(5, [{ kind: 'docker' }, { kind: 'kubernetes' }])
  const devices = [occupied, device(0), device(4), device(2)]
  const [group] = deviceDisplayGroups(devices, metadata)
  assert.deepEqual(
    group.devices.map((d) => d.index),
    ['0', '2', '4', '5']
  )
  assert.equal(group.devices[3], occupied)
  assert.deepEqual(group.devices[3].occupants, occupied.occupants)
  assert.equal(deviceLabel(occupied), 'NPU-5')
  assert.equal(devices[0], occupied)
})

test('duplicate location identities are excluded and an unknown index is never invented', () => {
  const unmatched = { ...device(1), inventoryStatus: 'unmatched' }
  const noIndex = { ...device(''), pciAddress: '0000:81:00.0' }
  assert.equal(deviceDisplayGroups([unmatched, noIndex], metadata)[0].devices.length, 1)
  assert.equal(deviceLabel(noIndex), '0000:81:00.0')
})

test('repeated process evidence contributes only once to the displayed process count', () => {
  const rows = [
    { pid: 42, processName: 'python' },
    { pid: 42, processName: 'python' },
    { pid: 43, processName: 'worker' },
    { container: 'train' },
  ]
  assert.deepEqual(
    uniqueProcesses(rows).map((process) => process.pid),
    [42, 43]
  )
})
