import { useQuery } from '@tanstack/react-query'
import {
  BellOffIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  EyeOffIcon,
  MegaphoneIcon,
  MoreHorizontalIcon,
  XIcon,
} from 'lucide-react'
import { AnimatePresence, motion } from 'motion/react'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'

import { apiGetActiveNotices } from '@/services/api/notice'

import { useNoticePreferences } from '@/hooks/use-notice-preferences'

import { filterVisibleNotices, noticePreferenceKey } from '@/utils/notice-preferences'

const NOTICE_ROTATE_INTERVAL = 6000
const NOTICE_REFETCH_INTERVAL = 30 * 1000

export function NoticeBoard() {
  const { t } = useTranslation()
  const {
    hiddenKeys,
    disabled,
    closed,
    hideNotice,
    hideAll,
    closeForSession,
    setEnabled,
    pruneHiddenNotices,
  } = useNoticePreferences()
  const [index, setIndex] = useState(0)
  const [paused, setPaused] = useState(false)

  const noticesQuery = useQuery({
    queryKey: ['notices', 'active'],
    queryFn: () => apiGetActiveNotices().then((response) => response.data),
    enabled: !disabled && !closed,
    refetchInterval: NOTICE_REFETCH_INTERVAL,
    staleTime: NOTICE_REFETCH_INTERVAL,
  })

  const notices = useMemo(
    () => filterVisibleNotices(noticesQuery.data ?? [], hiddenKeys),
    [hiddenKeys, noticesQuery.data]
  )

  useEffect(() => {
    if (noticesQuery.data) {
      pruneHiddenNotices(noticesQuery.data)
    }
  }, [noticesQuery.data, pruneHiddenNotices])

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

  if (disabled || closed || noticesQuery.isPending || noticesQuery.isError) {
    return null
  }

  const currentIndex = notices.length === 0 ? 0 : Math.min(index, notices.length - 1)
  const current = notices[currentIndex]
  if (!current) {
    return null
  }

  const currentKey = noticePreferenceKey(current)
  const showControls = notices.length > 1

  const goPrevious = () => {
    setIndex((value) => (value - 1 + notices.length) % notices.length)
  }
  const goNext = () => {
    setIndex((value) => (value + 1) % notices.length)
  }

  return (
    <div
      role="region"
      aria-roledescription="carousel"
      aria-label={t('notice.banner.label')}
      className="border-highlight-blue/30 bg-highlight-blue/5 relative flex items-start gap-3 rounded-lg border p-3 pr-20 text-sm"
      onMouseEnter={() => setPaused(true)}
      onMouseLeave={() => setPaused(false)}
      onFocusCapture={() => setPaused(true)}
      onBlurCapture={() => setPaused(false)}
    >
      <MegaphoneIcon className="text-highlight-blue mt-0.5 size-4 shrink-0" />
      <div className="min-w-0 flex-1">
        <AnimatePresence mode="wait" initial={false}>
          <motion.div
            key={currentKey}
            initial={{ opacity: 0, y: -4 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{ opacity: 0, y: 4 }}
            transition={{ duration: 0.2 }}
            className="space-y-1"
          >
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <Badge variant="secondary" className="shrink-0">
                {t('notice.banner.label')}
              </Badge>
              <p className="line-clamp-1 min-w-0 flex-1 font-medium">{current.title}</p>
            </div>
            <p className="text-muted-foreground break-words whitespace-pre-wrap">
              {current.content}
            </p>
          </motion.div>
        </AnimatePresence>

        {showControls && (
          <div className="mt-2 flex items-center gap-1.5">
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
              {t('notice.banner.position', { current: currentIndex + 1, total: notices.length })}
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
            <div className="ml-1 flex items-center gap-1">
              {notices.map((notice, dotIndex) => (
                <button
                  key={noticePreferenceKey(notice)}
                  type="button"
                  aria-label={t('notice.banner.position', {
                    current: dotIndex + 1,
                    total: notices.length,
                  })}
                  aria-current={dotIndex === currentIndex}
                  className={`size-1.5 rounded-full transition-colors ${
                    dotIndex === currentIndex ? 'bg-highlight-blue' : 'bg-muted-foreground/30'
                  }`}
                  onClick={() => setIndex(dotIndex)}
                />
              ))}
            </div>
          </div>
        )}
      </div>

      <div className="absolute top-2 right-2 flex items-center gap-1">
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              variant="ghost"
              size="icon"
              className="size-7"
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
                hideAll()
                toast.success(t('notice.toast.hiddenAll'), {
                  action: {
                    label: t('notice.toast.undo'),
                    onClick: () => setEnabled(true),
                  },
                })
              }}
            >
              <BellOffIcon />
              {t('notice.banner.hideAll')}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
        <Button
          variant="ghost"
          size="icon"
          className="size-7"
          aria-label={t('notice.banner.close')}
          onClick={() => {
            closeForSession()
            toast.success(t('notice.toast.hiddenSession'), {
              action: {
                label: t('notice.toast.undo'),
                onClick: () => setEnabled(true),
              },
            })
          }}
        >
          <XIcon className="size-4" />
        </Button>
      </div>
    </div>
  )
}
