export const NOTICE_HIDDEN_KEYS_PREFIX = 'crater-notice-hidden-keys'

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
