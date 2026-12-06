import type { TFunction } from 'i18next'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Progress } from '@/components/ui/progress'

import { FileSizeComponent } from '@/components/file/file-size'
import { getFolderTitle } from '@/components/file/lazy-file-tree'

import type { FileUploadSession, LargeFileUpload } from '@/services/api/approvalorder'

export function formatUploadTargetDir(t: TFunction, targetDir: string) {
  const [root, ...folders] = targetDir.split('/')
  return [getFolderTitle(t, root), ...folders].join(' / ')
}

export function largeFileUploadProgress(confirmedBytes: number, totalBytes: number) {
  return totalBytes > 0 ? Math.min(100, (100 * confirmedBytes) / totalBytes) : 0
}

export function fileUploadStatusLabel(t: TFunction, session: FileUploadSession) {
  switch (session.status) {
    case 'Waiting':
      if (session.failureReason)
        return t(`fileActions.largeUpload.tasks.events.${session.failureReason}`)
      return t(
        session.confirmedBytes > 0
          ? 'fileActions.largeUpload.resumeReady'
          : 'fileActions.largeUpload.waiting'
      )
    case 'Queued':
      return t('fileActions.largeUpload.uploadQueued')
    case 'Uploading':
      return t('fileActions.largeUpload.sending')
    case 'Verifying':
      return t('fileActions.largeUpload.verifying')
    case 'Completed':
      return t('fileActions.largeUpload.completed')
  }
}

export function LargeFileUploadDetails({ upload }: { upload: LargeFileUpload }) {
  const { t } = useTranslation()
  const directory = formatUploadTargetDir(t, upload.targetDir)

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
  const progress = largeFileUploadProgress(session.confirmedBytes, totalBytes)
  const status = fileUploadStatusLabel(t, session)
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
