import { ChevronLeftIcon, ChevronRightIcon, EyeOffIcon, MoreHorizontalIcon } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'

import { useNoticePreferences } from '@/hooks/use-notice-preferences'
import { useNotices } from '@/hooks/use-notices'

import { filterVisibleNotices } from '@/utils/notice-preferences'

import { NoticeDetailDialog } from './notice-detail-dialog'
import { SEVERITY_META, noticeContent, noticeTitle } from './notice-utils'

const NOTICE_ROTATE_INTERVAL = 6000

export function NoticeBoard() {
  const { t } = useTranslation()
  const { announcements, query } = useNotices()
  const { hiddenKeys, hideNotice, hideAll, pruneHiddenNotices } = useNoticePreferences()
  const [index, setIndex] = useState(0)
  const [paused, setPaused] = useState(false)
  const [detailOpen, setDetailOpen] = useState(false)

  const notices = useMemo(
    () => filterVisibleNotices(announcements, hiddenKeys),
    [announcements, hiddenKeys]
  )

  useEffect(() => {
    // Before the first successful fetch, announcements is an empty fallback;
    // pruning then would erase the user's persisted hidden notice keys.
    if (!query.isSuccess || !query.data) {
      return
    }
    pruneHiddenNotices(announcements)
  }, [announcements, pruneHiddenNotices, query.data, query.isSuccess])

  useEffect(() => {
    setIndex((current) => (notices.length === 0 ? 0 : Math.min(current, notices.length - 1)))
  }, [notices.length])

  useEffect(() => {
    if (notices.length <= 1 || paused) {
      return
    }
    const timer = window.setInterval(() => {
      setIndex((current) => (current + 1) % notices.length)
    }, NOTICE_ROTATE_INTERVAL)
    return () => window.clearInterval(timer)
  }, [notices.length, paused])

  const current = notices[Math.min(index, Math.max(0, notices.length - 1))]
  if (!current) {
    return null
  }
  const severity = SEVERITY_META[current.severity]
  const SeverityIcon = severity.icon
  const goPrevious = () => setIndex((value) => (value - 1 + notices.length) % notices.length)
  const goNext = () => setIndex((value) => (value + 1) % notices.length)

  return (
    <div
      role="region"
      aria-roledescription="carousel"
      aria-label={t('notice.banner.label')}
      className="border-border bg-muted/30 flex min-h-11 shrink-0 items-center gap-2 rounded-lg border px-3 py-1.5 text-sm"
      onMouseEnter={() => setPaused(true)}
      onMouseLeave={() => setPaused(false)}
      onFocusCapture={() => setPaused(true)}
      onBlurCapture={() => setPaused(false)}
    >
      <SeverityIcon className={`size-4 shrink-0 ${severity.className}`} />
      <button
        type="button"
        className="flex min-w-0 flex-1 items-center gap-2 text-left"
        onClick={() => setDetailOpen(true)}
      >
        <span className="max-w-[45%] shrink-0 truncate font-medium">{noticeTitle(current, t)}</span>
        <span className="text-muted-foreground min-w-0 truncate">{noticeContent(current, t)}</span>
      </button>

      {notices.length > 1 ? (
        <div className="flex shrink-0 items-center gap-1">
          <Button
            variant="ghost"
            size="icon"
            className="size-7"
            aria-label={t('notice.banner.previous')}
            onClick={goPrevious}
          >
            <ChevronLeftIcon className="size-4" />
          </Button>
          <span className="text-muted-foreground text-xs">
            {t('notice.banner.position', { current: index + 1, total: notices.length })}
          </span>
          <Button
            variant="ghost"
            size="icon"
            className="size-7"
            aria-label={t('notice.banner.next')}
            onClick={goNext}
          >
            <ChevronRightIcon className="size-4" />
          </Button>
        </div>
      ) : null}

      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            variant="ghost"
            size="icon"
            className="size-7 shrink-0"
            aria-label={t('notice.banner.more')}
          >
            <MoreHorizontalIcon className="size-4" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem
            onClick={() => {
              hideNotice(current)
              toast.success(t('notice.toast.hiddenOne'))
            }}
          >
            <EyeOffIcon />
            {t('notice.banner.hideOne')}
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem
            onClick={() => {
              hideAll(notices)
              toast.success(t('notice.toast.hiddenAll'))
            }}
          >
            <EyeOffIcon />
            {t('notice.banner.hideAll')}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>

      <NoticeDetailDialog notice={current} open={detailOpen} onOpenChange={setDetailOpen} />
    </div>
  )
}
