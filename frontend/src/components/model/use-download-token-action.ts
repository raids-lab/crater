// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { useMutation } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  type ModelDownload,
  apiResumeModelDownload,
  apiRetryModelDownload,
} from '@/services/api/modeldownload'
import { assertAccountListScope } from '@/services/query/account-list-scope'

import { useRemoteRowAction } from '@/hooks/use-remote-row-action'

import { showErrorToast } from '@/utils/toast'

type Target = { action: 'resume' | 'retry'; download: ModelDownload }

export function useDownloadTokenAction(
  scope: string,
  rows: ModelDownload[] | undefined,
  isCurrentScope: () => boolean,
  refresh: () => Promise<void>
) {
  const { t } = useTranslation()
  const [target, select, checkTarget] = useRemoteRowAction(
    scope,
    { data: rows && { items: rows }, isSuccess: !!rows, isPlaceholderData: false },
    (items, selection: Target) =>
      items.some(
        (row) =>
          row.id === selection.download.id &&
          row.canManage &&
          row.status === (selection.action === 'resume' ? 'Paused' : 'Failed')
      )
  )
  const mutation = useMutation({
    mutationFn: ({
      selection,
      token,
      revision,
      check,
    }: {
      selection: Target
      token?: string
      revision?: string
      check: () => void
    }) => {
      check()
      const request = { id: selection.download.id, token, revision }
      return selection.action === 'resume'
        ? apiResumeModelDownload(request)
        : apiRetryModelDownload(request)
    },
    onSuccess: async (_, { selection }) => {
      select(null)
      await refresh()
      toast.success(
        t(
          selection.action === 'resume'
            ? 'modelDownload.action.resumeSuccess'
            : 'modelDownload.action.retrySuccess'
        )
      )
    },
    onError: showErrorToast,
  })
  const submit = (token?: string, revision?: string) => {
    if (target)
      mutation.mutate({
        selection: target,
        token,
        revision,
        check: () => {
          assertAccountListScope(isCurrentScope)
          checkTarget()
        },
      })
  }
  return { target, select, submit, isPending: mutation.isPending }
}
