import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'

import {
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui-custom/alert-dialog'

import type { IConfirmStopAnnouncement, IGpuAnalysis } from '@/services/api/gpu-analysis'
import { NOTICE_CONTENT_MAX, NOTICE_TITLE_MAX } from '@/services/api/notice'
import { JobPhase } from '@/services/api/vcjob'

interface ConfirmAndStopDialogProps {
  record: IGpuAnalysis
  onConfirm: (announcement?: IConfirmStopAnnouncement) => void
}

const NON_STOPPABLE_PHASES = [
  JobPhase.Completed,
  JobPhase.Failed,
  JobPhase.Aborted,
  JobPhase.Terminated,
  JobPhase.Freed,
  JobPhase.Deleted,
]

export function ConfirmAndStopDialogContent({ record, onConfirm }: ConfirmAndStopDialogProps) {
  const { t } = useTranslation()
  const defaultTitle = t('gpuAnalysis.dialog.confirmAndStop.defaultAnnouncementTitle')
  const defaultContent = t('gpuAnalysis.dialog.confirmAndStop.defaultAnnouncementContent')
  const canStop = !NON_STOPPABLE_PHASES.includes(record.status)
  const [publishAnnouncement, setPublishAnnouncement] = useState(false)
  const [title, setTitle] = useState(defaultTitle)
  const [content, setContent] = useState(defaultContent)
  const [severity, setSeverity] = useState('important')
  const trimmedTitle = title.trim()
  const trimmedContent = content.trim()
  const titleError =
    canStop && publishAnnouncement
      ? !trimmedTitle
        ? t('notice.form.titleRequired')
        : trimmedTitle.length > NOTICE_TITLE_MAX
          ? t('notice.form.titleTooLong')
          : null
      : null
  const contentError =
    canStop && publishAnnouncement
      ? !trimmedContent
        ? t('notice.form.contentRequired')
        : trimmedContent.length > NOTICE_CONTENT_MAX
          ? t('notice.form.contentTooLong')
          : null
      : null
  const announcementInvalid = Boolean(titleError || contentError)

  return (
    <AlertDialogContent>
      <AlertDialogHeader>
        <AlertDialogTitle>
          {canStop
            ? t('gpuAnalysis.dialog.confirmAndStop.title') || 'Confirm and Stop Job'
            : t('gpuAnalysis.actions.confirm')}
        </AlertDialogTitle>
        <AlertDialogDescription>
          {canStop
            ? t('gpuAnalysis.dialog.confirmAndStop.description', {
                name: record.JobName,
              }) ||
              `Are you sure you want to stop job ${record.Name} and mark it as confirmed violation?`
            : t('gpuAnalysis.dialog.confirmAndStop.jobEndedHint')}
        </AlertDialogDescription>
      </AlertDialogHeader>

      <div className="space-y-3">
        {canStop ? (
          <>
            <label className="flex items-center gap-2 text-sm font-medium">
              <Checkbox
                checked={publishAnnouncement}
                onCheckedChange={(value) => setPublishAnnouncement(value === true)}
              />
              {t('gpuAnalysis.dialog.confirmAndStop.publishAnnouncement')}
            </label>
            {publishAnnouncement ? (
              <div className="space-y-2 rounded-md border p-3">
                <Input
                  value={title}
                  onChange={(event) => setTitle(event.target.value)}
                  maxLength={NOTICE_TITLE_MAX}
                  placeholder={t('notice.form.titlePlaceholder')}
                  aria-invalid={Boolean(titleError)}
                />
                {titleError ? <p className="text-destructive text-xs">{titleError}</p> : null}
                <Textarea
                  value={content}
                  onChange={(event) => setContent(event.target.value)}
                  maxLength={NOTICE_CONTENT_MAX}
                  rows={3}
                  placeholder={t('notice.form.contentPlaceholder')}
                  aria-invalid={Boolean(contentError)}
                />
                {contentError ? <p className="text-destructive text-xs">{contentError}</p> : null}
                <Select value={severity} onValueChange={setSeverity}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="normal">{t('notice.severity.normal')}</SelectItem>
                    <SelectItem value="important">{t('notice.severity.important')}</SelectItem>
                    <SelectItem value="urgent">{t('notice.severity.urgent')}</SelectItem>
                  </SelectContent>
                </Select>
                <p className="text-muted-foreground text-xs">
                  {t('gpuAnalysis.dialog.confirmAndStop.announcementHint')}
                </p>
              </div>
            ) : null}
          </>
        ) : null}
      </div>

      <AlertDialogFooter>
        <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
        <AlertDialogAction
          variant="destructive"
          disabled={announcementInvalid}
          onClick={() => {
            onConfirm(
              canStop && publishAnnouncement
                ? {
                    title: trimmedTitle,
                    content: trimmedContent,
                    severity,
                    category: t('gpuAnalysis.dialog.confirmAndStop.defaultAnnouncementCategory'),
                  }
                : undefined
            )
          }}
        >
          {canStop ? t('gpuAnalysis.actions.confirmAndStop') : t('gpuAnalysis.actions.confirm')}
        </AlertDialogAction>
      </AlertDialogFooter>
    </AlertDialogContent>
  )
}
