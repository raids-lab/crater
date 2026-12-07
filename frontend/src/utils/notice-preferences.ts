export const NOTICE_HIDDEN_KEYS_PREFIX = 'crater-notice-hidden-keys'
export const NOTICE_DISABLED_PREFIX = 'crater-notice-disabled'
export const NOTICE_SESSION_CLOSED_PREFIX = 'crater-notice-session-closed'

export interface NoticePreferenceTarget {
  id: number
  updatedAt: string
}

export const noticePreferenceKey = (notice: NoticePreferenceTarget): string =>
  `${notice.id}:${notice.updatedAt}`

export function isNoticeHidden(notice: NoticePreferenceTarget, hiddenKeys: string[]): boolean {
  return hiddenKeys.includes(noticePreferenceKey(notice))
}

export function filterVisibleNotices<T extends NoticePreferenceTarget>(
  notices: T[],
  hiddenKeys: string[]
): T[] {
  return notices.filter((notice) => !isNoticeHidden(notice, hiddenKeys))
}

export function pruneHiddenNoticeKeys<T extends NoticePreferenceTarget>(
  hiddenKeys: string[],
  notices: T[]
): string[] {
  const activeKeys = new Set(notices.map(noticePreferenceKey))
  const nextKeys = hiddenKeys.filter((key) => activeKeys.has(key))
  return nextKeys.length === hiddenKeys.length ? hiddenKeys : nextKeys
}

export function resetNoticeSessionState(): void {
  if (typeof window === 'undefined') {
    return
  }
  try {
    const keys: string[] = []
    for (let index = 0; index < window.sessionStorage.length; index += 1) {
      const key = window.sessionStorage.key(index)
      if (key?.startsWith(NOTICE_SESSION_CLOSED_PREFIX)) {
        keys.push(key)
      }
    }
    for (const key of keys) {
      window.sessionStorage.removeItem(key)
    }
  } catch {
    // Storage may be unavailable in private browsing modes; notices still work.
  }
}
