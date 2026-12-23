// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'

import type { DeploymentDetail } from '@/services/api/deployment'
import {
  apiAdminDeletePod,
  apiAdminGetPodDescribe,
  apiDeletePod,
  apiGetPodDescribe,
} from '@/services/api/tool'
import {
  accountListQueryOptions,
  assertAccountListScope,
} from '@/services/query/account-list-scope'

import { Notice } from './common'
import { isAdopting } from './model'
import {
  type PodTarget,
  canPublish,
  initialDescribe,
  nextDescribe,
  podFailure,
} from './pod-describe-state'
import { useDeployments } from './queries'

interface DialogProps {
  target: PodTarget
  close: () => void
}

function describeKey(
  admin: boolean,
  scope: string | undefined,
  namespace: string,
  target: PodTarget
) {
  return [
    'deployments',
    admin,
    scope,
    target.deploymentUID,
    'pod-describe',
    namespace,
    target.name,
    target.podUID,
  ] as const
}

function usePodDescribe(namespace: string, target: PodTarget) {
  const { admin, scope, isCurrentScope } = useDeployments()
  const client = useQueryClient()
  const queryKey = useMemo(
    () => describeKey(admin, scope, namespace, target),
    [admin, scope, namespace, target]
  )
  const generationRef = useRef(0)
  const [state, setState] = useState(initialDescribe)
  const [paused, setPaused] = useState(false)
  const live = !paused && !state.stopped
  // Keep diagnostic text only in the keyed dialog, never in the shared query cache.
  const query = useQuery({
    ...accountListQueryOptions(queryKey, isCurrentScope, async (signal) => {
      const generation = generationRef.current
      const current = () => canPublish(signal, generation, generationRef.current, isCurrentScope)
      try {
        const { data } = await (admin ? apiAdminGetPodDescribe : apiGetPodDescribe)(
          namespace,
          target.name,
          target,
          signal
        )
        if (current()) setState((previous) => nextDescribe(previous, data))
      } catch (error) {
        const failure = podFailure(error)
        if (current()) setState((previous) => nextDescribe(previous, failure))
      }
      return true
    }),
    gcTime: 0,
    retry: false,
    enabled: live,
    refetchInterval: live ? state.delay : false,
    refetchOnWindowFocus: live,
    refetchOnReconnect: live,
  })
  const denied = state.failure === 'denied'
  useLayoutEffect(() => {
    function clear() {
      generationRef.current++
      void client.cancelQueries({ queryKey, exact: true })
      client.removeQueries({ queryKey, exact: true })
    }
    if (denied) clear()
    return clear
  }, [client, queryKey, denied])

  function toggle() {
    generationRef.current++
    void client.cancelQueries({ queryKey, exact: true })
    setPaused(!paused)
  }
  return { state, paused, toggle, query, isCurrentScope }
}

