import { useQuery } from '@tanstack/react-query'
import { Link, createFileRoute } from '@tanstack/react-router'
import {
  ArrowLeftIcon,
  ClockIcon,
  FileIcon,
  FolderIcon,
  HistoryIcon,
  InfoIcon,
  ShieldCheckIcon,
} from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'

import { formatUploadTargetDir } from '@/components/approval-order/large-file-upload-details'
import { LargeFileUploadTransfer } from '@/components/approval-order/large-file-upload-transfer'
import { ApprovalOrderStatusBadge } from '@/components/badge/approvalorder-badge'
import { TimeDistance } from '@/components/custom/time-distance'
import { FileSizeComponent } from '@/components/file/file-size'
import DetailPage, { detailValidateSearch } from '@/components/layout/detail-page'
import PageTitle from '@/components/layout/page-title'

import {
  type ApprovalOrder,
  getApprovalOrder,
  getFileUploadEvents,
  isLiveUploadOrder,
} from '@/services/api/approvalorder'

export const Route = createFileRoute('/portal/files/upload-tasks/$id')({
  component: UploadTaskDetail,
  validateSearch: detailValidateSearch,
})

function UploadTaskDetail() {
  const { t } = useTranslation()
  const { id } = Route.useParams()
  const { tab } = Route.useSearch()
  const [currentTab, setCurrentTab] = useState(tab === 'logs' ? 'logs' : 'overview')
  const orderID = Number(id)
  const { data: order, isPending } = useQuery({
    queryKey: ['portal', 'file-upload-tasks', orderID],
    queryFn: async () => (await getApprovalOrder(orderID)).data,
    enabled: Number.isSafeInteger(orderID) && orderID > 0,
    refetchInterval: (query) => (isLiveUploadOrder(query.state.data) ? 2_000 : false),
  })
  const upload = order?.content.largeFileUpload
  const back = (
    <Button asChild variant="outline" size="sm">
      <Link to="/portal/files/upload-tasks">
        <ArrowLeftIcon />
        {t('fileActions.largeUpload.tasks.back')}
      </Link>
    </Button>
  )

  if (Number.isSafeInteger(orderID) && orderID > 0 && isPending) {
    return <Skeleton className="h-36 w-full" />
  }
  if (!order || order.type !== 'large-file-upload' || !upload) {
    return <PageTitle title={t('fileActions.largeUpload.tasks.loadError')}>{back}</PageTitle>
  }

  return (
    <DetailPage
      currentTab={currentTab}
      setCurrentTab={setCurrentTab}
      header={
        <>
          <PageTitle
            title={upload.fileName}
            description={t('fileActions.largeUpload.tasks.detail', { id: orderID })}
          >
            {back}
          </PageTitle>
          {order.uploadSession && (
            <Card className="py-4">
              <CardContent>
                <LargeFileUploadTransfer
                  key={order.uploadSession.id}
                  upload={upload}
                  session={order.uploadSession}
                />
              </CardContent>
            </Card>
          )}
        </>
      }
      infoLayout="stacked"
      info={[
        {
          icon: FileIcon,
          title: t('fileActions.largeUpload.fileSize'),
          value: <FileSizeComponent size={upload.sizeBytes} />,
        },
        {
          icon: FolderIcon,
          title: t('fileActions.largeUpload.targetDir'),
          value: formatUploadTargetDir(t, upload.targetDir),
          className: '@min-[68rem]/detail-info:col-span-2',
        },
        {
          icon: ShieldCheckIcon,
          title: t('fileActions.largeUpload.tasks.approvalStatus'),
          value: <ApprovalOrderStatusBadge status={order.status} />,
        },
        {
          icon: ClockIcon,
          title: t('fileActions.largeUpload.tasks.requestTime'),
          value: <TimeDistance date={order.createdAt} />,
        },
      ]}
      tabs={[
        {
          key: 'overview',
          label: t('fileActions.largeUpload.tasks.overview'),
          icon: InfoIcon,
          scrollable: true,
          children: (
            <div className="grid gap-4 py-1 md:grid-cols-2">
              <Card>
                <CardHeader>
                  <CardTitle>{t('fileActions.largeUpload.reason')}</CardTitle>
                </CardHeader>
                <CardContent className="text-sm break-words whitespace-pre-wrap">
                  {order.content.approvalorderReason}
                </CardContent>
              </Card>
              {order.reviewNotes && (
                <Card>
                  <CardHeader>
                    <CardTitle>{t('fileActions.largeUpload.tasks.reviewNotes')}</CardTitle>
                  </CardHeader>
                  <CardContent className="text-sm break-words whitespace-pre-wrap">
                    {order.reviewNotes}
                  </CardContent>
                </Card>
              )}
            </div>
          ),
        },
        {
          key: 'logs',
          label: t('fileActions.largeUpload.tasks.logs'),
          icon: HistoryIcon,
          scrollable: true,
          children: <UploadTaskEventLog order={order} />,
        },
      ]}
    />
  )
}

function UploadTaskEventLog({ order }: { order: ApprovalOrder }) {
  const { t } = useTranslation()
  const query = useQuery({
    queryKey: [
      'portal',
      'file-upload-tasks',
      order.id,
      'events',
      order.status,
      order.uploadSession?.status,
    ],
    queryFn: () => getFileUploadEvents(order.id),
    select: (res) => res.data,
    refetchInterval: isLiveUploadOrder(order) ? 2_000 : false,
  })
  if (query.isPending) return <Skeleton className="h-24 w-full" />
  if (query.isError) {
    return (
      <p role="alert" className="text-destructive py-3 text-sm">
        {t('fileActions.largeUpload.tasks.logsError')}
      </p>
    )
  }

  return (
    <Card className="py-0">
      <ol className="divide-y">
        {query.data?.map((event) => (
          <li
            key={event.id || event.kind}
            className="flex flex-wrap items-center gap-x-4 gap-y-1 px-5 py-3 text-sm"
          >
            <time
              dateTime={event.createdAt}
              className="text-muted-foreground min-w-44 tabular-nums"
            >
              {new Date(event.createdAt).toLocaleString()}
            </time>
            <span>
              {t(`fileActions.largeUpload.tasks.events.${event.kind}`, {
                defaultValue: event.kind,
              })}
            </span>
            {event.confirmedBytes > 0 && (
              <span className="text-muted-foreground text-xs tabular-nums">
                {t('fileActions.largeUpload.confirmedBytes')}{' '}
                <FileSizeComponent size={event.confirmedBytes} />
              </span>
            )}
          </li>
        ))}
      </ol>
    </Card>
  )
}
