// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  apiAdminGetDeployment,
  apiAdminListDeployments,
  apiGetDeployment,
  apiGetDeploymentCapabilities,
  apiListDeployments,
} from '@/services/api/deployment'
import { getApiErrorData, markApiErrorHandled } from '@/services/client'
import { accountListQueryOptions } from '@/services/query/account-list-scope'

import { useAccountListScope } from '@/hooks/use-account-list-scope'
import useIsAdmin from '@/hooks/use-admin'

import { showErrorToast } from '@/utils/toast'

import { deploymentError } from './model'
import { detailRefetchInterval } from './rollout'

export function deploymentFailure(error: unknown) {
  const response = getApiErrorData(error)
  return deploymentError(response?.code, response?.data)
}

export function useDeployments() {
  const admin = useIsAdmin()
  const { scope, isCurrentScope } = useAccountListScope()
  const client = useQueryClient()
  const { t } = useTranslation()
  const key = ['deployments', admin, scope] as const
  const listOptions = accountListQueryOptions(
    [...key, 'list'],
    isCurrentScope,
    async () => (await (admin ? apiAdminListDeployments : apiListDeployments)()).data
  )
  const detailOptions = (name: string) => ({
    ...accountListQueryOptions(
      [...key, 'detail', name],
      isCurrentScope,
      async () => (await (admin ? apiAdminGetDeployment : apiGetDeployment)(name)).data
    ),
    refetchInterval: detailRefetchInterval,
  })
  const invalidate = () => client.invalidateQueries({ queryKey: key })
  const failure = async (error: unknown, name: string, creating = false) => {
    if (!isCurrentScope()) return
    const status =
      error && typeof error === 'object' && 'httpStatus' in error ? error.httpStatus : undefined
    const kind = deploymentFailure(error)
    if (kind !== 'other') {
      markApiErrorHandled(error)
      const messages = {
        saved: 'deployments.savedDegraded',
        version: 'deployments.versionConflict',
        host: 'deployments.hostConflict',
        nodePort: 'deployments.nodePortConflict',
        adopting: 'deployments.adopting',
      }
      toast.error(t(messages[kind]), {
        description: kind === 'saved' ? getApiErrorData(error)?.msg : undefined,
        duration: 10000,
      })
      if (kind === 'host' || kind === 'nodePort') return
    } else if (status === 409) {
      const data = getApiErrorData(error)
      markApiErrorHandled(error)
      toast.error(t(creating ? 'deployments.createConflict' : 'deployments.conflict'), {
        description: t('deployments.errorFacts', { status, code: data?.code, message: data?.msg }),
        duration: 10000,
      })
    } else showErrorToast(error)
    if (
      kind === 'saved' ||
      kind === 'version' ||
      kind === 'adopting' ||
      (status === 409 && !creating) ||
      (creating && !status)
    ) {
      // Never replay a write. Resolve ambiguous creates and refresh stale versions with a read.
      await client.cancelQueries({ queryKey: [...key, 'detail', name] })
      const latest = await client
        .fetchQuery({ ...detailOptions(name), staleTime: 0, retry: false })
        .catch((err: unknown) => {
          showErrorToast(err)
          return undefined
        })
      if (creating && latest && kind !== 'saved')
        toast.info(t('deployments.checkCreated', { name }))
      void client.invalidateQueries({ queryKey: [...key, 'list'] })
      void client.invalidateQueries({ queryKey: [...key, 'history', name] })
      return latest
    }
  }
  return { admin, scope, isCurrentScope, key, listOptions, detailOptions, invalidate, failure }
}
export function useCapabilities() {
  const { scope, admin } = useDeployments()
  return useQuery({
    queryKey: ['deployments', admin, scope, 'capabilities'],
    queryFn: async () => (await apiGetDeploymentCapabilities()).data,
    enabled: !admin && !!scope,
    retry: false,
  })
}
