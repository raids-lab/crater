import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { useSetAtom } from 'jotai'
import {
  ActivityIcon,
  AlertCircleIcon,
  BoxIcon,
  CalendarIcon,
  ChartNoAxesCombinedIcon,
  CircleStopIcon,
  ClipboardListIcon,
  ListChecksIcon,
  ServerIcon,
  TerminalIcon,
  Trash2Icon,
  UserRoundIcon,
} from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'

import KthenaStatusBadge from '@/components/badge/kthena-status-badge'
import { TimeDistance } from '@/components/custom/time-distance'
import { DeploymentConfiguration } from '@/components/inference/deployment-configuration'
import { DeploymentEvents } from '@/components/inference/deployment-events'
import { DeploymentInvocation } from '@/components/inference/deployment-invocation'
import { DeploymentMonitoring } from '@/components/inference/deployment-monitoring'
import { DeploymentRuntime } from '@/components/inference/deployment-runtime'
import UserLabel from '@/components/label/user-label'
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

import { atomBreadcrumb } from '@/utils/store'
import { showErrorToast } from '@/utils/toast'

import { REFETCH_INTERVAL } from '@/lib/constants'

export const Route = createFileRoute('/portal/inference-services/$id')({
  component: DeploymentDetail,
  loader: ({ params }) => ({ crumb: params.id }),
  validateSearch: detailValidateSearch,
})

function DeploymentDetail() {
  const { id } = Route.useParams()
  const { tab } = Route.useSearch()
  const { t } = useTranslation()
  const navigate = Route.useNavigate()
  const queryClient = useQueryClient()
  const keys = useInferenceKeys()
  const [action, setAction] = useState<'stop' | 'delete' | null>(null)
  const setBreadcrumb = useSetAtom(atomBreadcrumb)
  const query = useQuery({
    queryKey: keys.detail(id),
    queryFn: async () => (await apiGetKthenaService(id)).data,
    refetchInterval: REFETCH_INTERVAL,
  })
  const name = query.data?.name
  useEffect(() => {
    if (!name) return
    setBreadcrumb([
      { href: '/portal/inference-services', label: t('navigation.modelDeployments') },
      { href: `/portal/inference-services/${id}`, label: name },
    ])
    return () => {
      setBreadcrumb([])
    }
  }, [id, name, setBreadcrumb, t])
  const deploymentAction = useMutation({
    mutationFn: (requested: 'stop' | 'delete') =>
      requested === 'stop' ? apiStopKthenaService(id) : apiDeleteKthenaService(id),
    onSuccess: async (_, requested) => {
      setAction(null)
      if (requested === 'stop') {
        toast.success(t('kthena.stop.requested'))
        await Promise.all([
          queryClient.invalidateQueries({ queryKey: keys.detail(id) }),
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
      <div className="space-y-4">
        <PageTitle title={id} />
        <Alert variant="destructive">
          <AlertCircleIcon />
          <AlertDescription>
            {t('kthena.detail.unavailable')}
            <Button variant="outline" size="sm" onClick={() => void query.refetch()}>
              {t('common.refresh')}
            </Button>
          </AlertDescription>
        </Alert>
      </div>
    )
  }
  const service = query.data
  const stopping = service.phase === 'Stopping'
  const stopped = service.phase === 'Suspended'
  const availableTabs = ['configuration', 'events', 'invoke', ...(stopped ? [] : ['monitor'])]
  const deleting = service.phase === 'Deleting'
  const stopAction = action === 'stop'
  const modelLabel = [service.servedModel, service.platformModelId && `#${service.platformModelId}`]
    .filter(Boolean)
    .join(' · ')

  return (
    <>
      <DetailPage
        currentTab={tab && availableTabs.includes(tab) ? tab : 'deployment'}
        setCurrentTab={(value) => void navigate(detailLinkOptions(value))}
        scrollPage
        tabsClassName="max-w-full overflow-x-auto overflow-y-hidden [scrollbar-width:none] [&_p]:block [&_[role=tab]]:flex-none"
        header={
          <PageTitle
            title={service.name}
            className="sm:h-auto sm:items-start [&_p]:wrap-anywhere [&_p]:whitespace-normal"
          >
            {!stopping && !stopped && !deleting && (
              <Button
                variant="outline"
                onClick={() => setAction('stop')}
                disabled={deploymentAction.isPending}
              >
                <CircleStopIcon />
                {t('kthena.stop.title')}
              </Button>
            )}
            <Button
              variant="outline"
              className="text-destructive"
              onClick={() => setAction('delete')}
              disabled={deleting || deploymentAction.isPending}
            >
              <Trash2Icon />
              {t('kthena.actions.delete')}
            </Button>
          </PageTitle>
        }
        info={[
          {
            icon: BoxIcon,
            title: t('kthena.table.model'),
            value: <span title={modelLabel}>{modelLabel || '—'}</span>,
            className: 'sm:col-span-2 [&>span:first-of-type]:shrink-0',
          },
          { icon: ServerIcon, title: t('kthena.table.queue'), value: service.queue || '—' },
          {
            icon: UserRoundIcon,
            title: t('kthena.detail.owner'),
            value: service.userInfo?.username ? (
              <UserLabel info={service.userInfo} />
            ) : (
              service.owner || '—'
            ),
          },
          {
            icon: ActivityIcon,
            title: t('kthena.table.status'),
            value: <KthenaStatusBadge service={service} />,
          },
          {
            icon: BoxIcon,
            title: t('kthena.singleNode.readyReplicas'),
            value:
              stopping || stopped
                ? (service.readyReplicas ?? '—')
                : `${service.readyReplicas ?? '—'} / ${service.desiredReplicas}`,
          },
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
            label: t('kthena.detail.basicTab'),
            children: (
              <div className="space-y-4">
                {query.isError && (
                  <Alert variant="destructive">
                    <AlertCircleIcon />
                    <AlertDescription className="wrap-anywhere">
                      {query.error.message}
                    </AlertDescription>
                  </Alert>
                )}
                <DeploymentRuntime
                  key={keys.detail(id).join(':')}
                  service={service}
                  updatedAt={query.dataUpdatedAt}
                  refresh={() => void query.refetch()}
                />
              </div>
            ),
          },
          {
            key: 'configuration',
            icon: ClipboardListIcon,
            label: t('kthena.detail.configTab'),
            children: <DeploymentConfiguration service={service} />,
          },
          {
            key: 'events',
            icon: ListChecksIcon,
            label: t('kthena.detail.eventsTab'),
            children: <DeploymentEvents id={id} />,
          },
          {
            key: 'monitor',
            icon: ChartNoAxesCombinedIcon,
            label: t('kthena.detail.monitorTab'),
            hidden: stopped,
            children: <DeploymentMonitoring id={id} pods={service.pods ?? []} />,
          },
          {
            key: 'invoke',
            icon: TerminalIcon,
            label: t('kthena.detail.tabs.invoke'),
            children: <DeploymentInvocation service={service} />,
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
              {t(stopAction ? 'kthena.stop.description' : 'kthena.delete.description', {
                name: service.name,
              })}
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
