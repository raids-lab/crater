import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'

import { TimeDistance } from '@/components/custom/time-distance'

import type { INotice } from '@/services/api/notice'

import { SEVERITY_META, noticeContent, noticeScopeLabel, noticeTitle } from './notice-utils'

interface NoticeListItemProps {
  notice: INotice
  onOpen: (notice: INotice) => void
}

export function NoticeListItem({ notice, onOpen }: NoticeListItemProps) {
  const { t } = useTranslation()
  const severity = SEVERITY_META[notice.severity]
  const Icon = severity.icon
  const unread = notice.audience === 'user' && !notice.read
  return (
    <button
      type="button"
      className="hover:bg-muted/60 flex w-full min-w-0 items-start gap-2 rounded-md px-2 py-2 text-left transition-colors"
      onClick={() => onOpen(notice)}
    >
      <span className="relative mt-0.5 shrink-0">
        <Icon className={`size-4 ${severity.className}`} />
        {unread ? (
          <span className="bg-highlight-red absolute -top-1 -right-1 size-1.5 rounded-full" />
        ) : null}
      </span>
      <span className="min-w-0 flex-1">
        <span className="flex min-w-0 items-center gap-2">
          <span className={`truncate text-sm ${unread ? 'font-medium' : ''}`}>
            {noticeTitle(notice, t)}
          </span>
          <Badge variant="outline" className="shrink-0 text-[10px]">
            {noticeScopeLabel(notice, t)}
          </Badge>
        </span>
        <span className="text-muted-foreground mt-0.5 line-clamp-2 text-xs break-words">
          {noticeContent(notice, t)}
        </span>
        <span className="text-muted-foreground mt-1 flex items-center gap-2 text-[11px]">
          <TimeDistance date={notice.createdAt} />
          {notice.category ? <span>{notice.category}</span> : null}
        </span>
      </span>
    </button>
  )
}
