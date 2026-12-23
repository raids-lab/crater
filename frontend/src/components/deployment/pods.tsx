// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { useQuery } from '@tanstack/react-query'
import { useAtomValue } from 'jotai'
import { GaugeIcon, Trash2 } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Sheet, SheetContent, SheetHeader, SheetTitle } from '@/components/ui/sheet'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'

import { LogCard } from '@/components/codeblock/log-dialog'
import { TerminalCard } from '@/components/codeblock/terminal-dialog'
import { TimeDistance } from '@/components/custom/time-distance'
import GrafanaIframe from '@/components/layout/embed/grafana-iframe'

import type { DeploymentDetail } from '@/services/api/deployment'
import { type ContainerInfo, apiGetPodContainers, apiGetPodEvents } from '@/services/api/tool'

import { configGrafanaJobAtom } from '@/utils/store/config'

import { Empty, Hint, Notice, Section } from './common'
import { isAdopting } from './model'
import type { PodTarget } from './pod-describe-state'
import { useDeployments } from './queries'
import { podRows } from './rollout'

function PodMonitor({ d, node, name }: { d: DeploymentDetail; node?: string; name: string }) {
  const { t } = useTranslation()
  const grafanaJob = useAtomValue(configGrafanaJobAtom)
  const [open, setOpen] = useState(false)
  if (!grafanaJob.pod) return null
  return (
    <>
      <Hint text={node ? undefined : t('deployments.unscheduled')}>
        <span className="inline-flex py-1" tabIndex={node ? undefined : 0}>
          <Button variant="outline" size="sm" disabled={!node} onClick={() => setOpen(true)}>
            <GaugeIcon />
            {t('deployments.monitor')}
          </Button>
        </span>
      </Hint>
      <Sheet open={open} onOpenChange={setOpen}>
        <SheetContent className="sm:max-w-4xl">
          <SheetHeader>
            <SheetTitle>
              {t('deployments.monitor')} · {name}
            </SheetTitle>
          </SheetHeader>
          <div className="min-h-0 flex-1 px-4 pb-4">
            {node && (
              <GrafanaIframe
                baseSrc={`${grafanaJob.pod}?orgId=1&refresh=5s&var-namespace=${encodeURIComponent(d.namespace)}&var-node_name=${encodeURIComponent(node)}&var-pod_name=${encodeURIComponent(name)}&var-gpu=All&from=now-15m&to=now`}
              />
            )}
          </div>
        </SheetContent>
      </Sheet>
    </>
  )
}

const podColors = {
  Terminating: 'bg-muted text-muted-foreground',
  Pending: 'bg-blue-500/10 text-blue-700 dark:text-blue-400',
  Ready: 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-400',
  NotReady: 'bg-amber-500/10 text-amber-700 dark:text-amber-400',
  Running: 'bg-muted text-muted-foreground',
  Unknown: 'bg-muted text-muted-foreground',
}

interface PodActions {
  describe: (target: PodTarget) => void
  remove: (target: PodTarget) => void
  deleting: boolean
}

