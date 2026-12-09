import { useAtomValue } from 'jotai'
import { useCallback } from 'react'
import { useLocalStorage } from 'usehooks-ts'

import type { INotice } from '@/services/api/notice'

import {
  NOTICE_HIDDEN_KEYS_PREFIX,
  noticePreferenceKey,
  pruneHiddenNoticeKeys,
} from '@/utils/notice-preferences'
import { atomUserInfo } from '@/utils/store'

const EMPTY_HIDDEN_KEYS: string[] = []

export function useNoticePreferences() {
  const user = useAtomValue(atomUserInfo)
  const userSuffix = encodeURIComponent(user?.name || 'anonymous')
  const [hiddenKeys, setHiddenKeys] = useLocalStorage<string[]>(
    `${NOTICE_HIDDEN_KEYS_PREFIX}:${userSuffix}`,
    EMPTY_HIDDEN_KEYS
  )

  const hideNotice = (notice: INotice) => {
    const key = noticePreferenceKey(notice)
    setHiddenKeys((current) => (current.includes(key) ? current : [...current, key]))
  }

  const hideAll = (notices: INotice[]) => {
    const keys = notices.map(noticePreferenceKey)
    setHiddenKeys((current) => Array.from(new Set([...current, ...keys])))
  }

  const pruneHiddenNotices = useCallback(
    (notices: INotice[]) => {
      const nextKeys = pruneHiddenNoticeKeys(hiddenKeys, notices)
      if (nextKeys !== hiddenKeys) {
        setHiddenKeys(nextKeys)
      }
    },
    [hiddenKeys, setHiddenKeys]
  )

  return { hiddenKeys, hideNotice, hideAll, pruneHiddenNotices }
}
