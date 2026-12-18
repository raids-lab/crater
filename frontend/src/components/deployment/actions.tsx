// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { useMutation } from '@tanstack/react-query'
import { Link, useNavigate } from '@tanstack/react-router'
import { Ellipsis, Trash2 } from 'lucide-react'
import { useState } from 'react'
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
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'

import {
  type Deployment,
  apiAdminDeleteDeployment,
  apiDeleteDeployment,
  apiPauseDeployment,
  apiRestartDeployment,
  apiRollbackDeployment,
  apiScaleDeployment,
} from '@/services/api/deployment'
import { assertAccountListScope } from '@/services/query/account-list-scope'

import { Hint, Notice } from './common'
import { deploymentLink, isAdopting, maxInt } from './model'
import { useDeployments } from './queries'

type Action = 'scale' | 'restart' | 'pause' | 'resume' | 'delete' | 'rollback'
type Request = { action: Action; target: Deployment; revision?: number }
export function useActions(detail = false) {
  const { admin, scope, isCurrentScope, invalidate, failure } = useDeployments()
  const navigate = useNavigate()
  const { t } = useTranslation()
  const [request, setRequest] = useState<Request & { scope?: string }>()
  const [value, setValue] = useState('')
  const open = (target: Deployment, action: Action, revision?: number) => {
    setValue(String(target.paused ? 0 : target.replicas))
    setRequest({ target, action, revision, scope })
  }
  const change = useMutation({
    retry: false,
    mutationFn: async ({ action, target, revision }: Request) => {
      assertAccountListScope(isCurrentScope)
      const { name, resourceVersion } = target
      if (action === 'delete')
        await (admin ? apiAdminDeleteDeployment : apiDeleteDeployment)(name, resourceVersion)
      else if (!admin) {
        switch (action) {
          case 'scale':
            await apiScaleDeployment(name, { replicas: Number(value), resourceVersion })
            break
          case 'restart':
            await apiRestartDeployment(name, { resourceVersion })
            break
          case 'pause':
          case 'resume':
            await apiPauseDeployment(name, { paused: action === 'pause', resourceVersion })
            break
          case 'rollback':
            await apiRollbackDeployment(name, { revision: revision!, resourceVersion })
            break
        }
      }
    },
    onSuccess: async (_data, { action, target }) => {
      if (!isCurrentScope()) return
      setRequest(undefined)
      toast.success(t('deployments.done', { name: target.name }))
      if (detail && action === 'delete')
        await navigate({ to: admin ? '/admin/deployments' : '/portal/deployments' })
      await invalidate()
    },
    onError: async (error, { target }) => {
      setRequest(undefined)
      await failure(error, target.name)
    },
  })
  const dialog = () => {
    if (!request || request.scope !== scope) return null
    const { target: d, action, revision } = request
    const scaling = action === 'scale'
    const limit = d.paused ? 0 : d.rolling ? d.replicas : maxInt
    const invalid =
      scaling && (!/^\d+$/.test(value) || Number(value) > limit || Number(value) === d.replicas)
    return (
      <Dialog
        open
        onOpenChange={(next) => {
          if (!next && !change.isPending) setRequest(undefined)
        }}
      >
        <DialogContent showCloseButton={!change.isPending}>
          <DialogHeader>
            <DialogTitle className="break-all">
              {t('deployments.' + action)} · {d.name}
            </DialogTitle>
            <DialogDescription>
              {t('deployments.confirm.' + action, { revision, count: d.replicas })}
            </DialogDescription>
          </DialogHeader>
          {scaling && (
            <>
              <label className="space-y-2 text-sm">
                {t('deployments.replicas')}
                <Input
                  type="number"
                  min={0}
                  max={limit}
                  value={value}
                  disabled={change.isPending || d.paused}
                  onChange={(e) => setValue(e.target.value)}
                />
              </label>
              <Button
                variant="outline"
                disabled={change.isPending || value === '0'}
                onClick={() => setValue('0')}
              >
                {t('deployments.zero')}
              </Button>
              {(d.paused || d.rolling) && (
                <Notice>
                  {t(d.paused ? 'deployments.pausedHint' : 'deployments.rollingHint')}
                </Notice>
              )}
              {value === '0' && <Notice warn>{t('deployments.zeroHint')}</Notice>}
            </>
          )}
          <DialogFooter>
            <Button
              variant="outline"
              disabled={change.isPending}
              onClick={() => setRequest(undefined)}
            >
              {t('deployments.cancel')}
            </Button>
            <Button
              variant={
                action === 'delete' || (scaling && value === '0') ? 'destructive' : 'default'
              }
              disabled={change.isPending || invalid}
              onClick={() => change.mutate(request)}
            >
              {t(change.isPending ? 'deployments.saving' : 'deployments.confirmAction')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    )
  }
  return { open, dialog: dialog(), pending: change.isPending, admin }
}
export type Actions = ReturnType<typeof useActions>

export function ActionBar({
  d,
  actions,
  menu = false,
  canCreate = false,
}: {
  d: Deployment
  actions: Actions
  menu?: boolean
  canCreate?: boolean
}) {
  const { t } = useTranslation()
  const { open, pending, admin } = actions
  const restartBlocked = d.paused || d.rolling
  const adopting = isAdopting(d)
  const edit = (
    <Link to="/portal/deployments/$name/edit" params={{ name: d.name }}>
      {t('deployments.edit')}
    </Link>
  )
  if (menu)
    return (
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            size="icon"
            variant="ghost"
            disabled={pending}
            aria-label={t('deployments.actions')}
          >
            <Ellipsis />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem asChild>
            <Link {...deploymentLink(d.name, admin)}>{t('deployments.details')}</Link>
          </DropdownMenuItem>
          {!admin && (
            <>
              {!adopting && <DropdownMenuItem asChild>{edit}</DropdownMenuItem>}
              {canCreate && (
                <DropdownMenuItem asChild>
                  <Link to="/portal/deployments/new" search={{ clone: d.name }}>
                    {t('deployments.clone')}
                  </Link>
                </DropdownMenuItem>
              )}
              <DropdownMenuItem onSelect={() => open(d, 'scale')}>
                {t('deployments.scale')}
              </DropdownMenuItem>
              <DropdownMenuItem disabled={restartBlocked} onSelect={() => open(d, 'restart')}>
                {t('deployments.restart')}
              </DropdownMenuItem>
              {restartBlocked && (
                <p className="text-muted-foreground max-w-56 px-2 py-1 text-xs">
                  {t(d.paused ? 'deployments.pausedHint' : 'deployments.rollingHint')}
                </p>
              )}
            </>
          )}
          <DropdownMenuItem
            disabled={adopting}
            className="text-destructive"
            onSelect={() => open(d, 'delete')}
          >
            {t('deployments.delete')}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    )
  return (
    <div className="flex flex-wrap items-center gap-2">
      {!admin && (
        <>
          <Button size="sm" disabled={pending} onClick={() => open(d, 'scale')}>
            {t('deployments.scale')}
          </Button>
          {!adopting && (
            <Button size="sm" variant="outline" asChild>
              {edit}
            </Button>
          )}
          <Button
            size="sm"
            variant="outline"
            disabled={pending || restartBlocked}
            onClick={() => open(d, 'restart')}
          >
            {t('deployments.restart')}
          </Button>
          <Button
            size="sm"
            variant="outline"
            disabled={pending}
            onClick={() => open(d, d.paused ? 'resume' : 'pause')}
          >
            {t(d.paused ? 'deployments.resume' : 'deployments.pause')}
          </Button>
          <Hint text={t('deployments.pauseHint')} />
        </>
      )}
      <Button
        size="sm"
        variant="outline"
        className="text-destructive"
        disabled={pending || adopting}
        onClick={() => open(d, 'delete')}
      >
        <Trash2 />
        {t('deployments.delete')}
      </Button>
    </div>
  )
}
