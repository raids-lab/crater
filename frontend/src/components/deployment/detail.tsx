// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { useQuery } from '@tanstack/react-query'
import { useAtomValue } from 'jotai'
import {
  ActivityIcon,
  BoxesIcon,
  ContainerIcon,
  CpuIcon,
  EthernetPort,
  FingerprintIcon,
  GaugeIcon,
  GpuIcon,
  HeartPulseIcon,
  HistoryIcon,
  ListTreeIcon,
  Settings2Icon,
  UserIcon,
  UsersIcon,
} from 'lucide-react'
import { Children, type ReactNode, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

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

import ResourceBadges from '@/components/badge/resource-badges'
import DetailPage from '@/components/layout/detail-page'
import GrafanaIframe from '@/components/layout/embed/grafana-iframe'
import PageTitle from '@/components/layout/page-title'

import { type DeploymentDetail, apiListDeploymentRevisions } from '@/services/api/deployment'

import { configGrafanaJobAtom } from '@/utils/store/config'

import { ActionBar, type Actions, useActions } from './actions'
import { Empty, Health, Hint, Notice, Progress, Refresh, Section, Status } from './common'
import { hasGpu, isAdopting, probeDefaults, probes, timings } from './model'
import { EndpointAddress, NetworkDialog } from './network-dialog'
import type { PodTarget } from './pod-describe-state'
import { DeletePodDialog, DescribePodDialog } from './pod-dialogs'
import { Events, Pods } from './pods'
import { useDeployments } from './queries'
import { rolloutNotice } from './rollout'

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
      <dt className="text-muted-foreground text-xs">{label}</dt>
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
        <Item label={t('deployments.resources')}>
          {Object.entries(tpl.resources).map(([k, v]) => (
            <div key={k}>
              {k} · {v}
            </div>
          ))}
        </Item>
        <Item label={t('deployments.haMode')}>
          {t('deployments.' + (tpl.haMode ?? 'preferred'))}
        </Item>
        <Item label={t('deployments.strategy')}>
          {t('deployments.' + s.type)}
          {s.type === 'RollingUpdate' && (
            <div>
              {t('deployments.surge')} {s.maxSurge} · {t('deployments.unavailable')}{' '}
              {s.maxUnavailable}
            </div>
          )}
        </Item>
        <Item label={t('deployments.network')}>
          {d.network.ports?.map((p) => (
            <div key={p.name}>
              {p.name}:{p.port} · {t('deployments.' + p.exposure)}
              {p.host && <span> · {p.host}</span>}
              {p.nodePort && <span> · {p.nodePort}</span>}
            </div>
          ))}
          {t('deployments.pdb')} · {t(d.network.pdb ? 'deployments.on' : 'deployments.off')}
        </Item>
        <Item label={t('deployments.shmSize')}>{tpl.shmSize}</Item>
        <Item label={t('deployments.mounts')}>
          {tpl.volumeMounts?.map((m) => (
            <div key={m.mountPath}>
              {m.type === 1 ? m.subPath : t('deployments.dataset', { id: m.datasetID })} →{' '}
              {m.mountPath}
            </div>
          ))}
        </Item>
        <Item label={t('deployments.nodeSelector')}>
          {Object.entries(tpl.nodeSelector ?? {}).map(([k, v]) => (
            <div key={k}>
              {k} = {v}
            </div>
          ))}
          {tpl.archs?.join(', ')}
        </Item>
        <Item label={t('deployments.commandMode')}>
          {t(tpl.commandMode === 'custom' ? 'deployments.custom' : 'deployments.imageMode')}
          {tpl.command && (
            <pre className="whitespace-pre-wrap">
              {JSON.stringify([...tpl.command, ...(tpl.args ?? [])])}
            </pre>
          )}
        </Item>
        <Item label={t('deployments.script')}>
          {t(tpl.useCraterStartScript ? 'deployments.on' : 'deployments.off')}
        </Item>
        <Item label={t('deployments.grace')}>
          {String(tpl.terminationGracePeriodSeconds ?? 30)}
        </Item>
        <Item label={t('deployments.env')}>{tpl.env?.map((e) => e.name).join(', ')}</Item>
        {probes.map((k) => {
          const p = tpl[k]
          return (
            <Item key={k} label={t('deployments.' + k)}>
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
  const { admin, scope, detailOptions, invalidate } = useDeployments()
  const detail = useQuery({
    ...detailOptions(name),
    enabled: !!scope,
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
    <ServiceDetail
      key={JSON.stringify([scope, admin, name, d.uid])}
      d={d}
      refresh={refresh}
      failed={detail.isError}
    />
  )
}

function ServiceDetail({
  d,
  refresh,
  failed,
}: {
  d: DeploymentDetail
  refresh: ReactNode
  failed: boolean
}) {
  const { t } = useTranslation()
  const { admin } = useDeployments()
  const actions = useActions(true)
  const grafanaJob = useAtomValue(configGrafanaJobAtom)
  const [currentTab, setCurrentTab] = useState('pods')
  const [managing, setManaging] = useState(false)
  const [describeTarget, setDescribeTarget] = useState<PodTarget>()
  const [deleteTarget, setDeleteTarget] = useState<PodTarget>()
  const adopting = isAdopting(d)
  const notice = d.paused ? !admin && t('deployments.pausedHint') : rolloutNotice(d, t)
  const editable = !admin && !adopting
  const gpu = !!grafanaJob.nvidia && hasGpu(d)
  const hiddenTab = (currentTab === 'gpu' && !gpu) || (currentTab === 'basic' && !grafanaJob.basic)
  useEffect(() => {
    if (hiddenTab) setCurrentTab('pods')
  }, [hiddenTab])
  useEffect(() => {
    if (!editable) setManaging(false)
  }, [editable])

  const monitor = (url: string) =>
    d.replicas === 0 && !d.pods.length ? (
      <div className="text-muted-foreground flex h-full flex-col items-center justify-center gap-3 text-sm">
        <GaugeIcon className="size-8" />
        {t('deployments.noMonitor')}
      </div>
    ) : (
      <GrafanaIframe
        baseSrc={`${url}?var-workload_kind=Deployment&var-namespace=${encodeURIComponent(d.namespace)}&var-job=${encodeURIComponent(d.name)}&from=now-1h&to=now`}
      />
    )
  const accessButton = (label: string) =>
    editable && (
      <Button size="sm" variant="outline" onClick={() => setManaging(true)}>
        <EthernetPort />
        {label}
      </Button>
    )
  const ports = d.network.ports ?? []
  return (
    <>
      <DetailPage
        currentTab={hiddenTab ? 'pods' : currentTab}
        setCurrentTab={setCurrentTab}
        header={
          <>
            <PageTitle
              wrapActions
              title={d.name}
              description={d.instanceId}
              descriptionCopiable
              tipComponent={
                <div className="flex shrink-0 items-center gap-2 text-sm font-normal">
                  <Status d={d} />
                  <Badge variant="outline">
                    <Health d={d} />
                  </Badge>
                  {refresh}
                </div>
              }
            >
              <div className="flex flex-wrap items-center gap-2">
                {accessButton(t('deployments.externalAccess'))}
                <ActionBar d={d} actions={actions} />
              </div>
            </PageTitle>
            {failed && <Notice warn>{t('deployments.failed')}</Notice>}
            {adopting && <Notice>{t('deployments.adopting')}</Notice>}
            {notice && <Notice>{notice}</Notice>}
          </>
        }
        infoLayout="stacked"
        info={[
          { icon: BoxesIcon, title: t('deployments.replicas'), value: <Progress d={d} /> },
          { icon: ListTreeIcon, title: t('deployments.queue'), value: d.queue },
          { icon: FingerprintIcon, title: t('deployments.instance'), value: d.instanceId },
          {
            icon: ContainerIcon,
            title: t('deployments.containerImage'),
            value: (
              <span className="line-clamp-2" title={d.image}>
                {d.image}
              </span>
            ),
          },
          {
            icon: HeartPulseIcon,
            title: t('deployments.health'),
            value: (
              <>
                <Health d={d} />
                {d.reason && !adopting && (
                  <span className="text-destructive line-clamp-2 text-xs" title={d.reason}>
                    {d.reason}
                  </span>
                )}
              </>
            ),
          },
          {
            icon: CpuIcon,
            title: t('deployments.perReplica'),
            value: (
              <ResourceBadges
                className="flex-row"
                resources={d.template?.resources}
                showEdit={false}
              />
            ),
          },
          ...(admin
            ? [
                { icon: UserIcon, title: t('deployments.user'), value: d.userID },
                { icon: UsersIcon, title: t('deployments.account'), value: d.accountID },
              ]
            : []),
        ]}
        tabs={[
          {
            key: 'pods',
            icon: BoxesIcon,
            label: t('deployments.pods'),
            scrollable: true,
            children: (
              <div className="grid min-w-0 grid-cols-1 gap-4 pb-4">
                <Section
                  title={t('deployments.endpoints')}
                  action={accessButton(t('deployments.manageRules'))}
                >
                  {ports.length ? (
                    <div className="divide-y">
                      {ports.map((p) => {
                        const endpoint = d.endpoints?.find(
                          (e) => e.name === p.name && e.exposure === p.exposure
                        )
                        return (
                          <div
                            key={p.name}
                            className="flex flex-wrap items-center justify-between gap-x-5 gap-y-1 py-3 first:pt-0 last:pb-0"
                          >
                            <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
                              <Badge variant={p.exposure === 'ClusterIP' ? 'outline' : 'secondary'}>
                                {t('deployments.' + p.exposure)}
                              </Badge>
                              <span className="text-sm font-medium tabular-nums">
                                {p.name}:{p.port}
                              </span>
                              {endpoint && (
                                <span className="text-muted-foreground text-xs break-all">
                                  {t('deployments.serviceName', { name: endpoint.service })}
                                </span>
                              )}
                            </div>
                            <EndpointAddress endpoint={endpoint} />
                          </div>
                        )
                      })}
                    </div>
                  ) : (
                    <p className="text-muted-foreground text-sm">{t('deployments.noRules')}</p>
                  )}
                </Section>
                <Section title={t('deployments.pods')}>
                  <Pods
                    d={d}
                    describe={setDescribeTarget}
                    remove={setDeleteTarget}
                    deleting={!!deleteTarget}
                  />
                </Section>
              </div>
            ),
          },
          {
            key: 'basic',
            icon: GaugeIcon,
            label: t('deployments.basicMonitor'),
            hidden: !grafanaJob.basic,
            scrollable: false,
            children: monitor(grafanaJob.basic),
          },
          {
            key: 'gpu',
            icon: GpuIcon,
            label: t('deployments.gpuMonitor'),
            hidden: !gpu,
            scrollable: false,
            children: monitor(grafanaJob.nvidia),
          },
          {
            key: 'history',
            icon: HistoryIcon,
            label: t('deployments.history'),
            scrollable: true,
            children: (
              <Section title={t('deployments.history')}>
                <History d={d} actions={actions} />
              </Section>
            ),
          },
          {
            key: 'events',
            icon: ActivityIcon,
            label: t('deployments.events'),
            scrollable: true,
            children: <Events d={d} />,
          },
          {
            key: 'config',
            icon: Settings2Icon,
            label: t('deployments.config'),
            scrollable: true,
            children: <Config d={d} />,
          },
        ]}
      />
      {actions.dialog}
      {describeTarget && (
        <DescribePodDialog
          key={describeTarget.podUID}
          namespace={d.namespace}
          target={describeTarget}
          close={() => setDescribeTarget(undefined)}
        />
      )}
      {deleteTarget && (
        <DeletePodDialog
          key={deleteTarget.podUID}
          service={d}
          target={deleteTarget}
          close={() => setDeleteTarget(undefined)}
        />
      )}
      {editable && managing && <NetworkDialog d={d} close={() => setManaging(false)} />}
    </>
  )
}
