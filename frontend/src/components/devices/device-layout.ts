import { type OccupancyKind, deviceResourceName } from '../../services/accelerator-occupancy.ts'
import type { IGPUDeviceInfo } from '../../services/api/cluster'
import type {
  DeviceBinding,
  DeviceOccupant,
  DeviceSource,
  ObservedDevice,
} from '../../services/api/devices'

export function occupantCategory(occupant: DeviceOccupant): OccupancyKind {
  if (occupant.kind === 'kubernetes') {
    return occupant.bindings?.some((binding) => binding.crater) ? 'allocated' : 'kubectl'
  }
  if (occupant.kind === 'docker' || occupant.kind === 'podman') {
    return 'docker'
  }
  return 'direct'
}

export function primaryOccupantBinding(occupant: DeviceOccupant): DeviceBinding | undefined {
  return (
    occupant.bindings.find((b) => b.job || b.source === 'docker' || b.source === 'podman') ??
    occupant.bindings.find((b) => b.pod || b.container) ??
    occupant.bindings[0]
  )
}

export function deviceSourceRows(sources: Record<string, DeviceSource>) {
  const availableRuntimes = ['docker', 'podman'].filter((name) => sources[name]?.status === 'ok')
  const names = [
    'discovery',
    'kubelet',
    ...(availableRuntimes.length ? availableRuntimes : ['containerRuntimes']),
    'processes',
    'health',
  ]
  return names.map((name) => ({ name, available: sources[name]?.status === 'ok' }))
}

export interface DeviceDisplayGroup {
  key: string
  label: string
  metadata?: IGPUDeviceInfo
  devices: ObservedDevice[]
}

// Keep physical identities intact when grouping or sorting; an array position is
// never a device index and never determines which workloads belong to a card.
export function deviceDisplayGroups(
  devices: ObservedDevice[],
  metadata: IGPUDeviceInfo[]
): DeviceDisplayGroup[] {
  const groups: DeviceDisplayGroup[] = metadata.map((item) => ({
    key: item.resourceName,
    label: item.product || item.label,
    metadata: item,
    devices: [],
  }))
  for (const device of devices) {
    if (device.inventoryStatus !== 'identified') continue
    const resource = deviceResourceName(
      device,
      metadata.map((item) => item.resourceName)
    )
    const key = resource ?? `${device.vendor}/${device.model}`
    let group = groups.find((item) => item.key === key)
    if (!group) {
      group = { key, label: device.model || device.vendor, devices: [] }
      groups.push(group)
    }
    group.devices.push(device)
  }
  for (const group of groups) {
    group.devices.sort(
      (a, b) =>
        a.index.localeCompare(b.index, undefined, { numeric: true }) || a.id.localeCompare(b.id)
    )
  }
  return groups
}

export function deviceLabel(device: ObservedDevice): string {
  const kind = device.vendor === 'ascend' ? 'NPU' : 'GPU'
  return device.index !== '' ? `${kind}-${device.index}` : device.pciAddress || device.id
}

export function uniqueProcesses(bindings: DeviceBinding[]): DeviceBinding[] {
  return [...new Map(bindings.filter((b) => b.pid).map((b) => [b.pid, b])).values()].sort(
    (a, b) => a.pid! - b.pid!
  )
}