function Pod({
  d,
  row: { name, info, status },
  mixed,
  describe,
  remove,
  deleting,
}: PodActions & {
  d: DeploymentDetail
  row: ReturnType<typeof podRows>['rows'][number]
  mixed: boolean
}) {
  const { admin, key } = useDeployments()
  const { t } = useTranslation()
  const { namespace, uid } = d
  const containers = useQuery({
    queryKey: [...key, 'containers', uid, namespace, name, info?.uid],
    queryFn: async () =>
      (await apiGetPodContainers(namespace, name)).data.containers.filter((c) => !!c.name),
    retry: false,
    refetchInterval: 15000,
  })
  const [view, setView] = useState<{ container: ContainerInfo; terminal: boolean }>()
  const target = useMemo(() => ({ namespace, name }), [namespace, name])
  const identity =
    info?.uid && uid && namespace ? { name, podUID: info.uid, deploymentUID: uid } : undefined
  return (
    <TableRow>
      <TableCell className="max-w-72 whitespace-normal">
        <div className="flex items-center gap-2">
          {info?.describable && identity ? (
            <button
              type="button"
              className="text-primary cursor-pointer text-left font-mono text-xs break-all underline-offset-4 hover:underline"
              onClick={() => describe(identity)}
            >
              {name}
            </button>
          ) : (
            <span className="font-mono text-xs break-all">{name}</span>
          )}
          {mixed && info?.isCurrent !== undefined && (
            <Badge
              variant={info.isCurrent ? 'secondary' : 'outline'}
              className="px-1.5 font-normal"
            >
              {t(info.isCurrent ? 'deployments.newVersion' : 'deployments.oldVersion')}
            </Badge>
          )}
        </div>
      </TableCell>
      <TableCell>
        <Badge variant="outline" className={podColors[status]}>
          {t('deployments.phase.' + status)}
        </Badge>
      </TableCell>
      <TableCell className="text-muted-foreground">
        {info?.createdAt ? <TimeDistance date={info.createdAt} /> : t('deployments.none')}
      </TableCell>
      <TableCell>{containers.data?.find((c) => c.node)?.node || t('deployments.none')}</TableCell>
      <TableCell>
        {containers.data?.length ? (
          containers.data.map((c) => (
            <div key={c.name} className="flex flex-wrap items-center gap-2 py-1">
              <span className="min-w-24 font-mono">{c.name}</span>
              <span className="text-muted-foreground mr-auto text-xs">
                {c.state.waiting?.reason || c.state.terminated?.reason}{' '}
                {t('deployments.restarts', { count: c.restartCount })}
              </span>
              <Button
                variant="outline"
                size="sm"
                disabled={!!c.state.waiting}
                onClick={() => setView({ container: c, terminal: false })}
              >
                {t('deployments.log')}
              </Button>
              {!admin && (
                <>
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={!c.state.running}
                    onClick={() => setView({ container: c, terminal: true })}
                  >
                    {t('deployments.terminal')}
                  </Button>
                  <Hint text={t('deployments.shellHint')} />
                </>
              )}
            </div>
          ))
        ) : (
          <Empty loading={containers.isPending} failed={containers.isError} />
        )}
      </TableCell>
      <TableCell>
        <div className="flex flex-wrap items-center gap-2">
          <PodMonitor d={d} node={containers.data?.find((c) => c.node)?.node} name={name} />
          {identity && info?.describable && (
            <Button
              size="sm"
              variant="outline"
              className="text-destructive"
              disabled={!info.deletable || status === 'Terminating' || isAdopting(d) || deleting}
              onClick={() => remove(identity)}
            >
              <Trash2 />
              {t('deployments.delete')}
            </Button>
          )}
        </div>
        {view && (
          <Dialog
            open
            onOpenChange={(open) => {
              if (!open) setView(undefined)
            }}
          >
            <DialogContent
              className="flex h-[85vh] flex-col sm:max-w-[90vw]"
              onEscapeKeyDown={(e) => {
                if (view.terminal) e.preventDefault()
              }}
            >
              <DialogHeader>
                <DialogTitle className="break-all">
                  {t(view.terminal ? 'deployments.terminal' : 'deployments.log')} · {name} /{' '}
                  {view.container.name}
                </DialogTitle>
                <DialogDescription>
                  {view.terminal ? t('deployments.shellHint') : view.container.image}
                </DialogDescription>
              </DialogHeader>
              <div className="grid min-h-0 flex-1 grid-cols-1 grid-rows-1 [&>*]:col-span-1">
                {view.terminal ? (
                  !admin && (
                    <TerminalCard namespacedName={target} selectedContainer={view.container} />
                  )
                ) : (
                  <LogCard namespacedName={target} selectedContainer={view.container} />
                )}
              </div>
            </DialogContent>
          </Dialog>
        )}
      </TableCell>
    </TableRow>
  )
}
export function Pods({ d, ...actions }: { d: DeploymentDetail } & PodActions) {
  const { t } = useTranslation()
  const { rows, mixed } = podRows(d)
  if (!rows.length) return <Empty />
  return (
    <Table>
      <TableHeader>
        <TableRow>
          {['pod', 'status', 'createdAt', 'node', 'containers', 'actions'].map((k) => (
            <TableHead key={k}>{t('deployments.' + k)}</TableHead>
          ))}
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((row) => (
          <Pod d={d} row={row} mixed={mixed} key={row.info?.uid || row.name} {...actions} />
        ))}
      </TableBody>
    </Table>
  )
}

function PodEvents({ name, namespace }: { name: string; namespace: string }) {
  const { key } = useDeployments()
  const events = useQuery({
    queryKey: [...key, 'events', namespace, name],
    queryFn: async () => (await apiGetPodEvents(namespace, name)).data,
    retry: false,
  })
  return (
    <Section title={name}>
      {events.data?.length ? (
        events.data.map((e, i) => (
          <div key={e.metadata?.uid ?? i} className="space-y-1 text-sm">
            <div className="font-medium">
              {e.type} · {e.reason} ·{' '}
              {e.lastTimestamp || e.eventTime || e.metadata?.creationTimestamp}
            </div>
            <p className="text-muted-foreground break-all">{e.message}</p>
          </div>
        ))
      ) : (
        <Empty loading={events.isPending} failed={events.isError} />
      )}
    </Section>
  )
}
export function Events({ d }: { d: DeploymentDetail }) {
  const { t } = useTranslation()
  return (
    <div className="space-y-3">
      <Section title={t('deployments.serviceEvents')}>
        {d.reason && <Notice warn>{d.reason}</Notice>}
        {d.events?.length ? (
          [...d.events]
            .sort((a, b) => b.time.localeCompare(a.time))
            .map((e, i) => (
              <div key={i} className="text-sm">
                {e.time} · {e.type} · {e.reason} × {e.count}
              </div>
            ))
        ) : (
          <Empty failed={d.eventsUnavailable} />
        )}
      </Section>
      {d.pods.map((name) => (
        <PodEvents name={name} namespace={d.namespace} key={name} />
      ))}
    </div>
  )
}
