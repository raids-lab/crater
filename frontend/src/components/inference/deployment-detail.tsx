import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useSetAtom } from 'jotai'
import {
  ActivityIcon,
  AlertCircleIcon,
  BoxIcon,
  CalendarIcon,
  ChartNoAxesCombinedIcon,
  ClipboardListIcon,
  ClockIcon,
  CoinsIcon,
  CreditCardIcon,
  ListChecksIcon,
  ServerIcon,
  SquareIcon,
  TerminalIcon,
  Trash2Icon,
  UserRoundIcon,
} from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'

import JobTypeLabel from '@/components/badge/job-type-badge'
import KthenaStatusBadge from '@/components/badge/kthena-status-badge'
import { TimeDistance } from '@/components/custom/time-distance'
import { DeploymentConfiguration } from '@/components/inference/deployment-configuration'
import { DeploymentEvents } from '@/components/inference/deployment-events'
import { DeploymentInvocation } from '@/components/inference/deployment-invocation'
import { DeploymentMetrics } from '@/components/inference/deployment-metrics'
import { DeploymentRuntime } from '@/components/inference/deployment-runtime'
import { DeploymentOwner } from '@/components/inference/deployment-summary'
import DetailPage from '@/components/layout/detail-page'
import PageTitle from '@/components/layout/page-title'
import Loading from '@/components/placeholder/loading-spinner'
import { AlertDialog, ConfirmationContent } from '@/components/ui-custom/alert-dialog'

import {
  apiDeleteKthenaService,
  apiGetKthenaService,
  apiSetKthenaSharing,
  apiStopKthenaService,
} from '@/services/api/inference'
import { JobType } from '@/services/api/vcjob'

import { useInferenceKeys } from '@/hooks/inference/use-inference-keys'

import { formatBillingUnitPrice } from '@/utils/billing'
import { atomBreadcrumb } from '@/utils/store'
import { showErrorToast } from '@/utils/toast'

import { REFETCH_INTERVAL } from '@/lib/constants'

const actionCopy = {
  stop: {
    title: 'kthena.stop.title',
    description: 'kthena.stop.description',
    confirm: 'kthena.stop.title',
  },
  delete: {
    title: 'kthena.delete.title',
    description: 'kthena.delete.description',
    confirm: 'kthena.actions.delete',
  },
  share: {
    title: 'kthena.detail.shareConfirmTitle',
    description: 'kthena.detail.shareConfirmDescription',
    confirm: 'common.confirm',
  },
  unshare: {
    title: 'kthena.detail.unshareConfirmTitle',
    description: 'kthena.detail.unshareConfirmDescription',
    confirm: 'common.confirm',
  },
} as const

type DeploymentAction = keyof typeof actionCopy

