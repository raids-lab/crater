// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { useQuery } from '@tanstack/react-query'
import { CopyIcon, RefreshCwIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'

import { buildRemoteQueryKey } from '@/components/query-table/remote-state'

import { apiAdminCronJobRecordPage } from '@/services/api/vcjob'

import CleanupActionList from './cleanup-action-list'
import CronJobRecordStatus from './cronjob-record-status'

export default function CronJobRecordDetail({
  executionId,
  formatDate,
  onClose,
}: {
  executionId: number
  formatDate: (date: string) => string
  onClose: () => void
}) {
  const { t } = useTranslation()
  const params = { page: 1, page_size: 1, filters: { id: [String(executionId)] } }
  const recordQuery = useQuery({
    queryKey: buildRemoteQueryKey('admin-cronjob-records', params),
    queryFn: async ({ signal }) => {
      const { data } = await apiAdminCronJobRecordPage(params, {}, signal)
      return data.items.find((item) => item.ID === executionId) ?? null
    },
    refetchOnMount: 'always',
    refetchInterval: (query) => (query.state.data?.status === 'running' ? 5_000 : false),
  })
  const record = recordQuery.data
  const data = record?.jobData

  const copyExecutionData = async () => {
    try {
      await navigator.clipboard.writeText(JSON.stringify(data, undefined, 2))
      toast.success(t('cronJob.record.table.copySuccess'))
    } catch (error) {
      toast.error(t('cronJob.record.table.copyError') + error)
    }
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <DialogContent className="max-h-[90dvh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t('cronPolicy.executionDetails')}</DialogTitle>
          <DialogDescription>
            {record?.name ?? t('cronPolicy.executionId', { id: executionId })}
          </DialogDescription>
        </DialogHeader>
        {recordQuery.isPending && <p role="status">{t('common.loading')}</p>}
        {recordQuery.isError && <p role="alert">{t('cronPolicy.executionRefreshFailed')}</p>}
        {record === null && !recordQuery.isError && (
          <p role="status">{t('cronPolicy.executionMissing')}</p>
        )}
        {record && (
          <>
            <CronJobRecordStatus status={record.status} />
            <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 text-sm">
              {data?.trigger && (
                <>
                  <dt className="text-muted-foreground">{t('cronPolicy.trigger')}</dt>
                  <dd>{t(`cronPolicy.trigger.${data.trigger}`)}</dd>
                </>
              )}
              {data?.operator && (
                <>
                  <dt className="text-muted-foreground">{t('cronPolicy.operator')}</dt>
                  <dd className="break-all">{data.operator.username || data.operator.userId}</dd>
                </>
              )}
              <dt className="text-muted-foreground">{t('cronPolicy.startedAt')}</dt>
              <dd>{formatDate(record.executeTime)}</dd>
              {data?.finishedAt && (
                <>
                  <dt className="text-muted-foreground">{t('cronPolicy.finishedAt')}</dt>
                  <dd>{formatDate(data.finishedAt)}</dd>
                </>
              )}
            </dl>
            {record.message && <p className="text-sm">{record.message}</p>}
            {data && <CleanupActionList actions={data} />}
            {data?.parameters && (
              <details className="text-sm">
                <summary className="cursor-pointer font-medium">
                  {t('cronPolicy.executionParameters')}
                </summary>
                <pre className="mt-2 max-h-40 overflow-auto rounded-md border px-3 py-2 text-xs">
                  {JSON.stringify(data.parameters, undefined, 2)}
                </pre>
              </details>
            )}
          </>
        )}
        <DialogFooter>
          <Button
            variant="outline"
            disabled={recordQuery.isFetching}
            onClick={() => void recordQuery.refetch()}
          >
            <RefreshCwIcon aria-hidden className="size-4" />
            {t('common.refresh')}
          </Button>
          {data && (
            <Button variant="outline" onClick={copyExecutionData}>
              <CopyIcon aria-hidden className="size-4" />
              {t('cronPolicy.copyExecutionData')}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
