import { useQuery } from '@tanstack/react-query'

import { apiClient, apiRequest } from '@/services/client'
import { accountListQueryOptions } from '@/services/query/account-list-scope'
import type { IResponse } from '@/services/types'

import { useAccountListScope } from '@/hooks/use-account-list-scope'

export interface DeviceSource {
  status: string
  collectedAt: string
  error?: string
  message?: string
  records: number
  containers?: number
}

export interface DeviceBinding {
  source: string
  resource?: string
  kind: string
  namespace?: string
  pod?: string
  podUID?: string
  container?: string
  containerId?: string
  deviceIds: string[]
  selectors?: string[]
  resolution: string
  detail?: string
  pid?: number
  processName?: string
  uid?: string
  effectiveUID?: string
  runAs?: string
  loginUser?: string
  scope?: string
  owner?: string
  ownerEvidence?: string
  layer: number
  crater: boolean
  workload?: string
  redacted?: boolean
  job?: {
    id: number
    name: string
    jobName: string
    userName: string
    accountName: string
    queue: string
    status: string
    type: string
  }
}

export interface DeviceOccupant {
  kind: string
  bindings: DeviceBinding[]
}
export interface ObservedDevice {
  inventoryStatus: 'identified' | 'unmatched' | 'unclassified'
  occupancy: 'occupied' | 'free' | 'unknown'
  occupants: DeviceOccupant[]
  driver?: string
  identitySource?: string
  unavailableMetrics?: string[]
  id: string
  vendor: string
  index: string
  model: string
  pciAddress?: string
  devicePath?: string
  health: string
  presence: string
  observation: string
  firstSeen: string
  lastSeen: string
  overlap: boolean
  reserved?: boolean
  bindings: DeviceBinding[]
  conditions: {
    code: string
    severity: string
    evidenceKind: string
    detail: string
    metric?: string
    value?: number
  }[]
  healthEvidence: { name: string; value: number }[]
}

export interface DeviceCounts {
  unmatched: number
  unclassified: number
  occupied: number
  free: number
  devices: number
  kubernetes: number
  crater: number
  docker: number
  podman: number
  host: number
  overlap: number
  unknown: number
}

export interface DeviceNode {
  node: string
  collectedAt: string
  stale: boolean
  summary: DeviceCounts
  sources: Record<string, DeviceSource>
  devices: ObservedDevice[]
  bindings: DeviceBinding[]
  events: {
    sequence: number
    observedAt: string
    deviceId?: string
    code: string
    severity: string
    detail: string
    metric?: string
    value?: number
  }[]
}

export interface DeviceView {
  collectedAt: string
  nodes: DeviceNode[]
  summary: DeviceCounts
  sources: Record<string, DeviceSource>
}

export function useDeviceView(node?: string) {
  const account = useAccountListScope()
  return useQuery({
    ...accountListQueryOptions(
      ['device-observations', account.scope ?? '', node ?? ''],
      account.isCurrentScope,
      (signal) =>
        apiRequest(
          () =>
            apiClient
              .get(`v1/devices${node ? `?node=${encodeURIComponent(node)}` : ''}`, { signal })
              .json<IResponse<DeviceView>>(),
          undefined,
          'caller'
        )
    ),
    enabled: !!account.scope,
    select: (res) => res.data,
    staleTime: 10_000,
    refetchInterval: 15_000,
    retry: false,
  })
}

export function findDeviceNode(view: DeviceView | undefined, name: string) {
  return view?.nodes.find((n) => n.node === name)
}