export function DeploymentDetail({
  id,
  tab,
  admin = false,
  setTab,
  back,
}: {
  id: string
  tab?: string
  admin?: boolean
  setTab: (tab: string) => void
  back: () => Promise<void>
}) {
  const { t, i18n } = useTranslation()
  const queryClient = useQueryClient()
  const keys = useInferenceKeys(admin)
  const [action, setAction] = useState<DeploymentAction | null>(null)
  const setBreadcrumb = useSetAtom(atomBreadcrumb)
  const query = useQuery({
    queryKey: keys.detail(id),
    queryFn: async ({ queryKey: [, admin] }) => (await apiGetKthenaService(id, admin)).data,
    refetchInterval: REFETCH_INTERVAL,
  })
  const name = query.data?.name
  const listPath = admin ? '/admin/inference-services' : '/portal/inference-services'
  useEffect(() => {
    if (!name) return
    setBreadcrumb([
      { href: listPath, label: t('navigation.modelDeployments') },
      { href: `${listPath}/${id}`, label: name },
    ])
    return () => {
      setBreadcrumb([])
    }
  }, [id, listPath, name, setBreadcrumb, t])
  const deploymentAction = useMutation({
    mutationFn: (requested: DeploymentAction) => {
      switch (requested) {
        case 'stop':
          return apiStopKthenaService(id, admin)
        case 'delete':
          return apiDeleteKthenaService(id, admin)
        default:
          return apiSetKthenaSharing(id, requested === 'share')
      }
    },
    onSuccess: async (_, requested) => {
      setAction(null)
      if (requested === 'delete') {
        toast.success(t('kthena.singleNode.deleteRequested'))
        await back()
      }
      if (requested === 'stop') toast.success(t('kthena.stop.requested'))
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: keys.list(), exact: true }),
        queryClient.invalidateQueries({
          queryKey:
            requested === 'delete' ? ['system-config', 'kthena-inference'] : keys.detail(id),
        }),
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
  const deleting = service.phase === 'Deleting'
  const canStop = !stopping && !stopped && !deleting
  const billing = service.billing
  const confirmation = action ? actionCopy[action] : undefined
  const modelLabel = [service.servedModel, service.platformModelId && `#${service.platformModelId}`]
    .filter(Boolean)
    .join(' · ')

  return (
    <>
      <DetailPage
        scrollOnCompact
        currentTab={tab}
        setCurrentTab={setTab}
        tabsClassName="max-w-full overflow-x-auto [scrollbar-width:none] max-md:w-full max-md:justify-between! max-md:gap-1! max-md:[&_p]:block max-md:[&_p]:text-xs max-md:[&_svg]:hidden [&_[role=tab]]:flex-none"
        header={
          <PageTitle
            className="[&>div]:max-w-full"
            title={service.name}
            description={service.id}
            descriptionCopiable
            tipComponent={<JobTypeLabel jobType={JobType.Inference} />}
          >
            {canStop && (
              <Button
                className="bg-highlight-orange hover:bg-highlight-orange/90 cursor-pointer"
                onClick={() => setAction('stop')}
                disabled={deploymentAction.isPending}
              >
                <SquareIcon className="size-4" />
                {t('kthena.stop.title')}
              </Button>
            )}
            <Button
              variant={canStop || stopping ? 'outline' : 'destructive'}
              className={canStop || stopping ? 'text-destructive' : undefined}
              onClick={() => setAction('delete')}
              disabled={deleting || deploymentAction.isPending}
            >
              <Trash2Icon className="size-4" />
              {t('kthena.actions.delete')}
            </Button>
          </PageTitle>
        }
        info={[
          {
            icon: CreditCardIcon,
            title: t('kthena.detail.account'),
            value: service.account || service.queue || '—',
          },
          {
            icon: UserRoundIcon,
            title: t('kthena.detail.owner'),
            value: <DeploymentOwner service={service} />,
          },
          {
            icon: ActivityIcon,
            title: t('kthena.table.status'),
            value: <KthenaStatusBadge service={service} />,
          },
          {
            icon: CoinsIcon,
            title: t('kthena.detail.billedPoints'),
            value: billing ? (
              <span className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5">
                <span className="font-mono">
                  {formatBillingUnitPrice(billing.billedPoints, i18n.resolvedLanguage)}
                </span>
                {billing.lastSettledAt && (
                  <span className="text-muted-foreground text-xs whitespace-normal">
                    {t('kthena.history.lastSettlement')}{' '}
                    <TimeDistance date={billing.lastSettledAt} />
                  </span>
                )}
                {(billing.settlementBlocked || billing.pending) && (
                  <span className="text-highlight-orange text-xs whitespace-normal">
                    {t(
                      billing.settlementBlocked
                        ? 'kthena.history.blocked'
                        : 'kthena.history.pending'
                    )}
                  </span>
                )}
              </span>
            ) : (
              <span className="text-muted-foreground text-xs whitespace-normal">
                {t('kthena.history.billingUnavailable')}
              </span>
            ),
            className: '[&>span:first-of-type]:shrink-0',
          },
          {
            icon: CalendarIcon,
            title: t('kthena.table.createdAt'),
            value: <TimeDistance date={service.createdAt} />,
          },
          {
            icon: ClockIcon,
            title: t('podLogs.startedAt'),
            value: service.runtimeStartedAt ? (
              <TimeDistance date={service.runtimeStartedAt} />
            ) : (
              '—'
            ),
          },
          {
            icon: BoxIcon,
            title: t('kthena.table.model'),
            value: <span title={modelLabel}>{modelLabel || '—'}</span>,
            className: '[&>span:first-of-type]:shrink-0',
          },
          {
            icon: ServerIcon,
            title: t('kthena.singleNode.readyReplicas'),
            value:
              stopping || stopped || !service.desiredReplicas
                ? (service.readyReplicas ?? '—')
                : `${service.readyReplicas ?? '—'} / ${service.desiredReplicas}`,
          },
          ...(admin && service.shareable
            ? [
                {
                  icon: UserRoundIcon,
                  title: t('kthena.detail.shareWithPublic'),
                  value: (
                    <Switch
                      aria-label={t('kthena.detail.shareWithPublic')}
                      checked={service.shared}
                      disabled={deploymentAction.isPending || deleting}
                      onCheckedChange={(shared) => setAction(shared ? 'share' : 'unshare')}
                    />
                  ),
                },
              ]
            : []),
        ]}
        tabs={[
          {
            key: 'deployment',
            scrollable: true,
            contentClassName:
              '[container-type:size] [&>[data-slot=scroll-area]>[data-slot=scroll-area-viewport]>div]:!block',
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
                  admin={admin}
                  updatedAt={query.dataUpdatedAt}
                  refresh={() => void query.refetch()}
                />
              </div>
            ),
          },
          {
            key: 'configuration',
            scrollable: true,
            icon: ClipboardListIcon,
            label: t('kthena.detail.configTab'),
            children: <DeploymentConfiguration service={service} />,
          },
          {
            key: 'events',
            scrollable: true,
            icon: ListChecksIcon,
            label: t('kthena.detail.eventsTab'),
            children: <DeploymentEvents id={id} admin={admin} />,
          },
          {
            key: 'monitor',
            scrollable: true,
            icon: ChartNoAxesCombinedIcon,
            label: t('kthena.detail.monitorTab'),
            hidden: stopped,
            children: <DeploymentMetrics id={id} pods={service.pods ?? []} admin={admin} />,
          },
          {
            key: 'invoke',
            scrollable: true,
            hidden: admin,
            icon: TerminalIcon,
            label: t('kthena.detail.tabs.invoke'),
            children: <DeploymentInvocation service={service} />,
          },
        ]}
      />
      <AlertDialog
        open={!!confirmation}
        onOpenChange={(open) => {
          if (!open && !deploymentAction.isPending) setAction(null)
        }}
      >
        <ConfirmationContent
          className="max-h-[calc(100dvh-2rem)] overflow-y-auto"
          title={confirmation && t(confirmation.title)}
          description={confirmation && t(confirmation.description, { name: service.name })}
          cancel={t('kthena.actions.cancel')}
          confirm={confirmation && t(confirmation.confirm)}
          pending={deploymentAction.isPending}
          destructive={action === 'delete'}
          onConfirm={(event) => {
            event.preventDefault()
            if (action) deploymentAction.mutate(action)
          }}
        />
      </AlertDialog>
    </>
  )
}
