// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { useQuery } from '@tanstack/react-query'
import { Copy, ExternalLink } from 'lucide-react'
import { Children, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { useCopyToClipboard } from 'usehooks-ts'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import {
  type DeploymentDetail,
  type Endpoint,
  apiListDeploymentRevisions,
} from '@/services/api/deployment'

import { ActionBar, type Actions, useActions } from './actions'
import { Empty, Health, Hint, Notice, Progress, Refresh, Section, Status } from './common'
import { address, probeDefaults, probes, timings } from './model'
import { Events, Pods } from './pods'
import { useDeployments } from './queries'

function Entry({ endpoint: e }: { endpoint: Endpoint }) {
  const { t } = useTranslation()
  const [, copy] = useCopyToClipboard()
  const url = address(e)
  return (
    <div className="flex flex-wrap items-center justify-between gap-2 border-b pb-3 text-sm last:border-0 last:pb-0">
      <div>
        <div className="flex items-center gap-2 font-medium">
          {e.name}:{e.port}
          <Badge variant="outline">{t('deployments.' + e.exposure)}</Badge>
        </div>
        <div className="text-muted-foreground mt-1 break-all">
          {t('deployments.serviceName', { name: e.service })}
        </div>
      </div>
      {url ? (
        <div className="flex min-w-0 items-center gap-2 break-all">
          {e.exposure === 'Ingress' ? (
            <a
              href={url}
              className="text-primary hover:underline"
              target="_blank"
              rel="noopener noreferrer"
            >
              {url} <ExternalLink className="inline size-4" />
            </a>
          ) : (
            <code>{url}</code>
          )}
          <Button
            variant="ghost"
            size="icon"
            aria-label={t('deployments.copy')}
            onClick={async () => {
              if (await copy(url)) toast.success(t('deployments.copied'))
              else toast.error(t('deployments.copyFailed'))
            }}
          >
            <Copy />
          </Button>
        </div>
      ) : (
        <span>{t('deployments.pending')}</span>
      )}
    </div>
  )
}
function History({ d, actions }: { d: DeploymentDetail; actions: Actions }) {
  const { t } = useTranslation()
  const { key, admin } = useDeployments()
  const { name, uid } = d
  const history = useQuery({
    queryKey: [...key, 'history', name, uid, d.currentRevision],
    queryFn: async () => (await apiListDeploymentRevisions(name)).data,
    enabled: !admin,
    retry: false,
  })
  const rows = admin ? d.revisions : history.data
  if (!rows?.length) return <Empty loading={!admin && history.isPending} failed={history.isError} />
  return (
    <>
      {!admin && d.paused && <Notice>{t('deployments.pausedHint')}</Notice>}
      <Table>
        <TableHeader>
          <TableRow>
            {['revision', 'replicaSet', 'image', ...(admin ? [] : ['actions'])].map((k) => (
              <TableHead key={k}>{t('deployments.' + k)}</TableHead>
            ))}
          </TableRow>
        </TableHeader>
        <TableBody>
          {[...rows]
            .sort((a, b) => b.revision - a.revision)
            .map((r) => (
              <TableRow key={r.name}>
                <TableCell>
                  {r.revision}{' '}
                  {r.revision === d.currentRevision && <Badge>{t('deployments.current')}</Badge>}
                </TableCell>
                <TableCell>{r.name}</TableCell>
                <TableCell className="break-all whitespace-normal">{r.image}</TableCell>
                {!admin && (
                  <TableCell>
                    {r.revision !== d.currentRevision && (
                      <div className="flex items-center gap-2">
                        <Button
                          size="sm"
                          variant="outline"
                          disabled={actions.pending || d.paused || !d.currentRevision}
                          onClick={() => actions.open(d, 'rollback', r.revision)}
                        >
                          {t('deployments.rollback')}
                        </Button>
                        <Hint text={t('deployments.rollbackHint')} />
                      </div>
                    )}
                  </TableCell>
                )}
              </TableRow>
            ))}
        </TableBody>
      </Table>
    </>
  )
}
function Item({ label, children }: { label: string; children: ReactNode }) {
  const { t } = useTranslation()
  return (
    <div className="min-w-0 space-y-1 text-sm">
      <dt className="text-muted-foreground text-xs">{t('deployments.' + label)}</dt>
      <dd className="break-all">
        {Children.toArray(children).some((v) => v !== '') ? children : t('deployments.none')}
      </dd>
    </div>
  )
}
function Config({ d }: { d: DeploymentDetail }) {
  const { t } = useTranslation()
  const tpl = d.template
  const s = d.strategy
  if (!tpl) return <Empty failed />
  return (
    <Section title={t('deployments.config')}>
      <dl className="grid gap-5 sm:grid-cols-2 lg:grid-cols-3">
        <Item label="resources">
          {Object.entries(tpl.resources).map(([k, v]) => (
            <div key={k}>
              {k} · {v}
            </div>
          ))}
        </Item>
        <Item label="haMode">{t('deployments.' + (tpl.haMode ?? 'preferred'))}</Item>
        <Item label="strategy">
          {t('deployments.' + s.type)}
          {s.type === 'RollingUpdate' && (
            <div>
              {t('deployments.surge')} {s.maxSurge} · {t('deployments.unavailable')}{' '}
              {s.maxUnavailable}
            </div>
          )}
        </Item>
        <Item label="network">
          {d.network.ports?.map((p) => (
            <div key={p.name}>
              {p.name}:{p.port} · {t('deployments.' + p.exposure)}
            </div>
          ))}
          {t('deployments.pdb')} · {t(d.network.pdb ? 'deployments.on' : 'deployments.off')}
        </Item>
        <Item label="mounts">
          {tpl.volumeMounts?.map((m) => (
            <div key={m.mountPath}>
              {m.type === 1 ? m.subPath : t('deployments.dataset', { id: m.datasetID })} →{' '}
              {m.mountPath}
            </div>
          ))}
        </Item>
        <Item label="nodeSelector">
          {Object.entries(tpl.nodeSelector ?? {}).map(([k, v]) => (
            <div key={k}>
              {k} = {v}
            </div>
          ))}
          {tpl.archs?.join(', ')}
        </Item>
        <Item label="commandMode">
          {t(tpl.commandMode === 'custom' ? 'deployments.custom' : 'deployments.imageMode')}
          {tpl.command && (
            <pre className="whitespace-pre-wrap">
              {JSON.stringify([...tpl.command, ...(tpl.args ?? [])])}
            </pre>
          )}
        </Item>
        <Item label="script">
          {t(tpl.useCraterStartScript ? 'deployments.on' : 'deployments.off')}
        </Item>
        <Item label="grace">{String(tpl.terminationGracePeriodSeconds ?? 30)}</Item>
        <Item label="env">{tpl.env?.map((e) => e.name).join(', ')}</Item>
        {probes.map((k) => {
          const p = tpl[k]
          return (
            <Item key={k} label={k}>
              {p ? (
                <>
                  {t('deployments.' + p.type)} · {p.port} {p.path}
                  {timings.map((field) => (
                    <div key={field}>
                      {t('deployments.' + field)} · {probeDefaults(p)[field]}
                    </div>
                  ))}
                </>
              ) : (
                t('deployments.off')
              )}
            </Item>
          )
        })}
      </dl>
    </Section>
  )
}
export function DeploymentPage({ name }: { name: string }) {
  const { t } = useTranslation()
  const { admin, scope, detailOptions, invalidate } = useDeployments()
  const actions = useActions(true)
  const detail = useQuery({
    ...detailOptions(name),
    enabled: !!scope,
    refetchInterval: 10000,
    retry: false,
  })
  const d = detail.data
  const refresh = <Refresh busy={detail.isFetching} refresh={invalidate} />
  if (!d)
    return (
      <>
        {refresh}
        <Empty loading={detail.isPending} failed={detail.isError} />
      </>
    )
  return (
    <div className="space-y-4" key={d.uid}>
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-3">
          <h1 className="text-xl font-semibold break-all">{name}</h1>
          <Status d={d} />
          {refresh}
        </div>
        <ActionBar d={d} actions={actions} />
      </header>
      {detail.isError && <Notice warn>{t('deployments.failed')}</Notice>}
      {!admin && (d.paused || d.rolling) && (
        <Notice>{t(d.paused ? 'deployments.pausedHint' : 'deployments.rollingHint')}</Notice>
      )}
      <dl className="bg-card grid grid-cols-2 gap-5 rounded-xl border p-5 shadow-sm md:grid-cols-3 xl:grid-cols-5">
        <Item label="replicas">
          <Progress d={d} detail />
        </Item>
        <Item label="instance">{d.instanceId}</Item>
        <Item label="queue">{d.queue}</Item>
        <Item label="image">{d.image}</Item>
        <Item label="health">
          <Health d={d} />
          {d.reason && <div className="text-destructive">{d.reason}</div>}
        </Item>
        {d.template && (
          <div className="col-span-full border-t pt-3">
            <Item label="perReplica">
              <div className="flex flex-wrap gap-x-4 gap-y-1 font-mono text-xs">
                {Object.entries(d.template.resources).map(([key, value]) => (
                  <span key={key}>
                    {key}={value}
                  </span>
                ))}
              </div>
            </Item>
          </div>
        )}
        {admin && (
          <>
            <Item label="user">{d.userID}</Item>
            <Item label="account">{d.accountID}</Item>
          </>
        )}
      </dl>
      <Section title={t('deployments.endpoints')}>
        {d.endpoints?.length ? (
          d.endpoints.map((e) => <Entry endpoint={e} key={e.name} />)
        ) : (
          <p className="text-muted-foreground text-sm">
            {t(d.network.ports?.length ? 'deployments.pending' : 'deployments.none')}
          </p>
        )}
      </Section>
      <Tabs defaultValue="pods" className="gap-4">
        <TabsList className="h-auto max-w-full flex-wrap">
          {['pods', 'history', 'events', 'config'].map((tab) => (
            <TabsTrigger value={tab} key={tab}>
              {t('deployments.' + tab)}
            </TabsTrigger>
          ))}
        </TabsList>
        <TabsContent value="pods" className="bg-card rounded-xl border p-3">
          <Pods d={d} />
        </TabsContent>
        <TabsContent value="history" className="bg-card space-y-3 rounded-xl border p-3">
          <History d={d} actions={actions} />
        </TabsContent>
        <TabsContent value="events">
          <Events d={d} />
        </TabsContent>
        <TabsContent value="config">
          <Config d={d} />
        </TabsContent>
      </Tabs>
      {actions.dialog}
    </div>
  )
}
