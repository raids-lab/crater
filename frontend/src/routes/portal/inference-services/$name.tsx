import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, createFileRoute } from '@tanstack/react-router'
import { useAtomValue } from 'jotai'
import {
  ActivityIcon,
  BoxIcon,
  CalendarIcon,
  CircleStopIcon,
  ServerIcon,
  TerminalIcon,
  Trash2Icon,
} from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'

import KthenaStatusBadge from '@/components/badge/kthena-status-badge'
import ResourceBadges from '@/components/badge/resource-badges'
import { CopyableCommand } from '@/components/codeblock/copyable-command'
import { TimeDistance } from '@/components/custom/time-distance'
import DetailPage, {
  detailLinkOptions,
  detailValidateSearch,
} from '@/components/layout/detail-page'
import PageTitle from '@/components/layout/page-title'
import Loading from '@/components/placeholder/loading-spinner'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui-custom/alert-dialog'

import {
  apiDeleteKthenaService,
  apiGetKthenaService,
  apiStopKthenaService,
} from '@/services/api/inference'

import { useInferenceKeys } from '@/hooks/inference/use-inference-keys'

import { configAPIBaseAtom } from '@/utils/store/config'
import { showErrorToast } from '@/utils/toast'

import { REFETCH_INTERVAL } from '@/lib/constants'

export const Route = createFileRoute('/portal/inference-services/$name')({
  component: DeploymentDetail,
  loader: ({ params }) => ({ crumb: params.name }),
  validateSearch: detailValidateSearch,
})