export function DescribePodDialog({
  namespace,
  target,
  close,
}: DialogProps & { namespace: string }) {
  const { t } = useTranslation()
  const { state, paused, toggle, query, isCurrentScope } = usePodDescribe(namespace, target)
  const { snapshot, failure, stopped } = state
  async function copy() {
    if (!snapshot || !isCurrentScope()) return
    try {
      await navigator.clipboard.writeText(snapshot.text)
      if (isCurrentScope()) toast.success(t('deployments.copied'))
    } catch {
      if (isCurrentScope()) toast.error(t('deployments.copyFailed'))
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) close()
      }}
    >
      <DialogContent className="flex h-[85vh] flex-col sm:max-w-[90vw]">
        <DialogHeader>
          <DialogTitle className="break-all">
            {t('deployments.diagnostic.title', { name: target.name })}
          </DialogTitle>
          <DialogDescription>
            {snapshot
              ? t('deployments.diagnostic.updated', {
                  time: new Date(snapshot.fetchedAt).toLocaleString(),
                })
              : !failure && t('deployments.loading')}
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-wrap gap-2">
          <Button variant="outline" disabled={stopped} onClick={toggle}>
            {t(paused ? 'deployments.diagnostic.resume' : 'deployments.diagnostic.pause')}
          </Button>
          <Button
            variant="outline"
            disabled={stopped || query.isFetching}
            onClick={() => void query.refetch()}
          >
            {t('deployments.refresh')}
          </Button>
          <Button disabled={!snapshot} onClick={() => void copy()}>
            {t('deployments.copy')}
          </Button>
        </div>
        {failure && (
          <Notice warn>
            {t('deployments.diagnostic.' + (failure === 'unconfirmed' ? 'retrying' : failure))}
          </Notice>
        )}
        {snapshot?.eventsUnavailable && (
          <Notice warn>{t('deployments.diagnostic.eventsUnavailable')}</Notice>
        )}
        {snapshot?.eventsIncomplete && (
          <Notice warn>{t('deployments.diagnostic.eventsIncomplete')}</Notice>
        )}
        {snapshot?.eventsTruncated && (
          <Notice>{t('deployments.diagnostic.eventsTruncated')}</Notice>
        )}
        {snapshot && (
          <pre className="bg-muted min-h-0 flex-1 overflow-auto rounded-md p-4 text-xs leading-5">
            {snapshot.text}
          </pre>
        )}
      </DialogContent>
    </Dialog>
  )
}

export function DeletePodDialog({
  service,
  target,
  close,
}: DialogProps & { service: DeploymentDetail }) {
  const { t } = useTranslation()
  const { admin, scope, key, isCurrentScope } = useDeployments()
  const client = useQueryClient()
  const request = useRef<AbortController | null>(null)
  useLayoutEffect(() => () => request.current?.abort(), [])
  function refresh() {
    void client.invalidateQueries({ queryKey: [...key, 'detail', service.name], exact: true })
    void client.invalidateQueries({ queryKey: [...key, 'list'], exact: true })
  }
  const deletion = useMutation({
    retry: false,
    networkMode: 'always',
    mutationFn: async () => {
      assertAccountListScope(isCurrentScope)
      request.current = new AbortController()
      return (admin ? apiAdminDeletePod : apiDeletePod)(
        service.namespace,
        target.name,
        target,
        request.current.signal
      )
    },
    onSuccess: ({ data }) => {
      if (!isCurrentScope() || request.current?.signal.aborted) return
      toast.success(
        t(
          data.alreadyTerminating
            ? 'deployments.diagnostic.terminating'
            : 'deployments.diagnostic.accepted'
        )
      )
      refresh()
      void client.refetchQueries({
        queryKey: describeKey(admin, scope, service.namespace, target),
        type: 'active',
        exact: true,
        predicate: (query) => !query.isDisabled(),
      })
      close()
    },
    onError: (error) => {
      if (!isCurrentScope() || request.current?.signal.aborted) return
      const reason = podFailure(error)
      if (reason === 'aborted') return
      toast.error(t('deployments.diagnostic.' + reason))
      if (['identityMismatch', 'unconfirmed', 'notFound', 'invalid', 'adopting'].includes(reason))
        refresh()
      close()
    },
  })
  const info = service.podInfo?.[target.name]
  const eligible =
    info?.uid === target.podUID && info.deletable && !info.deleting && !isAdopting(service)
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !deletion.isPending) close()
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle className="break-all">
            {t('deployments.diagnostic.deleteTitle', { name: target.name })}
          </DialogTitle>
          <DialogDescription>{t('deployments.diagnostic.risk')}</DialogDescription>
        </DialogHeader>
        {!eligible && <Notice warn>{t('deployments.diagnostic.identityMismatch')}</Notice>}
        <DialogFooter>
          <Button variant="outline" disabled={deletion.isPending} onClick={close}>
            {t('deployments.cancel')}
          </Button>
          <Button
            variant="destructive"
            disabled={deletion.isPending || !eligible}
            onClick={() => deletion.mutate()}
          >
            {t('deployments.delete')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
