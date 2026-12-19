// Copyright 2026 The Crater Project Team, RAIDS-Lab
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

export function ListQueryField({
  query,
  children,
  errorMessage,
  loadingMessage,
}: {
  query: {
    isError: boolean
    isPending: boolean
    isFetching: boolean
    refetch: () => Promise<unknown>
  }
  children: ReactNode
  errorMessage?: ReactNode
  loadingMessage?: ReactNode
}) {
  const { t } = useTranslation()
  if (query.isError) {
    return (
      <div role="alert" className="flex items-center gap-2 text-sm">
        {errorMessage ?? t('dataList.loadError')}
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={query.isFetching}
          onClick={() => void query.refetch()}
        >
          {t('dataList.retry')}
        </Button>
      </div>
    )
  }
  if (query.isPending)
    return (
      <p role="status" className="text-muted-foreground text-sm">
        {loadingMessage ?? t('common.loading')}
      </p>
    )
  return children
}
