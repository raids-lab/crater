import { useQuery } from '@tanstack/react-query'
import { useAtomValue } from 'jotai'

import { apiGetKthenaInferenceStatus } from '@/services/api/system-config'

import { atomUserContext, atomUserInfo } from '@/utils/store'

export const useInferenceKeys = (admin = false) => {
  const user = useAtomValue(atomUserInfo)
  const account = useAtomValue(atomUserContext)
  const scope = ['kthena/inference-services', admin, user?.id, account?.queue] as const
  return {
    scope,
    list: (shared = false) => [...scope, shared] as const,
    detail: (id?: string) => [...scope, id] as const,
  }
}

export function useInferenceStatus(enabled = true) {
  const user = useAtomValue(atomUserInfo)
  const account = useAtomValue(atomUserContext)
  return useQuery({
    queryKey: ['system-config', 'kthena-inference', user?.id, account?.queue],
    queryFn: () => apiGetKthenaInferenceStatus().then((response) => response.data),
    enabled,
    retry: false,
    staleTime: 30_000,
  })
}
