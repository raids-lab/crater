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

import { accountListQueryOptions } from './account-list-scope'
import { type PodQueryScope, podReadPollInterval } from './pod'

const RUNNING_POD_REFRESH_INTERVAL = 3 * REFETCH_INTERVAL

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

export function queryJobPods(jobName: string, status: JobStatus, account?: PodQueryScope) {
  const watchStartup = status === JobStatus.NotStarted || status === JobStatus.Running
  const terminal = status === JobStatus.Terminated || status === JobStatus.MetadataOnly
  const key = ['job', 'detail', jobName, 'pods', account?.scope] as const

  return queryOptions({
    // An in-flight startup request can finish with an older snapshot than the terminal job status.
    ...accountListQueryOptions(
      terminal ? [...key, 'terminal'] : key,
      account?.isCurrentScope ?? (() => true),
      (signal) => apiJobGetPods(jobName, signal, 'caller')
    ),
    select: (response) => [...response.data].sort((a, b) => a.name.localeCompare(b.name)),
    enabled: !!jobName && (!account || !!account.scope),
    retry: false,
    placeholderData: (previous, previousQuery) =>
      previousQuery?.queryKey[2] === jobName && previousQuery.queryKey[4] === account?.scope
        ? previous
        : undefined,
    refetchInterval: (query) => {
      if (!watchStartup) return false
      if (query.state.status === 'error') return podReadPollInterval(query.state)

      const pods = query.state.data?.data
      // An observed running Pod does not tell us whether all replicas have been created.
      if (
        status === JobStatus.Running &&
        pods?.length &&
        pods.every((pod) => pod.phase && pod.phase !== 'Pending')
      ) {
        return RUNNING_POD_REFRESH_INTERVAL
      }
      return REFETCH_INTERVAL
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
