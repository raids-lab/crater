import { Link } from '@tanstack/react-router'
import { ExternalLinkIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'

import type { INotice } from '@/services/api/notice'

import { SEVERITY_META, noticeContent, noticeScopeLabel, noticeTitle } from './notice-utils'

interface NoticeDetailDialogProps {
  notice: INotice | null
  open: boolean
  onOpenChange: (open: boolean) => void
}

function RelatedNoticeLink({ notice }: { notice: INotice }) {
  const { t } = useTranslation()
  if (!notice.relatedType || !notice.relatedId) {
    return null
  }
  if (notice.relatedType === 'job') {
    return (
      <Link
        to="/portal/jobs/detail/$name"
        params={{ name: notice.relatedId }}
        className="text-primary inline-flex items-center gap-1 text-sm hover:underline"
      >
        {t('notice.detail.viewJob')}
        <ExternalLinkIcon className="size-3.5" />
      </Link>
    )
  }
  if (notice.relatedType === 'approval_order') {
    return (
      <Link
        to="/portal/more/orders/$id"
        params={{ id: notice.relatedId }}
        className="text-primary inline-flex items-center gap-1 text-sm hover:underline"
      >
        {t('notice.detail.viewOrder')}
        <ExternalLinkIcon className="size-3.5" />
      </Link>
    )
  }
  return null
}

export function NoticeDetailDialog({ notice, open, onOpenChange }: NoticeDetailDialogProps) {
  const { t, i18n } = useTranslation()
  if (!notice) {
    return null
  }
  const severity = SEVERITY_META[notice.severity]
  const Icon = severity.icon
  const formatDate = (value: string) =>
    new Intl.DateTimeFormat(i18n.language, { dateStyle: 'medium', timeStyle: 'short' }).format(
      new Date(value)
    )
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-[640px]">
        <DialogHeader>
          <div className="flex min-w-0 items-start gap-2">
            <Icon className={`mt-0.5 size-5 shrink-0 ${severity.className}`} />
            <div className="min-w-0 flex-1">
              <DialogTitle className="break-words">{noticeTitle(notice, t)}</DialogTitle>
              <DialogDescription className="mt-1 flex flex-wrap items-center gap-2">
                <Badge variant="outline" className={severity.badgeClassName}>
                  {t(severity.labelKey)}
                </Badge>
                {notice.category ? <Badge variant="secondary">{notice.category}</Badge> : null}
                <Badge variant="outline">{noticeScopeLabel(notice, t)}</Badge>
                {notice.source === 'system' ? (
                  <Badge variant="outline">{t('notice.source.system')}</Badge>
                ) : null}
              </DialogDescription>
            </div>
          </div>
        </DialogHeader>
        <div className="text-muted-foreground max-h-[60vh] overflow-y-auto text-sm break-words whitespace-pre-wrap">
          {noticeContent(notice, t)}
        </div>
        <div className="text-muted-foreground flex flex-wrap items-center gap-x-3 gap-y-1 text-xs">
          <span>
            {t('notice.detail.createdAt')}: {formatDate(notice.createdAt)}
          </span>
          <span>
            {t('notice.detail.updatedAt')}: {formatDate(notice.updatedAt)}
          </span>
          <RelatedNoticeLink notice={notice} />
        </div>
      </DialogContent>
    </Dialog>
  )
}
