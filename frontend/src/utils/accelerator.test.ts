import assert from 'node:assert/strict'
import test from 'node:test'

import { getAcceleratorVendorStyle } from './accelerator.ts'

test('the vendor hash preserves all existing colors', () => {
  const expected = {
    'amd.com': '#ef4444',
    'broadcom.com': '#ea580c',
    'cambricon.com': '#0052D9',
    'huawei.com': '#be2a34',
    'hygon.com': '#9d174d',
    'iluvatar.com': '#0f766e',
    'intel.com': '#2563eb',
    'metax-tech.com': '#6d28d9',
    'mthreads.com': '#9a4a08',
    'nvidia.com': '#4d7c0f',
    'qualcomm.com': '#3b82f6',
    'xilinx.com': '#9333ea',
    'aws.amazon.com': '#0369a1',
    'birentech.com': '#854d0e',
    'enflame.com': '#3730a3',
    'google.com': '#047857',
    'habana.ai': '#a21caf',
    'kunlunxin.com': '#7c2d12',
    'tecorigin.com': '#155e75',
    'vastaitech.com': '#831843',
  }
  assert.equal(new Set(Object.values(expected)).size, Object.keys(expected).length)
  for (const [vendor, color] of Object.entries(expected)) {
    assert.equal(getAcceleratorVendorStyle(vendor).fillColor, color)
  }
})

test('Intel GPU and Iluvatar device-plugin aliases keep the vendor color', () => {
  for (const [alias, vendor] of [
    ['gpu.intel.com', 'intel.com'],
    ['iluvatar.ai', 'iluvatar.com'],
  ]) {
    assert.equal(
      getAcceleratorVendorStyle(alias).fillColor,
      getAcceleratorVendorStyle(vendor).fillColor
    )
  }
})

test('new vendors use the same stable 23-color palette', () => {
  const color = (vendor: string) => getAcceleratorVendorStyle(vendor).fillColor
  const vendors = Array.from({ length: 250 }, (_, i) => `vendor-${i}.example`)
  const colors = vendors.map(color)
  assert.equal(new Set(colors).size, 23)
  assert.deepEqual(vendors.reverse().map(color), colors.reverse())
  assert.equal(color('  VENDOR-0.EXAMPLE  '), color('vendor-0.example'))
  assert.equal(color(''), '#4b5563')
})
