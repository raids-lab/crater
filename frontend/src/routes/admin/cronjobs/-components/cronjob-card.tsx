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
import { useMutation } from '@tanstack/react-query'
import { TimeoutError } from 'ky'
import {
  CalendarClockIcon,
  ChartNoAxesCombinedIcon,
  Clock3Icon,
  HourglassIcon,
  InfoIcon,
  PlayIcon,
  Settings2Icon,
  TimerIcon,
  WorkflowIcon,
} from 'lucide-react'
import { useRef, useState } from 'react'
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
  AlertDialogTrigger,
} from '@/components/ui/alert-dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { Switch } from '@/components/ui/switch'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'

import CronJobStatusBadge from '@/components/badge/cronjob-status-badge'
import LoadableButton from '@/components/button/loadable-button'

import {
  CleanupResult,
  CronJobConfigStatus,
  CronJobConfigStatusType,
  apiAdminLongTimeRunningJobsCleanup,
  apiAdminLowGPUUsageJobsCleanup,
  apiAdminWaitingCustomJobCancel,
  apiAdminWaitingJupyterJobCancel,
  apiJobScheduleChangeAdmin,
} from '@/services/api/vcjob'
import { getApiErrorData } from '@/services/client'
import type { IResponse } from '@/services/types'

export interface CronJobCardProps {
  jobId: string
  jobName: string
  status: CronJobConfigStatusType
  scheduled?: boolean
  nextRun?: string
  timezone?: string
  spec: string
  params: Record<string, number | string | string[]>
  onUpdate: () => void
}

// A CRON_TZ= or TZ= prefix overrides the scheduler's default time zone.
const SPEC_TIMEZONE_PREFIX = /^(?:CRON_TZ|TZ)=(\S+)\s+/
const LOW_GPU_JOB = 'clean-low-gpu-util-job'

const paramUnits: Record<string, string> = {
  batchDays: 'cronPolicy.unitDays',
  interactiveDays: 'cronPolicy.unitDays',
  util: '%',
  timeRange: 'cronPolicy.unitMinutes',
  waitTime: 'cronPolicy.unitMinutes',
  waitMinitues: 'cronPolicy.unitMinutes',
}

const paramOrder = ['batchDays', 'interactiveDays', 'util', 'timeRange', 'waitTime', 'waitMinitues']

const policyIcons = {
  'clean-long-time-job': TimerIcon,
  [LOW_GPU_JOB]: ChartNoAxesCombinedIcon,
  'clean-waiting-jupyter': HourglassIcon,
  'clean-waiting-custom': HourglassIcon,
} as const

type JobParams = CronJobCardProps['params']

const executeJobMap: Partial<
  Record<string, (params: JobParams) => Promise<IResponse<CleanupResult>>>
> = {
  'clean-long-time-job': (params: JobParams) =>
    apiAdminLongTimeRunningJobsCleanup({
      batchDays: params.batchDays as number,
      interactiveDays: params.interactiveDays as number,
    }),
  [LOW_GPU_JOB]: (params: JobParams) =>
    apiAdminLowGPUUsageJobsCleanup({
      timeRange: params.timeRange as number,
      util: params.util as number,
      waitTime: params.waitTime as number,
    }),
  'clean-waiting-jupyter': (params: JobParams) =>
    apiAdminWaitingJupyterJobCancel({ waitMinutes: params.waitMinitues as number }),
  'clean-waiting-custom': (params: JobParams) =>
    apiAdminWaitingCustomJobCancel({ waitMinutes: params.waitMinitues as number }),
}

function visibleParams(params: JobParams) {
  return Object.entries(params)
    .filter(([key, value]) => key !== 'jobTypes' && !Array.isArray(value))
    .sort(([left], [right]) => paramOrder.indexOf(left) - paramOrder.indexOf(right))
}

