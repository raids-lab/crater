import { queryOptions } from '@tanstack/react-query'

import { apiAdminGetBillingStatus, apiGetBillingStatus } from '@/services/api/system-config'

export const billingStatusQueryOptions = (isAdmin = false) => {
  const getStatus = isAdmin ? apiAdminGetBillingStatus : apiGetBillingStatus
  return queryOptions({
    queryKey: isAdmin
      ? ['admin', 'system-config', 'billing-status']
      : ['system-config', 'billing-status'],
    queryFn: () => getStatus().then((res) => res.data),
    staleTime: 60_000,
  })
}
