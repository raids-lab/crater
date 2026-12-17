// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate } from '@tanstack/react-router'
import { Plus } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'

import { ActionBar, useActions } from './actions'
import { Billing, Empty, Health, Notice, Progress, Refresh, Status } from './common'
import { address, deploymentLink } from './model'
import { useCapabilities, useDeployments } from './queries'

export function DeploymentList() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { admin, scope, listOptions, invalidate } = useDeployments()
  const list = useQuery({ ...listOptions, enabled: !!scope, refetchInterval: 15000 })
  const caps = useCapabilities()
  const canCreate = !!caps.data?.canCreate && !caps.isError
  const actions = useActions()
  const [search, setSearch] = useState('')
  const rows = list.data?.filter((d) =>
    [d.name, d.image, d.queue, ...(admin ? [d.userID, d.accountID] : [])]
      .join(' ')
      .toLowerCase()
      .includes(search.trim().toLowerCase())
  )
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-xl font-semibold">{t('navigation.onlineServices')}</h1>
        <div className="flex flex-wrap items-center gap-2">
          <Input
            className="w-52"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder={t('deployments.search')}
            aria-label={t('deployments.search')}
          />
          <Refresh busy={list.isFetching || caps.isFetching} refresh={invalidate} />
          {!admin && (
            <Button
              size="sm"
              disabled={!canCreate}
              onClick={() => navigate({ to: '/portal/deployments/new' })}
            >
              <Plus />
              {t('deployments.create')}
            </Button>
          )}
        </div>
      </div>
      <Billing caps={caps.data} />
      {caps.isError && <Notice warn>{t('deployments.failed')}</Notice>}
      <div className="bg-card overflow-hidden rounded-xl border shadow-sm">
        <Table>
          <TableHeader className="bg-muted/40">
            <TableRow>
              {[
                'name',
                'status',
                'replicas',
                'health',
                'image',
                'endpoints',
                'queue',
                ...(admin ? ['user', 'account'] : []),
                'actions',
              ].map((col) => (
                <TableHead className="px-4" key={col}>
                  {t('deployments.' + col)}
                </TableHead>
              ))}
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows?.map((d) => (
              <TableRow key={d.uid} className="[&>td]:px-4 [&>td]:py-3">
                <TableCell>
                  <Link
                    className="text-primary font-medium hover:underline"
                    {...deploymentLink(d.name, admin)}
                  >
                    {d.name}
                  </Link>
                </TableCell>
                <TableCell>
                  <Status d={d} />
                </TableCell>
                <TableCell>
                  <Progress d={d} />
                </TableCell>
                <TableCell>
                  <Health d={d} />
                </TableCell>
                <TableCell className="max-w-60 truncate" title={d.image}>
                  {d.image}
                </TableCell>
                <TableCell>
                  {d.endpoints?.length
                    ? d.endpoints.map((e) => (
                        <div key={e.name} className="max-w-60 truncate text-xs" title={address(e)}>
                          {t('deployments.' + e.exposure)} · {e.name}:{e.port}
                        </div>
                      ))
                    : t(d.network.ports?.length ? 'deployments.pending' : 'deployments.none')}
                </TableCell>
                <TableCell>{d.queue}</TableCell>
                {admin && (
                  <>
                    <TableCell>{d.userID}</TableCell>
                    <TableCell>{d.accountID}</TableCell>
                  </>
                )}
                <TableCell>
                  <ActionBar menu d={d} actions={actions} canCreate={canCreate} />
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
        {!rows?.length && <Empty loading={list.isPending} failed={list.isError} />}
      </div>
      {actions.dialog}
    </div>
  )
}