function DeploymentDetail() {
  const { name } = Route.useParams()
  const { tab } = Route.useSearch()
  const { t } = useTranslation()
  const navigate = Route.useNavigate()
  const queryClient = useQueryClient()
  const keys = useInferenceKeys()
  const apiBase = useAtomValue(configAPIBaseAtom)
  const [action, setAction] = useState<'stop' | 'delete' | null>(null)
  const query = useQuery({
    queryKey: keys.detail(name),
    queryFn: async () => (await apiGetKthenaService(name)).data,
    refetchInterval: REFETCH_INTERVAL,
  })
  const deploymentAction = useMutation({
    mutationFn: (requested: 'stop' | 'delete') =>
      requested === 'stop' ? apiStopKthenaService(name) : apiDeleteKthenaService(name),
    onSuccess: async (_, requested) => {
      setAction(null)
      if (requested === 'stop') {
        toast.success(t('kthena.stop.requested'))
        await Promise.all([
          queryClient.invalidateQueries({ queryKey: keys.detail(name), exact: true }),
          queryClient.invalidateQueries({ queryKey: keys.scope, exact: true }),
        ])
        return
      }
      toast.success(t('kthena.singleNode.deleteRequested'))
      await navigate({ to: '/portal/inference-services' })
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: keys.scope, exact: true }),
        queryClient.invalidateQueries({ queryKey: ['system-config', 'kthena-inference'] }),
      ])
    },
    onError: showErrorToast,
  })

  if (query.isPending) return <Loading />
  if (!query.data) {
    return (
      <PageTitle title={name} description={query.error?.message}>
        <Button variant="outline" onClick={() => void query.refetch()}>
          {t('common.refresh')}
        </Button>
      </PageTitle>
    )
  }
  const service = query.data
  const stopping = service.phase === 'Stopping'
  const stopped = service.phase === 'Suspended'
  const deleting = service.phase === 'Deleting'
  const stopAction = action === 'stop'
  const ready = (service.phase === 'Ready' || service.phase === 'Active') && !!service.access
  const base = apiBase?.replace(/\/+$/, '') ?? ''
  const url =
    ready && service.access
      ? new URL(
          base + '/api' + service.access.proxyBaseURL + '/chat/completions',
          window.location.origin
        ).href
      : ''
  const body = JSON.stringify({
    model: service.access?.modelName ?? name,
    messages: [{ role: 'user', content: t('kthena.singleNode.examplePrompt') }],
  }).replace(/'/g, "'\\''")
  const command = [
    'curl ' + JSON.stringify(url) + ' \\',
    "  -H 'Authorization: Bearer <CRATER_TOKEN>' \\",
    "  -H 'Content-Type: application/json' \\",
    "  -d '" + body + "'",
  ].join('\n')

  return (
    <>
      <DetailPage
        currentTab={tab === 'invoke' ? tab : 'deployment'}
        setCurrentTab={(value) => void navigate(detailLinkOptions(value))}
        infoLayout="stacked"
        header={
          <PageTitle title={name} description={t('kthena.detail.description')}>
            <Button variant="outline" asChild>
              <Link to="/portal/inference-services">{t('kthena.actions.back')}</Link>
            </Button>
            {!stopping && !stopped && !deleting && (
              <Button
                variant="outline"
                onClick={() => setAction('stop')}
                disabled={deploymentAction.isPending}
              >
                <CircleStopIcon className="size-4" />
                {t('kthena.stop.title')}
              </Button>
            )}
            <Button
              variant="destructive"
              onClick={() => setAction('delete')}
              disabled={deleting || deploymentAction.isPending}
            >
              <Trash2Icon className="size-4" />
              {t('kthena.actions.delete')}
            </Button>
          </PageTitle>
        }
        info={[
          { icon: BoxIcon, title: t('kthena.table.model'), value: service.servedModel },
          {
            icon: ActivityIcon,
            title: t('kthena.table.status'),
            value: <KthenaStatusBadge service={service} />,
          },
          { icon: ServerIcon, title: t('kthena.table.queue'), value: service.queue },
          {
            icon: CalendarIcon,
            title: t('kthena.table.createdAt'),
            value: <TimeDistance date={service.createdAt} />,
          },
        ]}
        tabs={[
          {
            key: 'deployment',
            icon: ServerIcon,
            label: t('kthena.singleNode.deployment'),
            children: (
              <Card className="max-w-3xl">
                <CardContent className="space-y-4">
                  <dl className="grid gap-5 sm:grid-cols-[minmax(9rem,1fr)_2fr]">
                    <div className="space-y-2">
                      <dt className="text-muted-foreground text-sm">
                        {t('kthena.singleNode.readyReplicas')}
                      </dt>
                      <dd className="text-2xl leading-none font-semibold tabular-nums">
                        {service.readyReplicas ?? '—'} /{' '}
                        {stopping || stopped ? 0 : service.desiredReplicas}
                      </dd>
                    </div>
                    <div className="space-y-2 sm:border-l sm:pl-6">
                      <dt className="text-muted-foreground text-sm">
                        {t('kthena.detail.runtimeResources')}
                      </dt>
                      <dd>
                        {stopping || stopped ? (
                          <span className="text-sm">
                            {t(
                              stopping
                                ? 'kthena.stop.resourcesReleasing'
                                : 'kthena.stop.resourcesReleased'
                            )}
                          </span>
                        ) : (
                          <ResourceBadges resources={service.totalResources} />
                        )}
                      </dd>
                    </div>
                  </dl>
                  {query.error && (
                    <p role="alert" className="text-destructive text-sm">
                      {query.error.message}
                    </p>
                  )}
                  {service.diagnostics?.map((item) => (
                    <p key={item.reason} className="text-muted-foreground text-sm">
                      {item.reason === 'RoutingResourcesMissing'
                        ? t('kthena.singleNode.routingPending')
                        : item.message}
                    </p>
                  ))}
                </CardContent>
              </Card>
            ),
          },
          {
            key: 'invoke',
            icon: TerminalIcon,
            label: t('kthena.detail.tabs.invoke'),
            scrollable: true,
            children: (
              <Card>
                <CardContent className="space-y-3">
                  {ready ? (
                    <>
                      <p className="text-muted-foreground text-sm">
                        {t('kthena.singleNode.authHint')}
                      </p>
                      <CopyableCommand label={t('kthena.singleNode.endpoint')} command={url} />
                      <CopyableCommand label="curl" command={command} />
                    </>
                  ) : (
                    <p className="text-muted-foreground text-sm">
                      {t(
                        stopping || stopped
                          ? 'kthena.stop.invokeUnavailable'
                          : 'kthena.singleNode.waitingForServing'
                      )}
                    </p>
                  )}
                </CardContent>
              </Card>
            ),
          },
        ]}
      />
      <AlertDialog
        open={action !== null}
        onOpenChange={(open) => {
          if (!open && !deploymentAction.isPending) setAction(null)
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t(stopAction ? 'kthena.stop.title' : 'kthena.delete.title')}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t(stopAction ? 'kthena.stop.description' : 'kthena.delete.description', { name })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deploymentAction.isPending}>
              {t('kthena.actions.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              disabled={deploymentAction.isPending}
              onClick={(event) => {
                event.preventDefault()
                if (action) deploymentAction.mutate(action)
              }}
            >
              {t(stopAction ? 'kthena.stop.title' : 'kthena.actions.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}
