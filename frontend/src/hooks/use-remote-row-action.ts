// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { useCallback, useLayoutEffect, useRef, useState } from 'react'

import type { IPage } from '@/services/types'

// Dialogs outside the table need the same page and row ownership as its actions.
export function useRemoteRowAction<Row, Action>(
  scope: string,
  query: { data?: IPage<Row>; isSuccess: boolean; isPlaceholderData: boolean },
  contains: (rows: Row[], action: Action) => boolean
) {
  const [selection, setSelection] = useState<{ scope: string; action: Action } | null>(null)
  const valid =
    selection &&
    selection.scope === scope &&
    query.isSuccess &&
    !query.isPlaceholderData &&
    query.data &&
    contains(query.data.items, selection.action)
  if (selection && !valid) setSelection(null)

  const active = valid ? selection : null
  const current = useRef(active)
  useLayoutEffect(() => {
    current.current = active
    return () => {
      current.current = null
    }
  }, [active])
  const select = useCallback(
    (action: Action | null) => setSelection(action === null ? null : { scope, action }),
    [scope]
  )
  const requireCurrent = () => {
    if (!active || current.current !== active)
      throw new DOMException('Table selection changed', 'AbortError')
  }
  return [active?.action ?? null, select, requireCurrent] as const
}
