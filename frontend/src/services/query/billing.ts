import { queryOptions } from '@tanstack/react-query'

import { apiGetBillingStatus } from '@/services/api/system-config'

export const billingStatusQueryOptions = () =>
  queryOptions({
    queryKey: ['system-config', 'billing-status'],
    queryFn: () => apiGetBillingStatus().then((res) => res.data),
    staleTime: 60_000,
  })
