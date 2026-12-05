/**
 * Copyright 2025 RAIDS Lab
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
// i18n-processed-v1.1.0
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query'
import { ColumnDef } from '@tanstack/react-table'
import { endOfDay, isSameDay, startOfDay } from 'date-fns'
import { enUS, ja, ko, zhCN } from 'date-fns/locale'
import { CalendarIcon, CopyIcon, Trash2Icon } from 'lucide-react'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { DateRange } from 'react-day-picker'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { Calendar } from '@/components/ui/calendar'
import { Card, CardContent } from '@/components/ui/card'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'

import { DataTableColumnHeader } from '@/components/query-table/column-header'
import { RemoteDataTable } from '@/components/query-table/remote'
import { buildRemoteQueryKey } from '@/components/query-table/remote-state'
import { DataTableToolbarConfig } from '@/components/query-table/toolbar'

import {
  CRONJOB_RECORD_STATUSES,
  CronJobRecord,
  apiAdminCronJobRecordDelete,
  apiAdminCronJobRecordPage,
  apiAdminCronJobRecordTimeRange,
} from '@/services/api/vcjob'
import type { IPage } from '@/services/types'

import useRemoteTableState from '@/hooks/use-remote-table-state'

import CleanupActionList from './cleanup-action-list'
import CronJobRecordStatus from './cronjob-record-status'

const calendarLocales = { en: enUS, ja, ko, zh: zhCN }

export default function CronJobRecordsTable({ filteredJobNames }: { filteredJobNames?: string[] }) {
  const { t, i18n } = useTranslation()
  const calendarLocale = calendarLocales[i18n.resolvedLanguage as keyof typeof calendarLocales]
  const queryClient = useQueryClient()
  const tableState = useRemoteTableState('admin_cronjob_records', {
    sorting: [{ id: 'executeTime', desc: true }],
  })

  // 定义状态选项（使用 i18n）
  const cronJobRecordStatuses = useMemo(
    () =>
      CRONJOB_RECORD_STATUSES.map((value) => ({
        value,
        label: t(`cronJob.record.table.${value}`),
      })),
    [t]
  )
  const [dateRange, setDateRange] = useState<DateRange | undefined>()
  const [minDate, setMinDate] = useState<Date | undefined>()
  const [maxDate, setMaxDate] = useState<Date | undefined>()
  const [deleteDialogOpen, setDeleteDialogOpen] = useState(false)
  const [daysToDelete, setDaysToDelete] = useState<number>(1)
  const [selectedRecord, setSelectedRecord] = useState<CronJobRecord | null>(null)

  // 加载时间范围
  useEffect(() => {
    const loadTimeRange = async () => {
      try {
        const res = await apiAdminCronJobRecordTimeRange()
        if (res.code === 0 && res.data) {
          if (res.data.startTime) {
            setMinDate(startOfDay(new Date(res.data.startTime)))
          }
          if (res.data.endTime) {
            setMaxDate(endOfDay(new Date(res.data.endTime)))
          }
        }
      } catch (error) {
        toast.error(t('cronJob.record.table.loadTimeRangeError') + error)
      }
    }
    loadTimeRange()
  }, [t])

  const recordQueryOptions = useMemo(
    () => ({
      startTime: dateRange?.from?.toISOString(),
      endTime: dateRange?.from ? endOfDay(dateRange.to ?? dateRange.from).toISOString() : undefined,
      scopeNames: filteredJobNames,
    }),
    [dateRange, filteredJobNames]
  )

  const recordsQuery = useQuery<IPage<CronJobRecord>, Error>({
    queryKey: [
      ...buildRemoteQueryKey('admin-cronjob-records', tableState.params),
      recordQueryOptions,
    ],
    queryFn: ({ signal }) =>
      apiAdminCronJobRecordPage(tableState.params, recordQueryOptions, signal).then(
        (response) => response.data
      ),
    placeholderData: keepPreviousData,
    refetchInterval: 30000, // 每30秒自动刷新
  })

  // 工具函数
  const formatDate = (dateStr: string) => {
    if (!dateStr) return '-'
    const date = new Date(dateStr)
    return date.toLocaleString('zh-CN', {
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
    })
  }

  const copyToClipboard = useCallback(
    async (text: string) => {
      try {
        await navigator.clipboard.writeText(text)
        toast.success(t('cronJob.record.table.copySuccess'))
      } catch (error) {
        toast.error(t('cronJob.record.table.copyError') + error)
      }
    },
    [t]
  )

  const formatJobData = (jobData: unknown): string => {
    return JSON.stringify(jobData, undefined, 2)
  }

  const handleDeleteRecords = async () => {
    try {
      const endTime = new Date()
      endTime.setUTCDate(endTime.getUTCDate() - daysToDelete)

      const res = await apiAdminCronJobRecordDelete({
        endTime: endTime.toISOString(),
      })

      if (res.code === 0 && res.data) {
        const deletedCount = parseInt(res.data.deleted, 10) || 0
        toast.success(t('cronJob.record.table.deleteSuccess', { count: deletedCount }))
        setDeleteDialogOpen(false)
        await queryClient.invalidateQueries({ queryKey: ['remote-list', 'admin-cronjob-records'] })
      } else {
        toast.error(t('cronJob.record.table.deleteError') + res.msg)
      }
    } catch (error) {
      toast.error(t('cronJob.record.table.deleteError') + error)
    }
  }

  // 定义表格列
  const columns = useMemo<ColumnDef<CronJobRecord>[]>(() => {
    const getHeader = (key: string): string => {
      switch (key) {
        case 'name':
          return t('cronJob.record.table.jobName')
        case 'executeTime':
          return t('cronJob.record.table.executeTime')
        case 'status':
          return t('cronJob.record.table.status')
        case 'message':
          return t('cronJob.record.table.message')
        case 'affected':
          return t('cronJob.record.table.affected')
        default:
          return key
      }
    }

    return [
      {
        accessorKey: 'name',
        header: ({ column }) => <DataTableColumnHeader column={column} title={getHeader('name')} />,
        cell: ({ row }) => <div className="font-mono text-sm">{row.getValue('name')}</div>,
      },
      {
        accessorKey: 'executeTime',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('executeTime')} />
        ),
        cell: ({ row }) => <div>{formatDate(row.getValue('executeTime'))}</div>,
        sortingFn: 'datetime',
      },
      {
        accessorKey: 'status',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('status')} />
        ),
        cell: ({ row }) => <CronJobRecordStatus status={row.getValue('status')} />,
        filterFn: (row, id, value) => {
          return (value as string[]).includes(row.getValue(id))
        },
      },
      {
        accessorKey: 'message',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('message')} />
        ),
        cell: ({ row }) => {
          const message = row.getValue<string>('message')
          return (
            <div className="max-w-xs truncate" title={message}>
              {message || '-'}
            </div>
          )
        },
        enableSorting: false,
      },
      {
        id: 'affected',
        header: () => <div className="text-xs">{getHeader('affected')}</div>,
        cell: ({ row }) => {
          const record = row.original
          const data = record.jobData
          if (!data || !(data.trigger || data.deleted?.length || data.reminded?.length)) {
            return <div>-</div>
          }
          return (
            <Button variant="ghost" size="sm" onClick={() => setSelectedRecord(record)}>
              {data.trigger
                ? t('cronPolicy.executionId', { id: record.ID })
                : t('cronPolicy.executionDetails')}
            </Button>
          )
        },
        enableSorting: false,
      },
    ]
  }, [t])

  // 配置 Toolbar
  const toolbarConfig: DataTableToolbarConfig = {
    globalSearch: {
      enabled: true,
    },
    filterOptions: [
      {
        key: 'status',
        title: t('cronJob.record.table.statusFilter'),
        option: cronJobRecordStatuses,
        remoteFacets: true,
      },
    ],
    getHeader: (key: string) => {
      switch (key) {
        case 'name':
          return t('cronJob.record.table.jobName')
        case 'executeTime':
          return t('cronJob.record.table.executeTime')
        case 'status':
          return t('cronJob.record.table.status')
        case 'message':
          return t('cronJob.record.table.message')
        case 'affected':
          return t('cronJob.record.table.affected')
        default:
          return key
      }
    },
  }

  return (
    <section aria-labelledby="cronjob-records-heading" className="space-y-3">
      <h2 id="cronjob-records-heading" className="text-foreground text-lg font-semibold">
        {t('cronJob.record.table.recordsTitle')}
      </h2>
      <Card className="p-0 shadow-none">
        <CardContent className="p-4 sm:p-5">
          <RemoteDataTable
            query={recordsQuery}
            state={tableState}
            columns={columns}
            getRowId={(row) => String(row.ID)}
            toolbarConfig={toolbarConfig}
            withI18n={true}
            briefChildren={
              <div className="flex flex-wrap items-center justify-between gap-4">
                <div className="flex flex-wrap items-center gap-2">
                  <Popover>
                    <PopoverTrigger asChild>
                      <Button
                        variant="outline"
                        className="justify-start text-left"
                        aria-label={t('cronJob.record.table.dateRange')}
                      >
                        <CalendarIcon className="mr-2 h-4 w-4" />
                        {dateRange?.from ? (
                          dateRange.to && !isSameDay(dateRange.from, dateRange.to) ? (
                            <>
                              {dateRange.from.toLocaleDateString()} -{' '}
                              {dateRange.to.toLocaleDateString()}
                            </>
                          ) : (
                            dateRange.from.toLocaleDateString()
                          )
                        ) : (
                          <span>{t('cronJob.record.table.selectDateRange')}</span>
                        )}
                      </Button>
                    </PopoverTrigger>
                    <PopoverContent className="w-auto p-0" align="start">
                      <Calendar
                        mode="range"
                        locale={calendarLocale}
                        selected={dateRange}
                        onSelect={(value) => {
                          setDateRange(value)
                          tableState.setPagination((current) => ({ ...current, pageIndex: 0 }))
                        }}
                        numberOfMonths={1}
                        fromDate={minDate}
                        toDate={maxDate}
                        disabled={(date) => {
                          if (minDate && date < minDate) return true
                          if (maxDate && date > maxDate) return true
                          return false
                        }}
                      />
                    </PopoverContent>
                  </Popover>
                  {(dateRange?.from || dateRange?.to) && (
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => {
                        setDateRange(undefined)
                        tableState.setPagination((current) => ({ ...current, pageIndex: 0 }))
                      }}
                    >
                      {t('cronJob.record.table.clearDate')}
                    </Button>
                  )}
                </div>

                <AlertDialog open={deleteDialogOpen} onOpenChange={setDeleteDialogOpen}>
                  <DropdownMenu>
                    <DropdownMenuTrigger asChild>
                      <Button variant="outline" className="text-destructive" size="sm">
                        <Trash2Icon className="mr-2 h-4 w-4" />
                        {t('cronJob.record.table.deleteRecords')}
                      </Button>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent>
                      <DropdownMenuItem
                        onClick={() => {
                          setDaysToDelete(1)
                          setDeleteDialogOpen(true)
                        }}
                      >
                        {t('cronJob.record.table.delete1DayBefore')}
                      </DropdownMenuItem>
                      <DropdownMenuItem
                        onClick={() => {
                          setDaysToDelete(7)
                          setDeleteDialogOpen(true)
                        }}
                      >
                        {t('cronJob.record.table.delete7DaysBefore')}
                      </DropdownMenuItem>
                      <DropdownMenuItem
                        onClick={() => {
                          setDaysToDelete(15)
                          setDeleteDialogOpen(true)
                        }}
                      >
                        {t('cronJob.record.table.delete15DaysBefore')}
                      </DropdownMenuItem>
                    </DropdownMenuContent>
                  </DropdownMenu>
                  <AlertDialogContent>
                    <AlertDialogHeader>
                      <AlertDialogTitle>
                        {t('cronJob.record.table.deleteConfirmTitle')}
                      </AlertDialogTitle>
                      <AlertDialogDescription>
                        {t('cronJob.record.table.deleteConfirmMessage', { days: daysToDelete })}
                      </AlertDialogDescription>
                    </AlertDialogHeader>
                    <AlertDialogFooter>
                      <AlertDialogCancel>{t('cronJob.record.table.cancel')}</AlertDialogCancel>
                      <AlertDialogAction onClick={handleDeleteRecords}>
                        {t('cronJob.record.table.confirmDelete')}
                      </AlertDialogAction>
                    </AlertDialogFooter>
                  </AlertDialogContent>
                </AlertDialog>
              </div>
            }
          />
        </CardContent>
      </Card>
      <Dialog
        open={!!selectedRecord}
        onOpenChange={(open) => {
          if (!open) setSelectedRecord(null)
        }}
      >
        <DialogContent className="max-h-[90dvh] overflow-y-auto">
          {selectedRecord?.jobData && (
            <>
              <DialogHeader>
                <DialogTitle>{t('cronPolicy.executionDetails')}</DialogTitle>
                <DialogDescription>{selectedRecord.name}</DialogDescription>
              </DialogHeader>
              <CronJobRecordStatus status={selectedRecord.status} />
              <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 text-sm">
                {selectedRecord.jobData.trigger && (
                  <>
                    <dt className="text-muted-foreground">{t('cronPolicy.trigger')}</dt>
                    <dd>{t(`cronPolicy.trigger.${selectedRecord.jobData.trigger}`)}</dd>
                  </>
                )}
                {selectedRecord.jobData.operator && (
                  <>
                    <dt className="text-muted-foreground">{t('cronPolicy.operator')}</dt>
                    <dd className="break-all">
                      {selectedRecord.jobData.operator.username ||
                        selectedRecord.jobData.operator.userId}
                    </dd>
                  </>
                )}
                <dt className="text-muted-foreground">{t('cronPolicy.startedAt')}</dt>
                <dd>{formatDate(selectedRecord.executeTime)}</dd>
                {selectedRecord.jobData.finishedAt && (
                  <>
                    <dt className="text-muted-foreground">{t('cronPolicy.finishedAt')}</dt>
                    <dd>{formatDate(selectedRecord.jobData.finishedAt)}</dd>
                  </>
                )}
              </dl>
              {selectedRecord.message && <p className="text-sm">{selectedRecord.message}</p>}
              <CleanupActionList actions={selectedRecord.jobData} />
              {selectedRecord.jobData.parameters && (
                <details className="text-sm">
                  <summary className="cursor-pointer font-medium">
                    {t('cronPolicy.executionParameters')}
                  </summary>
                  <pre className="mt-2 max-h-40 overflow-auto rounded-md border px-3 py-2 text-xs">
                    {formatJobData(selectedRecord.jobData.parameters)}
                  </pre>
                </details>
              )}
              <DialogFooter>
                <Button
                  variant="outline"
                  onClick={() => copyToClipboard(formatJobData(selectedRecord.jobData))}
                >
                  <CopyIcon aria-hidden className="size-4" />
                  {t('cronPolicy.copyExecutionData')}
                </Button>
              </DialogFooter>
            </>
          )}
        </DialogContent>
      </Dialog>
    </section>
  )
}
