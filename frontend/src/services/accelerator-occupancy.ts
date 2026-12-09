import type { INodeBriefInfo } from './api/cluster'
import type { DeviceNode, ObservedDevice } from './api/devices'

export const occupancyKinds = ['allocated', 'docker', 'kubectl', 'direct'] as const
export type OccupancyKind = (typeof occupancyKinds)[number]
export interface OccupancySegment {
  kinds: OccupancyKind[]
  value: number
}
export interface OccupancyBreakdown {
  used: number
  allocated: number
  docker: number
  kubectl: number
  direct: number
  segments: OccupancySegment[]
}

export function emptyOccupancy(): OccupancyBreakdown {
  return { used: 0, allocated: 0, docker: 0, kubectl: 0, direct: 0, segments: [] }
}

export function addOccupancy(target: OccupancyBreakdown, source: OccupancyBreakdown) {
  target.used += source.used
  for (const kind of occupancyKinds) target[kind] += source[kind]
  for (const segment of source.segments) {
    const existing = target.segments.find(
      (item) => item.kinds.join('/') === segment.kinds.join('/')
    )
    if (existing) existing.value += segment.value
    else target.segments.push({ ...segment })
  }
}

const vendorDomains: Record<string, string> = {
  nvidia: 'nvidia.com',
  ascend: 'huawei.com',
  iluvatar: 'iluvatar.com',
  metax: 'metax-tech.com',
  mthreads: 'mthreads.com',
  cambricon: 'cambricon.com',
}

const normalizedModel = (value: string) => value.toLowerCase().replace(/[^a-z0-9]/g, '')

// Associate a physical device with an existing resource row using its allocation,
// or an unambiguous vendor/model match. Never associate cards by list order.
export function deviceResourceName(device: ObservedDevice, names: string[]): string | undefined {
  const allocated = [...new Set(device.bindings.map((binding) => binding.resource))].filter(
    (name): name is string => !!name && names.includes(name)
  )
  if (allocated.length === 1) return allocated[0]
  const candidates = names.filter((name) => name.split('/')[0] === vendorDomains[device.vendor])
  if (candidates.length === 1) return candidates[0]
  const model = normalizedModel(device.model)
  const matches = candidates.filter((name) => model.includes(normalizedModel(name.split('/')[1])))
  return matches.length === 1 ? matches[0] : undefined
}

export function nodeResourceOccupancy(
  node: INodeBriefInfo,
  resourceName: string,
  resourceNames: string[],
  observation?: DeviceNode
): OccupancyBreakdown {
  const allocatable = Number(node.allocatable?.[resourceName] ?? 0)
  let unclassifiedRequests = Math.min(allocatable, Number(node.used?.[resourceName] ?? 0))
  let remainingExternal = allocatable - unclassifiedRequests
  const result = emptyOccupancy()
  const add = (kinds: OccupancyKind[], value: number) => {
    const count = emptyOccupancy()
    count.used = value
    for (const kind of kinds) count[kind] = value
    count.segments = [{ kinds, value }]
    addOccupancy(result, count)
  }

  const names = resourceNames.filter(
    (name) =>
      Math.max(Number(node.capacity?.[name] ?? 0), Number(node.allocatable?.[name] ?? 0)) > 0
  )
  const devices = observation?.stale ? [] : (observation?.devices ?? [])
  for (const device of devices) {
    if (
      device.inventoryStatus !== 'identified' ||
      deviceResourceName(device, names) !== resourceName
    )
      continue
    const sources = new Set<OccupancyKind>()
    for (const occupant of device.occupancy === 'occupied' ? device.occupants : []) {
      if (occupant.kind === 'kubernetes') {
        sources.add(occupant.bindings.some((binding) => binding.crater) ? 'allocated' : 'kubectl')
      } else if (occupant.kind === 'docker' || occupant.kind === 'podman') {
        sources.add('docker')
      } else if (occupant.kind === 'host') {
        sources.add('direct')
      }
    }
    // Actual allocations identify requests already counted by Kubernetes, including holders.
    if (
      unclassifiedRequests > 0 &&
      (device.reserved || sources.has('allocated') || sources.has('kubectl'))
    ) {
      if (!sources.size) sources.add('allocated')
      add(
        occupancyKinds.filter((kind) => sources.has(kind)),
        1
      )
      unclassifiedRequests--
    } else if (remainingExternal > 0) {
      const kinds = occupancyKinds.filter(
        (kind) => kind !== 'allocated' && kind !== 'kubectl' && sources.has(kind)
      )
      if (!kinds.length) continue
      add(kinds, 1)
      remainingExternal--
    }
  }
  if (unclassifiedRequests > 0) add(['allocated'], unclassifiedRequests)
  return result
}
