import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useAtomValue } from 'jotai'
import { useMemo } from 'react'

import {
  type INotice,
  apiGetNotices,
  apiMarkAllNoticesRead,
  apiMarkNoticeRead,
} from '@/services/api/notice'

import { atomUserInfo } from '@/utils/store'

const NOTICE_REFETCH_INTERVAL = 30 * 1000

export function useNotices() {
  const user = useAtomValue(atomUserInfo)
  const username = user?.name ?? 'anonymous'
  const query = useQuery({
    queryKey: ['notices', username],
    queryFn: () => apiGetNotices().then((response) => response.data),
    refetchInterval: NOTICE_REFETCH_INTERVAL,
    staleTime: NOTICE_REFETCH_INTERVAL / 2,
    refetchOnWindowFocus: true,
    refetchIntervalInBackground: false,
  })
  const items = useMemo(() => query.data?.items ?? [], [query.data?.items])
  const announcements = useMemo(
    () => items.filter((notice) => notice.audience === 'platform'),
    [items]
  )
  const personal = useMemo(() => items.filter((notice) => notice.audience === 'user'), [items])
  return {
    query,
    items,
    announcements,
    personal,
    unreadCount: query.data?.unreadCount ?? 0,
  }
}

export function useNoticeActions() {
  const queryClient = useQueryClient()
  const markRead = useMutation({
    mutationFn: (id: number) => apiMarkNoticeRead(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['notices'] })
    },
  })
  const markAllRead = useMutation({
    mutationFn: () => apiMarkAllNoticesRead(),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['notices'] })
    },
  })
  return { markRead, markAllRead }
}

export function noticeIsUnread(notice: INotice) {
  return notice.audience === 'user' && !notice.read
}