function FieldHelp({ label, children }: { label: string; children: string }) {
  return (
    <Popover>
      <Tooltip>
        <TooltipTrigger asChild>
          <PopoverTrigger asChild>
            <button
              type="button"
              aria-label={label}
              className="text-muted-foreground hover:text-primary focus-visible:ring-ring inline-flex size-6 shrink-0 items-center justify-center rounded-md focus-visible:ring-2 focus-visible:outline-hidden"
            >
              <InfoIcon aria-hidden className="size-4" />
            </button>
          </PopoverTrigger>
        </TooltipTrigger>
        <TooltipContent
          side="right"
          sideOffset={6}
          className="max-w-72 text-left leading-relaxed text-wrap"
        >
          {children}
        </TooltipContent>
      </Tooltip>
      <PopoverContent sideOffset={5} className="w-72 text-sm leading-relaxed">
        {children}
      </PopoverContent>
    </Popover>
  )
}

export default function CronJobCard({
  jobId,
  jobName,
  status,
  scheduled,
  nextRun,
  timezone,
  spec,
  params,
  onUpdate,
}: CronJobCardProps) {
  const { t, i18n } = useTranslation()
  const isSuspended = status === CronJobConfigStatus.Suspended
  const [enabled, setEnabled] = useState(!isSuspended)
  const [cronSpec, setCronSpec] = useState(spec)
  const [jobParams, setJobParams] = useState(params)
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [resultOpen, setResultOpen] = useState(false)
  const enabledSwitch = useRef<HTMLButtonElement>(null)

  const JobIcon = policyIcons[jobId as keyof typeof policyIcons] ?? WorkflowIcon
  const executeJob = executeJobMap[jobId]
  const isMissingFromScheduler = !isSuspended && scheduled === false
  const savedTimezone = spec.match(SPEC_TIMEZONE_PREFIX)?.[1] ?? timezone
  const draftTimezone = cronSpec.trim().match(SPEC_TIMEZONE_PREFIX)?.[1] ?? timezone
  const savedParams = visibleParams(params)
  const draftParams = visibleParams(jobParams)
  const hasChanges =
    enabled !== !isSuspended ||
    cronSpec.trim() !== spec ||
    JSON.stringify(jobParams) !== JSON.stringify(params)
  const hasInvalidParam = draftParams.some(([key, value]) => {
    if (!paramUnits[key] || typeof params[key] !== 'number') return false
    return (
      !Number.isSafeInteger(value) ||
      Number(value) < (key === 'util' ? 0 : 1) ||
      (key === 'util' && Number(value) > 100)
    )
  })

  const updateMutation = useMutation({
    mutationFn: async () => {
      const res = await apiJobScheduleChangeAdmin({
        name: jobId,
        status: enabled ? CronJobConfigStatus.Idle : CronJobConfigStatus.Suspended,
        spec: cronSpec.trim(),
        config: jobParams,
      })
      return res
    },
    onSuccess: () => {
      toast.success(t('cronPolicy.updateSuccess'))
      setSettingsOpen(false)
      onUpdate()
    },
    onError: (error: Error) => {
      toast.error(t('cronPolicy.updateError') + error.message)
    },
  })

  const executeMutation = useMutation({
    mutationFn: (run: NonNullable<typeof executeJob>) => run(params),
    onSuccess: () => {
      setResultOpen(true)
      onUpdate()
    },
    onError: (error: Error) => {
      if (error instanceof TimeoutError) {
        toast.error(t('cronPolicy.executeTimeout'))
      } else if (!getApiErrorData(error)) {
        toast.error(t('cronPolicy.executeUnavailable'))
      }
    },
  })
  const deletedJobs = executeMutation.data?.data.deleted ?? []
  const remindedJobs = executeMutation.data?.data.reminded ?? []

  const handleSettingsOpenChange = (open: boolean) => {
    if (open) {
      setEnabled(!isSuspended)
      setCronSpec(spec)
      setJobParams(params)
    }
    setSettingsOpen(open)
  }

  const getParamUnit = (key: string) => {
    const unit = paramUnits[key]
    return unit === '%' ? unit : unit ? t(unit) : ''
  }

  const getScheduleSummary = (spec: string) => {
    const value = spec.trim().replace(SPEC_TIMEZONE_PREFIX, '').replace(/\s+/g, ' ')
    if (value === '* * * * *') return t('cronPolicy.scheduleEveryMinutes', { count: 1 })
    const everyMinutes = value.match(/^\*\/(\d+) \* \* \* \*$/)
    if (everyMinutes) {
      return t('cronPolicy.scheduleEveryMinutes', { count: Number(everyMinutes[1]) })
    }

    const everyHours = value.match(/^0 \*\/(\d+) \* \* \*$/)
    if (everyHours) {
      return t('cronPolicy.scheduleEveryHours', { count: Number(everyHours[1]) })
    }

    const everyDay = value.match(/^(\d{1,2}) (\d{1,2}) \* \* \*$/)
    if (everyDay) {
      const time = `${everyDay[2].padStart(2, '0')}:${everyDay[1].padStart(2, '0')}`
      return t('cronPolicy.scheduleEveryDay', { time })
    }

    return t('cronPolicy.scheduleCustom')
  }

  const renderParamInput = ([key, value]: [string, JobParams[string]]) => {
    const isNumber = typeof params[key] === 'number'
    const unit = getParamUnit(key)
    const helpKey = `cronPolicy.${key}Help`
    const help = paramUnits[key] ? t(helpKey) : undefined
    const inputId = `${jobId}-${key}`
    return (
      <div
        key={key}
        className="grid grid-cols-[minmax(0,1fr)_7rem] items-center gap-2 py-2 sm:grid-cols-[minmax(0,1fr)_8rem] sm:gap-5"
      >
        <div className="flex items-center gap-1">
          <Label htmlFor={inputId}>{t(`cronPolicy.${key}`)}</Label>
          {help && (
            <FieldHelp label={t('cronPolicy.fieldHelp', { field: t(`cronPolicy.${key}`) })}>
              {help}
            </FieldHelp>
          )}
        </div>
        <div className="relative w-full max-w-48 sm:max-w-none">
          <Input
            id={inputId}
            type={isNumber ? 'number' : 'text'}
            value={String(value)}
            min={isNumber && unit ? (key === 'util' ? 0 : 1) : undefined}
            max={key === 'util' ? 100 : undefined}
            step={isNumber ? 1 : undefined}
            onChange={(event) => {
              const { value } = event.target
              setJobParams((current) => ({
                ...current,
                [key]: isNumber && value !== '' ? Number(value) : value,
              }))
            }}
            className={unit ? 'pr-14 tabular-nums' : undefined}
          />
          {unit && (
            <span
              aria-hidden
              className="text-muted-foreground pointer-events-none absolute inset-y-0 right-3 flex items-center text-xs"
            >
              {unit}
            </span>
          )}
        </div>
      </div>
    )
  }

  const getGpuRule = (config: JobParams) =>
    t('cronPolicy.gpuRule', {
      threshold: config.util,
      observe: config.timeRange,
      cleanup: Number(config.timeRange) + Number(config.waitTime),
    })

  return (
    <Card className="gap-0 overflow-hidden py-0 shadow-none">
      <CardHeader className="flex items-start gap-3 p-4 sm:p-5">
        <div className="bg-primary/10 text-primary flex size-10 shrink-0 items-center justify-center rounded-lg">
          <JobIcon aria-hidden className="size-5" />
        </div>
        <div className="min-w-0 flex-1 space-y-1">
          <CardTitle className="text-base leading-snug">{t(jobName)}</CardTitle>
          <div className="text-muted-foreground flex items-center gap-1.5 text-sm">
            <Clock3Icon aria-hidden className="size-3.5 shrink-0" />
            <span title={[spec, savedTimezone].filter(Boolean).join(' · ')}>
              {getScheduleSummary(spec)}
            </span>
          </div>
        </div>
        <div className="flex shrink-0 flex-col items-end gap-1">
          <CronJobStatusBadge status={status} />
          {isMissingFromScheduler && (
            <Badge variant="destructive">{t('cronPolicy.notScheduled')}</Badge>
          )}
        </div>
      </CardHeader>

      <CardContent className="flex flex-1 flex-col justify-between gap-3 px-4 pb-4 sm:px-5">
        {savedParams.length > 0 && (
          <dl className="flex flex-wrap gap-2">
            {savedParams.map(([key, value]) => {
              const unit = getParamUnit(key)
              return (
                <div
                  key={key}
                  className="bg-muted/25 inline-flex min-w-0 items-baseline gap-1.5 rounded-md border px-2 py-1 text-xs"
                >
                  <dt className="text-muted-foreground">{t(`cronPolicy.${key}Short`)}</dt>
                  <dd className="font-medium tabular-nums">
                    {String(value)}
                    {unit === '%' ? unit : unit ? ` ${unit}` : ''}
                  </dd>
                </div>
              )
            })}
          </dl>
        )}
        {nextRun && !isSuspended && (
          <p className="text-muted-foreground flex items-start gap-1.5 text-xs">
            <CalendarClockIcon aria-hidden className="mt-px size-3.5 shrink-0" />
            {t('cronPolicy.nextRun', { time: new Date(nextRun).toLocaleString(i18n.language) })}
          </p>
        )}
      </CardContent>

      <CardFooter className="justify-between gap-2 border-t px-4 py-2.5 sm:px-5">
        <Dialog open={settingsOpen} onOpenChange={handleSettingsOpenChange}>
          <DialogTrigger asChild>
            <Button variant="ghost" size="sm" className="text-muted-foreground -ml-2">
              <Settings2Icon />
              {t('cronPolicy.editSettings')}
            </Button>
          </DialogTrigger>
          <DialogContent
            className="max-h-[90dvh] overflow-y-auto sm:max-w-xl"
            onOpenAutoFocus={(event) => {
              event.preventDefault()
              enabledSwitch.current?.focus()
            }}
          >
            <DialogHeader className="text-left">
              <DialogTitle>{t(jobName)}</DialogTitle>
              <DialogDescription>{t('cronPolicy.settingsDescription')}</DialogDescription>
            </DialogHeader>

            <form
              className="min-w-0 space-y-5"
              onSubmit={(event) => {
                event.preventDefault()
                if (hasChanges && !hasInvalidParam && !updateMutation.isPending)
                  updateMutation.mutate()
              }}
            >
              <div className="space-y-3">
                <div className="flex items-center justify-between gap-3">
                  <div className="flex items-center gap-1">
                    <Label htmlFor={`${jobId}-enabled`}>{t('cronPolicy.enable')}</Label>
                    <FieldHelp label={t('cronPolicy.fieldHelp', { field: t('cronPolicy.enable') })}>
                      {t('cronPolicy.enableDescription')}
                    </FieldHelp>
                  </div>
                  <Switch
                    ref={enabledSwitch}
                    id={`${jobId}-enabled`}
                    checked={enabled}
                    onCheckedChange={setEnabled}
                  />
                </div>
                <div className="grid gap-2">
                  <Label htmlFor={`${jobId}-schedule`}>{t('cronPolicy.schedule')}</Label>
                  <Input
                    id={`${jobId}-schedule`}
                    value={cronSpec}
                    onChange={(event) => setCronSpec(event.target.value)}
                    className="bg-background font-mono"
                    placeholder="*/5 * * * *"
                    required
                  />
                  <p className="text-muted-foreground text-xs">
                    {getScheduleSummary(cronSpec)}
                    {draftTimezone && ` · ${draftTimezone}`}
                  </p>
                </div>
              </div>

              {draftParams.length > 0 && (
                <fieldset className="min-w-0 space-y-1">
                  <legend className="text-sm font-semibold">
                    {t('cronPolicy.policyConditions')}
                  </legend>
                  <div className="divide-y">{draftParams.map(renderParamInput)}</div>
                  {jobId === LOW_GPU_JOB && !hasInvalidParam && (
                    <p className="text-muted-foreground pt-2 text-xs leading-relaxed">
                      {t('cronPolicy.gpuWindows', {
                        observe: jobParams.timeRange,
                        cleanup: Number(jobParams.timeRange) + Number(jobParams.waitTime),
                      })}
                    </p>
                  )}
                </fieldset>
              )}

              <DialogFooter>
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => handleSettingsOpenChange(false)}
                >
                  {t('cronPolicy.cancel')}
                </Button>
                <LoadableButton
                  type="submit"
                  isLoading={updateMutation.isPending}
                  isLoadingText={t('cronPolicy.updating')}
                  disabled={!hasChanges || hasInvalidParam || !cronSpec.trim()}
                >
                  {t('cronPolicy.saveChanges')}
                </LoadableButton>
              </DialogFooter>
            </form>
          </DialogContent>
        </Dialog>

        {executeJob && (
          <AlertDialog>
            <AlertDialogTrigger asChild>
              <LoadableButton
                size="sm"
                variant="outline"
                className="text-primary"
                isLoading={executeMutation.isPending}
                isLoadingText={t('cronPolicy.executing')}
                disabled={status === CronJobConfigStatus.Running}
              >
                <PlayIcon />
                {t('cronPolicy.executeNow')}
              </LoadableButton>
            </AlertDialogTrigger>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>
                  {t('cronPolicy.confirmTitle', { job: t(jobName) })}
                </AlertDialogTitle>
                <AlertDialogDescription>
                  {t('cronPolicy.confirmMessage')}
                  {isSuspended && ` ${t('cronPolicy.confirmPaused')}`}
                </AlertDialogDescription>
              </AlertDialogHeader>
              {jobId === LOW_GPU_JOB && (
                <p className="bg-muted rounded-lg px-3 py-2.5 text-sm leading-relaxed">
                  {getGpuRule(params)}
                </p>
              )}
              <AlertDialogFooter>
                <AlertDialogCancel>{t('cronPolicy.cancel')}</AlertDialogCancel>
                <AlertDialogAction onClick={() => executeMutation.mutate(executeJob)}>
                  {t('cronPolicy.executeNow')}
                </AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        )}
        <Dialog open={resultOpen} onOpenChange={setResultOpen}>
          <DialogContent className="max-h-[90dvh] overflow-y-auto">
            <DialogHeader className="text-left">
              <DialogTitle>{t('cronPolicy.executionResult')}</DialogTitle>
              <DialogDescription>
                {deletedJobs.length + remindedJobs.length > 0
                  ? t('cronPolicy.cleanupSummary', {
                      deleted: deletedJobs.length,
                      reminded: remindedJobs.length,
                    })
                  : t('cronPolicy.noMatches')}
              </DialogDescription>
            </DialogHeader>
            {[
              { label: 'cronJob.record.table.deleted', jobs: deletedJobs },
              { label: 'cronJob.record.table.reminded', jobs: remindedJobs },
            ]
              .filter(({ jobs }) => jobs.length > 0)
              .map(({ label, jobs }) => (
                <div key={label} className="min-w-0 space-y-1.5">
                  <h3 className="text-sm font-medium">{t(label)}</h3>
                  <ul className="max-h-48 overflow-y-auto rounded-md border px-3 py-2 font-mono text-sm break-all">
                    {jobs.map((name) => (
                      <li key={name}>{name}</li>
                    ))}
                  </ul>
                </div>
              ))}
            <DialogFooter>
              <Button variant="outline" onClick={() => setResultOpen(false)}>
                {t('common.close')}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      </CardFooter>
    </Card>
  )
}
