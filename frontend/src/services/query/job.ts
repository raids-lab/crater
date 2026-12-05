import { queryOptions } from '@tanstack/react-query'

import { listJobApprovalOrders } from '@/services/api/approvalorder'
import {
  JobStatus,
  apiJobGetDetail,
  apiJobGetPods,
  apiJupyterTokenGet,
  apiWebIDETokenGet,
} from '@/services/api/vcjob'

import { REFETCH_INTERVAL } from '@/lib/constants'

export const queryJupyterToken = (name: string) =>
  queryOptions({
    queryKey: ['ingress', 'jupyter', name],
    queryFn: () => apiJupyterTokenGet(name),
    select: (data) => data.data,
    enabled: !!name,
  })

export const queryWebIDEToken = (name: string) =>
  queryOptions({
    queryKey: ['ingress', 'webide', name],
    queryFn: () => apiWebIDETokenGet(name),
    select: (data) => data.data,
    enabled: !!name,
  })

export const queryJobDetail = (jobName: string) =>
  queryOptions({
    queryKey: ['job', 'detail', jobName],
    queryFn: () => apiJobGetDetail(jobName),
    select: (res) => res.data,
    refetchInterval: REFETCH_INTERVAL,
  })

export function queryJobPods(jobName: string, status: JobStatus) {
  const watchStartup = status === JobStatus.NotStarted || status === JobStatus.Running
  const terminal = status === JobStatus.Terminated || status === JobStatus.MetadataOnly
  const key = ['job', 'detail', jobName, 'pods'] as const

  return queryOptions({
    // An in-flight startup request can finish with an older snapshot than the terminal job status.
    queryKey: terminal ? ([...key, 'terminal'] as const) : key,
    queryFn: ({ queryKey: [, , name], signal }) => apiJobGetPods(name, signal),
    select: (response) => [...response.data].sort((a, b) => a.name.localeCompare(b.name)),
    enabled: !!jobName,
    placeholderData: (previous, previousQuery) =>
      previousQuery?.queryKey[2] === jobName ? previous : undefined,
    refetchInterval: (query) => {
      if (!watchStartup) return false
      const pods = query.state.data?.data
      return query.state.status === 'error' ||
        !pods?.length ||
        pods.some((pod) => !pod.phase || pod.phase === 'Pending')
        ? REFETCH_INTERVAL
        : false
    },
  })
}

export const queryJobApprovalOrders = (
  jobName: string | undefined,
  { includeWithdrawn = false }: { includeWithdrawn?: boolean } = {}
) =>
  queryOptions({
    queryKey: ['approvalorders', 'byName', jobName, { includeWithdrawn }],
    queryFn: () => listJobApprovalOrders(jobName!, includeWithdrawn),
    select: (res) => res.data,
    enabled: !!jobName,
  })
