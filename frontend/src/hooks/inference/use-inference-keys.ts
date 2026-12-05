import { useQuery } from '@tanstack/react-query'
import { useAtomValue } from 'jotai'

import { apiGetKthenaInferenceStatus } from '@/services/api/system-config'

import { atomUserContext, atomUserInfo } from '@/utils/store'

export const useInferenceKeys = () => {
  const user = useAtomValue(atomUserInfo)
  const account = useAtomValue(atomUserContext)
  const scope = ['kthena/inference-services', user?.id, account?.queue] as const
  return { scope, detail: (name?: string) => [...scope, name] as const }
}

export function useInferenceStatus() {
  const user = useAtomValue(atomUserInfo)
  const account = useAtomValue(atomUserContext)
  return useQuery({
    queryKey: ['system-config', 'kthena-inference', user?.id, account?.queue],
    queryFn: () => apiGetKthenaInferenceStatus().then((response) => response.data),
    retry: false,
    staleTime: 30_000,
  })
}
