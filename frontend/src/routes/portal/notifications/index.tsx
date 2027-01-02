import { createFileRoute } from '@tanstack/react-router'
import { t } from 'i18next'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'

import PageTitle from '@/components/layout/page-title'
import { NoticeDetailDialog } from '@/components/notice/notice-detail-dialog'
import { NoticeListItem } from '@/components/notice/notice-list-item'

import type { INotice } from '@/services/api/notice'

import { useNoticeActions, useNotices } from '@/hooks/use-notices'

export const Route = createFileRoute('/portal/notifications/')({
  component: NotificationsPage,
  loader: () => ({ crumb: t('navigation.notificationCenter') }),
})

type NoticeTab = 'all' | 'unread' | 'platform' | 'personal'

function NotificationsPage() {
  const { t: translate } = useTranslation()
  const { items, unreadCount } = useNotices()
  const { markRead, markAllRead } = useNoticeActions()
  const [tab, setTab] = useState<NoticeTab>('all')
  const [detail, setDetail] = useState<INotice | null>(null)
  const [detailOpen, setDetailOpen] = useState(false)
  const filtered = items.filter((notice) => {
    if (tab === 'unread') return notice.audience === 'user' && !notice.read
    if (tab === 'platform') return notice.audience === 'platform'
    if (tab === 'personal') return notice.audience === 'user'
    return true
  })

  const openNotice = (notice: INotice) => {
    setDetail(notice)
    setDetailOpen(true)
    if (notice.audience === 'user' && !notice.read) {
      markRead.mutate(notice.id)
    }
  }

  return (
    <div className="mx-auto flex w-full max-w-[960px] flex-col gap-5">
      <PageTitle
        title={translate('notice.center.title')}
        description={translate('notice.center.description')}
      >
        <Button
          variant="outline"
          disabled={unreadCount === 0 || markAllRead.isPending}
          onClick={() => {
            markAllRead.mutate(undefined, {
              onSuccess: () => toast.success(translate('notice.toast.allRead')),
            })
          }}
        >
          {translate('notice.center.markAllRead')}
        </Button>
      </PageTitle>

      <Tabs value={tab} onValueChange={(value) => setTab(value as NoticeTab)}>
        <TabsList className="w-fit">
          <TabsTrigger value="all">{translate('notice.tabs.all')}</TabsTrigger>
          <TabsTrigger value="unread">
            {translate('notice.tabs.unread')} ({unreadCount})
          </TabsTrigger>
          <TabsTrigger value="platform">{translate('notice.tabs.platform')}</TabsTrigger>
          <TabsTrigger value="personal">{translate('notice.tabs.personal')}</TabsTrigger>
        </TabsList>
      </Tabs>

      <div className="rounded-lg border p-1">
        {filtered.length === 0 ? (
          <p className="text-muted-foreground py-12 text-center text-sm">
            {translate('notice.empty')}
          </p>
        ) : (
          filtered.map((notice) => (
            <NoticeListItem key={notice.id} notice={notice} onOpen={openNotice} />
          ))
        )}
      </div>

      <NoticeDetailDialog notice={detail} open={detailOpen} onOpenChange={setDetailOpen} />
    </div>
  )
}
