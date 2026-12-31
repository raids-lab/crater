import { queryOptions } from '@tanstack/react-query'

import { listJobApprovalOrders } from '@/services/api/approvalorder'
import { apiGetJobCreationRestrictions } from '@/services/api/system-config'
import {
  apiAdminGetJobDetail,
  apiJobGetDetail,
  apiJupyterTokenGet,
  apiWebIDETokenGet,
} from '@/services/api/vcjob'

import { REFETCH_INTERVAL } from '@/lib/constants'

export const queryJobCreationRestrictions = queryOptions({
  queryKey: ['system-config', 'job-creation-restrictions'],
  queryFn: () => apiGetJobCreationRestrictions().then((res) => res.data),
})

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

export const queryJobDetail = (jobName: string, isAdmin = false) => {
  const getDetail = isAdmin ? apiAdminGetJobDetail : apiJobGetDetail
  return queryOptions({
    queryKey: ['job', 'detail', jobName, ...(isAdmin ? ['admin'] : [])],
    queryFn: () => getDetail(jobName),
    select: (res) => res.data,
    refetchInterval: REFETCH_INTERVAL,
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
