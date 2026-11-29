import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Progress } from '@/components/ui/progress'

import { FileSizeComponent } from '@/components/file/file-size'
import { getFolderTitle } from '@/components/file/lazy-file-tree'

import type { FileUploadSession, LargeFileUpload } from '@/services/api/approvalorder'

export function LargeFileUploadDetails({ upload }: { upload: LargeFileUpload }) {
  const { t } = useTranslation()
  const [root, ...folders] = upload.targetDir.split('/')
  const directory = [getFolderTitle(t, root), ...folders].join(' / ')

  return (
    <dl className="space-y-2 border-t pt-2 text-sm">
      <div className="flex justify-between gap-3">
        <dt className="text-muted-foreground">{t('fileActions.largeUpload.fileSize')}</dt>
        <dd className="font-medium">
          <FileSizeComponent size={upload.sizeBytes} />
        </dd>
      </div>
      <div className="flex justify-between gap-3">
        <dt className="text-muted-foreground shrink-0">{t('fileActions.largeUpload.targetDir')}</dt>
        <dd className="text-right font-medium break-all">{directory}</dd>
      </div>
    </dl>
  )
}

export function LargeFileUploadSessionDetails({
  session,
  totalBytes,
  activity,
}: {
  session: FileUploadSession
  totalBytes: number
  activity?: string
}) {
  const { t } = useTranslation()
  const progress = totalBytes > 0 ? Math.min(100, (100 * session.confirmedBytes) / totalBytes) : 0
  const status = {
    Waiting: t(
      session.confirmedBytes > 0
        ? 'fileActions.largeUpload.resumeReady'
        : 'fileActions.largeUpload.waiting'
    ),
    Queued: t('fileActions.largeUpload.uploadQueued'),
    Uploading: t('fileActions.largeUpload.sending'),
    Completed: t('fileActions.largeUpload.completed'),
  }[session.status]
  return (
    <div className="space-y-2 border-t pt-2 text-sm">
      <dl className="space-y-2">
        <div className="flex items-center justify-between gap-3">
          <dt className="text-muted-foreground">{t('fileActions.largeUpload.uploadStatus')}</dt>
          <dd>
            <Badge variant={session.status === 'Completed' ? 'default' : 'secondary'}>
              {activity ?? status}
            </Badge>
          </dd>
        </div>
        <div className="flex justify-between gap-3">
          <dt className="text-muted-foreground">{t('fileActions.largeUpload.confirmedBytes')}</dt>
          <dd className="font-medium tabular-nums">
            <FileSizeComponent size={session.confirmedBytes} /> /{' '}
            <FileSizeComponent size={totalBytes} />
            <span className="text-muted-foreground ml-2">{Math.floor(progress)}%</span>
          </dd>
        </div>
      </dl>
      <Progress
        value={progress}
        aria-valuenow={progress}
        aria-label={t('fileActions.largeUpload.uploadProgress')}
      />
    </div>
  )
}
