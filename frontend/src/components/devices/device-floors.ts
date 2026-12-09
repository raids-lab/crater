import type { OccupancyKind } from '../../services/accelerator-occupancy.ts'
import type { DeviceBinding, DeviceOccupant, ObservedDevice } from '../../services/api/devices'
import { deviceLabel, occupantCategory, primaryOccupantBinding } from './device-layout.ts'

/**
 * One layer of the occupancy map: a single party (Crater job, Pod, container or
 * process set) and every physical card it holds on this node.
 */
export interface DeviceFloor {
  key: string
  kind: string
  category: OccupancyKind
  occupant: DeviceOccupant
  /** Physical device ids in display order. */
  deviceIds: string[]
  /** False when the occupant carries no identity that can be matched across cards. */
  stable: boolean
}

// Platform jobs first, then other Kubernetes workloads, containers and bare
// processes.
const floorOrder: Record<OccupancyKind, number> = {
  allocated: 0,
  kubectl: 1,
  docker: 2,
  direct: 3,
}

/**
 * Returns an identity that is safe to match across cards, or undefined when the
 * occupant only carries names or redacted fields. Only ids that name exactly one
 * party (job, Pod UID, container id, process ids) qualify.
 */
export function occupantIdentity(occupant: DeviceOccupant): string | undefined {
  const { bindings } = occupant
  const job = bindings.find((b) => b.job?.jobName)?.job
  if (job) return `job:${job.jobName}`
  const podUID = bindings.find((b) => b.podUID)?.podUID
  if (podUID) return `pod:${podUID}`
  const containerId = bindings.find((b) => b.containerId)?.containerId
  if (containerId) return `container:${containerId}`
  if (occupant.kind === 'kubernetes') {
    const named = bindings.find((b) => !b.redacted && b.namespace && b.pod)
    if (named) return `pod:${named.namespace}/${named.pod}`
  }
  const pids = [...new Set(bindings.map((b) => b.pid).filter((pid): pid is number => !!pid))]
  if (pids.length) return `pid:${pids.sort((a, b) => a - b).join(',')}`
  return undefined
}

/** Builds one layer per occupant, ordered for display from top to bottom. */
export function buildDeviceFloors(devices: ObservedDevice[]): DeviceFloor[] {
  const position = new Map(devices.map((device, index) => [device.id, index]))
  const floors = new Map<
    string,
    { key: string; kind: string; bindings: DeviceBinding[]; deviceIds: string[]; stable: boolean }
  >()

  for (const device of devices) {
    device.occupants.forEach((occupant, index) => {
      const identity = occupantIdentity(occupant)
      const key = identity
        ? `${occupant.kind}|${identity}`
        : `${occupant.kind}|device:${device.id}|${index}`
      let floor = floors.get(key)
      if (!floor) {
        floor = { key, kind: occupant.kind, bindings: [], deviceIds: [], stable: !!identity }
        floors.set(key, floor)
      }
      floor.bindings.push(...occupant.bindings)
      if (!floor.deviceIds.includes(device.id)) floor.deviceIds.push(device.id)
    })
  }

  const firstPosition = (ids: string[]) =>
    Math.min(...ids.map((id) => position.get(id) ?? Number.MAX_SAFE_INTEGER))

  return [...floors.values()]
    .map((floor) => {
      const occupant = { kind: floor.kind, bindings: floor.bindings }
      return {
        key: floor.key,
        kind: floor.kind,
        category: occupantCategory(occupant),
        occupant,
        deviceIds: [...floor.deviceIds].sort(
          (a, b) => (position.get(a) ?? 0) - (position.get(b) ?? 0)
        ),
        stable: floor.stable,
      }
    })
    .sort(
      (a, b) =>
        floorOrder[a.category] - floorOrder[b.category] ||
        b.deviceIds.length - a.deviceIds.length ||
        firstPosition(a.deviceIds) - firstPosition(b.deviceIds) ||
        a.key.localeCompare(b.key)
    )
}

/** "0–3, 6, 7" for integer indexes; falls back to device labels otherwise. */
export function compactDeviceList(devices: ObservedDevice[]): string {
  const parts: string[] = []
  let run: number[] = []
  const flush = () => {
    if (run.length >= 3) parts.push(`${run[0]}–${run[run.length - 1]}`)
    else parts.push(...run.map(String))
    run = []
  }
  for (const device of devices) {
    const value = /^\d+$/.test(device.index) ? Number(device.index) : undefined
    if (value === undefined) {
      flush()
      parts.push(deviceLabel(device))
      continue
    }
    if (run.length && value !== run[run.length - 1] + 1) flush()
    run.push(value)
  }
  flush()
  return parts.join(', ')
}

export function deviceKindLabel(devices: ObservedDevice[]): string {
  return devices.some((d) => d.vendor === 'ascend') ? 'NPU' : 'GPU'
}

export type DeviceHealthTone = 'fault' | 'warning' | 'ok' | 'unknown'

export function deviceHealthTone(device: ObservedDevice): DeviceHealthTone {
  const conditions = device.conditions ?? []
  if (
    device.health === 'fault_reported' ||
    device.presence === 'missing' ||
    conditions.some((c) => c.severity === 'error')
  ) {
    return 'fault'
  }
  // Observation warnings describe the collector, not the card itself.
  if (
    device.health === 'warning_reported' ||
    conditions.some((c) => c.severity === 'warning' && c.evidenceKind !== 'observation')
  ) {
    return 'warning'
  }
  if (device.health === 'reported_healthy' || device.health === 'no_fault_reported') return 'ok'
  return 'unknown'
}

type Translate = (key: string, options?: Record<string, unknown>) => string

export function occupantSourceLabel(occupant: DeviceOccupant, t: Translate): string {
  if (occupant.bindings.some((b) => b.crater)) return 'Crater'
  if (occupant.kind === 'kubernetes') return 'kubectl'
  if (occupant.kind === 'host') return t('deviceView.direct')
  return t(`deviceView.runtimes.${occupant.kind}`, { defaultValue: occupant.kind })
}

export function occupantTitle(occupant: DeviceOccupant, t: Translate): string {
  const binding = primaryOccupantBinding(occupant)
  const source = occupantSourceLabel(occupant, t)
  if (!binding) return source
  if (binding.redacted) return t('deviceView.restrictedShort')
  const isKubernetes = occupant.kind === 'kubernetes'
  const isHost = occupant.kind === 'host'
  return (
    binding.job?.name ||
    binding.job?.jobName ||
    (isKubernetes ? binding.pod : binding.container) ||
    binding.owner ||
    binding.loginUser ||
    (!isKubernetes && !isHost ? binding.containerId?.slice(0, 12) : undefined) ||
    binding.processName ||
    source
  )
}
