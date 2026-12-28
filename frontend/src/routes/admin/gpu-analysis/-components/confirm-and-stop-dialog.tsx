import { useEffect, useState } from 'react'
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

import type { IGpuAnalysis } from '@/services/api/gpu-analysis'
import type { IConfirmStopAnnouncement } from '@/services/api/gpu-analysis'
import { JobPhase } from '@/services/api/vcjob'

interface ConfirmAndStopDialogProps {
  record: IGpuAnalysis
  onConfirm: (announcement?: IConfirmStopAnnouncement) => void
}

export function ConfirmAndStopDialogContent({ record, onConfirm }: ConfirmAndStopDialogProps) {
  const { t } = useTranslation()
  const defaultTitle = t('gpuAnalysis.dialog.confirmAndStop.defaultAnnouncementTitle')
  const defaultContent = t('gpuAnalysis.dialog.confirmAndStop.defaultAnnouncementContent')
  const jobEnded = [
    JobPhase.Completed,
    JobPhase.Failed,
    JobPhase.Aborted,
    JobPhase.Terminated,
    JobPhase.Freed,
  ].includes(record.status)
  const jobAlreadyStopped = record.status === JobPhase.Deleted
  const [publishAnnouncement, setPublishAnnouncement] = useState(false)
  const [title, setTitle] = useState(defaultTitle)
  const [content, setContent] = useState(defaultContent)
  const [severity, setSeverity] = useState('important')

  useEffect(() => {
    setPublishAnnouncement(false)
    setTitle(defaultTitle)
    setContent(defaultContent)
    setSeverity('important')
  }, [defaultContent, defaultTitle, record.ID])

  return (
    <AlertDialogContent>
      <AlertDialogHeader>
        <AlertDialogTitle>
          {t('gpuAnalysis.dialog.confirmAndStop.title') || 'Confirm and Stop Job'}
        </AlertDialogTitle>
        <AlertDialogDescription>
          {t('gpuAnalysis.dialog.confirmAndStop.description', {
            name: record.JobName,
          }) ||
            `Are you sure you want to stop job ${record.Name} and mark it as confirmed violation?`}
        </AlertDialogDescription>
      </AlertDialogHeader>

      <div className="space-y-3">
        {jobEnded ? (
          <p className="text-muted-foreground text-sm">
            {t('gpuAnalysis.dialog.confirmAndStop.jobEndedHint')}
          </p>
        ) : (
          <>
            {jobAlreadyStopped ? (
              <p className="text-muted-foreground text-sm">
                {t('gpuAnalysis.dialog.confirmAndStop.alreadyStoppedHint')}
              </p>
            ) : null}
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
                  placeholder={t('notice.form.titlePlaceholder')}
                />
                <Textarea
                  value={content}
                  onChange={(event) => setContent(event.target.value)}
                  rows={3}
                  placeholder={t('notice.form.contentPlaceholder')}
                />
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
        )}
      </div>

      <AlertDialogFooter>
        <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
        <AlertDialogAction
          variant="destructive"
          onClick={() => {
            onConfirm(
              !jobEnded && publishAnnouncement
                ? {
                    title,
                    content,
                    severity,
                    category: t('gpuAnalysis.dialog.confirmAndStop.defaultAnnouncementCategory'),
                  }
                : undefined
            )
          }}
        >
          {t('gpuAnalysis.actions.confirmAndStop')}
        </AlertDialogAction>
      </AlertDialogFooter>
    </AlertDialogContent>
  )
}
