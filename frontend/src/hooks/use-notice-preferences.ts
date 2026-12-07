import { useAtomValue } from 'jotai'
import { useCallback } from 'react'
import { useLocalStorage, useSessionStorage } from 'usehooks-ts'

import type { INotice } from '@/services/api/notice'

import {
  NOTICE_DISABLED_PREFIX,
  NOTICE_HIDDEN_KEYS_PREFIX,
  NOTICE_SESSION_CLOSED_PREFIX,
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
  const [disabled, setDisabled] = useLocalStorage<boolean>(
    `${NOTICE_DISABLED_PREFIX}:${userSuffix}`,
    false
  )
  const [closed, setClosed] = useSessionStorage<boolean>(
    `${NOTICE_SESSION_CLOSED_PREFIX}:${userSuffix}`,
    false
  )

  const hideNotice = (notice: INotice) => {
    const key = noticePreferenceKey(notice)
    setHiddenKeys((current) => (current.includes(key) ? current : [...current, key]))
  }

  const hideAll = () => {
    setDisabled(true)
  }

  const closeForSession = () => {
    setClosed(true)
  }

  const setEnabled = (enabled: boolean) => {
    setDisabled(!enabled)
    if (enabled) {
      setClosed(false)
    }
  }

  const restoreAll = () => {
    setHiddenKeys(EMPTY_HIDDEN_KEYS)
    setDisabled(false)
    setClosed(false)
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

  return {
    hiddenKeys,
    hiddenCount: hiddenKeys.length,
    disabled,
    closed,
    hideNotice,
    hideAll,
    closeForSession,
    setEnabled,
    restoreAll,
    pruneHiddenNotices,
  }
}
