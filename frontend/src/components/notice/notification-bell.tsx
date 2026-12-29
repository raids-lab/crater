import { Link } from '@tanstack/react-router'
import { BellIcon } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'

import type { INotice } from '@/services/api/notice'

import { useNoticeActions, useNotices } from '@/hooks/use-notices'

import { NoticeDetailDialog } from './notice-detail-dialog'
import { NoticeListItem } from './notice-list-item'

type NoticeTab = 'all' | 'unread' | 'platform' | 'personal'

function filterNotices(notices: INotice[], tab: NoticeTab) {
  if (tab === 'unread') return notices.filter((n) => n.audience === 'user' && !n.read)
  if (tab === 'platform') return notices.filter((n) => n.audience === 'platform')
  if (tab === 'personal') return notices.filter((n) => n.audience === 'user')
  return notices
}

export function NotificationBell() {
  const { t } = useTranslation()
  const { items, unreadCount } = useNotices()
  const { markRead } = useNoticeActions()
  const [open, setOpen] = useState(false)
  const [tab, setTab] = useState<NoticeTab>('all')
  const [detail, setDetail] = useState<INotice | null>(null)
  const [detailOpen, setDetailOpen] = useState(false)
  const visible = useMemo(() => filterNotices(items, tab).slice(0, 6), [items, tab])

  const openNotice = (notice: INotice) => {
    setOpen(false)
    setDetail(notice)
    setDetailOpen(true)
    if (notice.audience === 'user' && !notice.read) {
      markRead.mutate(notice.id)
    }
  }

  return (
    <>
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger asChild>
          <Button
            variant="ghost"
            size="icon"
            className="relative size-8"
            aria-label={t('notice.bell.label')}
          >
            <BellIcon className="size-4" />
            {unreadCount > 0 ? (
              <Badge
                variant="destructive"
                className="absolute -top-1 -right-1 h-4 min-w-4 rounded-full px-1 text-[10px] leading-none"
              >
                {unreadCount > 99 ? '99+' : unreadCount}
              </Badge>
            ) : null}
          </Button>
        </PopoverTrigger>
        <PopoverContent align="end" className="w-[min(380px,calc(100vw-2rem))] p-0">
          <div className="border-b px-3 py-2">
            <div className="flex items-center justify-between gap-2">
              <span className="text-sm font-medium">{t('notice.bell.title')}</span>
              <span className="text-muted-foreground text-xs">
                {t('notice.bell.unread', { count: unreadCount })}
              </span>
            </div>
          </div>
          <Tabs value={tab} onValueChange={(value) => setTab(value as NoticeTab)}>
            <div className="px-3 pt-2">
              <TabsList className="grid w-full grid-cols-4">
                <TabsTrigger value="all">{t('notice.tabs.all')}</TabsTrigger>
                <TabsTrigger value="unread">{t('notice.tabs.unread')}</TabsTrigger>
                <TabsTrigger value="platform">{t('notice.tabs.platform')}</TabsTrigger>
                <TabsTrigger value="personal">{t('notice.tabs.personal')}</TabsTrigger>
              </TabsList>
            </div>
          </Tabs>
          <div className="max-h-[360px] overflow-y-auto p-2">
            {visible.length === 0 ? (
              <p className="text-muted-foreground px-2 py-6 text-center text-sm">
                {t('notice.empty')}
              </p>
            ) : (
              visible.map((notice) => (
                <NoticeListItem key={notice.id} notice={notice} onOpen={openNotice} />
              ))
            )}
          </div>
          <div className="border-t px-3 py-2 text-center">
            <Link
              to="/portal/notifications"
              className="text-primary text-xs hover:underline"
              onClick={() => setOpen(false)}
            >
              {t('notice.bell.viewAll')}
            </Link>
          </div>
        </PopoverContent>
      </Popover>
      <NoticeDetailDialog notice={detail} open={detailOpen} onOpenChange={setDetailOpen} />
    </>
  )
}
