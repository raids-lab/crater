export interface AcceleratorInfo {
  vendor: string
  model: string
}

export interface AcceleratorVendorStyle {
  badgeClassName: string
  fillColor: string
}

// Slot order, palette size and hash multiplier together define the public vendor colors.
// Parentheses mark vendors absent from the cluster when this palette was checked.
const vendorColors = [
  '#3f6212',
  '#4d7c0f', // nvidia.com
  '#2563eb', // (intel.com)
  '#4338ca',
  '#9a4a08', // mthreads.com
  '#831843', // (vastaitech.com)
  '#9d174d', // hygon.com
  '#0052D9', // cambricon.com
  '#ef4444', // (amd.com)
  '#3b82f6', // (qualcomm.com)
  '#155e75', // (tecorigin.com)
  '#9333ea', // (xilinx.com)
  '#0369a1', // (aws.amazon.com)
  '#3730a3', // (enflame.com)
  '#6d28d9', // metax-tech.com
  '#7c2d12', // (kunlunxin.com)
  '#854d0e', // (birentech.com)
  '#047857', // (google.com)
  '#a21caf', // (habana.ai)
  '#ea580c', // (broadcom.com)
  '#be2a34', // huawei.com
  '#0f766e', // iluvatar.com
  '#57534e',
]

const defaultVendorStyle: AcceleratorVendorStyle = {
  badgeClassName: 'bg-gray-600 ring-gray-600 text-gray-600',
  fillColor: '#4b5563',
}

export function parseAcceleratorString(input: string): AcceleratorInfo {
  if (!input) {
    return { vendor: '', model: '' }
  }

  const parts = input.split('/')
  if (parts.length === 2) {
    return { vendor: parts[0], model: parts[1] }
  }

  return { vendor: '', model: input }
}

export function getAcceleratorVendorStyle(vendor: string): AcceleratorVendorStyle {
  const domain = vendor.trim().toLowerCase()
  if (!domain) return defaultVendorStyle

  let hash = 0
  for (let i = 0; i < domain.length; i++) {
    hash = (Math.imul(hash, 127) + domain.charCodeAt(i)) >>> 0
  }

  return {
    badgeClassName:
      'bg-[var(--accelerator-color)] ring-[color:var(--accelerator-color)] text-[color:var(--accelerator-color)]',
    // Calibrated on device-plugin resource domains, including Intel and Iluvatar aliases.
    fillColor: vendorColors[(Math.imul(hash, 641295751) >>> 0) % vendorColors.length],
  }
}

export function getAcceleratorVendorLabel(vendor: string): string {
  return vendor.replace('.com', '')
}
