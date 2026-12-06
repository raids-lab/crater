import { useQuery } from '@tanstack/react-query'
import { Link, createFileRoute } from '@tanstack/react-router'
import type { ColumnDef } from '@tanstack/react-table'
import { ArrowLeftIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Progress } from '@/components/ui/progress'

import {
  fileUploadStatusLabel,
  formatUploadTargetDir,
  largeFileUploadProgress,
} from '@/components/approval-order/large-file-upload-details'
import { ApprovalOrderStatusBadge } from '@/components/badge/approvalorder-badge'
import { TimeDistance } from '@/components/custom/time-distance'
import { FileSizeComponent } from '@/components/file/file-size'
import PageTitle from '@/components/layout/page-title'
import { RemoteDataTable } from '@/components/query-table/remote'

import {
  type FileUploadTask,
  fileUploadTasksQueryKey,
  listMyFileUploadTasks,
} from '@/services/api/approvalorder'

import useRemoteTableState from '@/hooks/use-remote-table-state'

export const Route = createFileRoute('/portal/files/upload-tasks/')({
  component: UploadTasksPage,
})

function UploadTasksPage() {
  const { t } = useTranslation()
  const tableState = useRemoteTableState('portal-file-upload-tasks')
  const query = useQuery({
    queryKey: [...fileUploadTasksQueryKey, tableState.params],
    queryFn: ({ signal }) => listMyFileUploadTasks(tableState.params, signal),
    select: (res) => res.data,
    refetchInterval: (current) =>
      current.state.data?.data.items.some(
        (task) =>
          task.status === 'Pending' ||
          task.status === 'Queued' ||
          task.uploadSession?.status === 'Queued' ||
          task.uploadSession?.status === 'Uploading' ||
          task.uploadSession?.status === 'Verifying'
      )
        ? 2_000
        : 30_000,
  })

  const labels: Record<string, string> = {
    fileName: t('fileActions.largeUpload.tasks.fileName'),
    targetDir: t('fileActions.largeUpload.targetDir'),
    status: t('fileActions.largeUpload.tasks.approvalStatus'),
    uploadStatus: t('fileActions.largeUpload.uploadStatus'),
    progress: t('fileActions.largeUpload.uploadProgress'),
    createdAt: t('fileActions.largeUpload.tasks.requestTime'),
  }
  const columns: ColumnDef<FileUploadTask>[] = [
    {
      accessorKey: 'fileName',
      header: labels.fileName,
      cell: ({ row }) => (
        <div className="flex min-w-40 flex-col gap-1">
          <Link
            to="/portal/files/upload-tasks/$id"
            params={{ id: String(row.original.id) }}
            className="text-primary font-medium break-all underline-offset-4 hover:underline"
          >
            {row.original.fileName}
          </Link>
          <span className="text-muted-foreground text-xs">
            <FileSizeComponent size={row.original.sizeBytes} />
          </span>
        </div>
      ),
    },
    {
      accessorKey: 'targetDir',
      header: labels.targetDir,
      cell: ({ row }) => (
        <span className="text-muted-foreground break-all">
          {formatUploadTargetDir(t, row.original.targetDir)}
        </span>
      ),
    },
    {
      accessorKey: 'status',
      header: labels.status,
      cell: ({ row }) => <ApprovalOrderStatusBadge status={row.original.status} />,
    },
    {
      id: 'uploadStatus',
      header: labels.uploadStatus,
      cell: ({ row }) => {
        const session = row.original.uploadSession
        return session ? (
          <Badge variant={session.status === 'Completed' ? 'default' : 'secondary'}>
            {fileUploadStatusLabel(t, session)}
          </Badge>
        ) : (
          <span className="text-muted-foreground">—</span>
        )
      },
    },
    {
      id: 'progress',
      header: labels.progress,
      cell: ({ row }) => {
        const { uploadSession: session, sizeBytes } = row.original
        if (!session) return <span className="text-muted-foreground">—</span>
        const progress = largeFileUploadProgress(session.confirmedBytes, sizeBytes)
        return (
          <div className="flex min-w-36 items-center gap-2">
            <Progress
              value={progress}
              className="h-2 flex-1"
              aria-valuenow={progress}
              aria-label={t('fileActions.largeUpload.uploadProgress')}
            />
            <span className="text-muted-foreground w-9 text-right text-xs tabular-nums">
              {Math.floor(progress)}%
            </span>
          </div>
        )
      },
    },
    {
      accessorKey: 'createdAt',
      header: labels.createdAt,
      cell: ({ row }) => <TimeDistance date={row.original.createdAt} />,
    },
  ]

  return (
    <div className="space-y-5">
      <PageTitle
        title={t('fileActions.largeUpload.tasks.title')}
        description={t('fileActions.largeUpload.tasks.description')}
      >
        <Button asChild variant="outline" size="sm">
          <Link to="/portal/files/$" params={{ _splat: 'user' }}>
            <ArrowLeftIcon />
            {t('fileActions.largeUpload.tasks.personalSpace')}
          </Link>
        </Button>
      </PageTitle>
      <RemoteDataTable
        state={tableState}
        getRowId={(row) => String(row.id)}
        query={query}
        columns={columns}
        toolbarConfig={{
          globalSearch: { enabled: true },
          filterOptions: [],
          getHeader: (key) => labels[key] ?? key,
        }}
      />
    </div>
  )
}
