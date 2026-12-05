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
import { useQuery } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { t } from 'i18next'
import { RadarIcon, TimerResetIcon } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import {
  apiAdminGetBillingStatus,
  apiAdminGetGpuAnalysisStatus,
} from '@/services/api/system-config'
import {
  CronJobConfig,
  apiAdminCronJobConfigStatus,
  apiJobScheduleAdmin,
} from '@/services/api/vcjob'

import { cn } from '@/lib/utils'

import CronJobCard from './-components/cronjob-card'
import CronJobRecordsTable from './-components/cronjob-records-table'

export const Route = createFileRoute('/admin/cronjobs/')({
  component: CronPolicy,
  loader: () => ({ crumb: t('navigation.cronPolicy') }),
})

const JOB_CONFIGS = [
  {
    jobId: 'aggregate-resource-usage-daily',
    jobName: 'cronPolicy.statisticsTitle',
    jobType: 'patrol_function',
  },
  {
    jobId: 'clean-long-time-job',
    jobName: 'cronPolicy.longTimeTitle',
    jobType: 'cleaner_function',
  },
  {
    jobId: 'clean-low-gpu-util-job',
    jobName: 'cronPolicy.lowGpuTitle',
    jobType: 'cleaner_function',
  },
  {
    jobId: 'clean-waiting-jupyter',
    jobName: 'cronPolicy.jupyterTitle',
    jobType: 'cleaner_function',
  },
  {
    jobId: 'clean-waiting-custom',
    jobName: 'cronPolicy.customTitle',
    jobType: 'cleaner_function',
  },
  {
    jobId: 'trigger-gpu-analysis-job',
    jobName: 'cronPolicy.gpuAnalysisTitle',
    jobType: 'patrol_function',
  },
  {
    jobId: 'biling-base-loop',
    jobName: 'cronPolicy.billingBaseLoopTitle',
    jobType: 'patrol_function',
  },
]

function CronPolicy({ className }: { className?: string }) {
  const { t } = useTranslation()
  const [activeTab, setActiveTab] = useState('cleaner_function')

  const { data: gpuStatus } = useQuery({
    queryKey: ['admin', 'system-config', 'gpu-status'],
    queryFn: () => apiAdminGetGpuAnalysisStatus().then((res) => res.data),
    staleTime: 1000 * 60 * 5,
  })
  const { data: billingStatus } = useQuery({
    queryKey: ['admin', 'system-config', 'billing-status'],
    queryFn: () => apiAdminGetBillingStatus().then((res) => res.data),
    staleTime: 1000 * 60 * 5,
  })

  const showGpuAnalysis = gpuStatus?.enabled ?? false
  const showBilling = billingStatus?.featureEnabled ?? false

  const jobsQuery = useQuery({
    queryKey: ['admin', 'cronjobs', 'configs'],
    queryFn: async () => {
      const res = await apiJobScheduleAdmin()
      const jobs = res.data?.configs || []

      const jobMap: Record<string, CronJobConfig> = {}
      jobs.forEach((job: CronJobConfig) => {
        jobMap[job.name] = job
      })

      return jobMap
    },
    refetchInterval: 5000,
  })

  const statusQuery = useQuery({
    queryKey: ['admin', 'cronjobs', 'status', showGpuAnalysis, showBilling],
    queryFn: async () => {
      const visibleNames = JOB_CONFIGS.filter((job) => {
        if (job.jobId === 'trigger-gpu-analysis-job') return showGpuAnalysis
        if (job.jobId === 'biling-base-loop') return showBilling
        return true
      }).map((job) => job.jobId)
      const res = await apiAdminCronJobConfigStatus({
        name: visibleNames,
      })
      return res.data || {}
    },
    refetchInterval: 5000,
  })

  const cleanerJobs = useMemo(
    () => JOB_CONFIGS.filter((job) => job.jobType === 'cleaner_function'),
    []
  )
  const patrolJobs = useMemo(
    () =>
      JOB_CONFIGS.filter((job) => job.jobType === 'patrol_function').filter((job) => {
        if (job.jobId === 'trigger-gpu-analysis-job') return showGpuAnalysis
        if (job.jobId === 'biling-base-loop') return showBilling
        return true
      }),
    [showBilling, showGpuAnalysis]
  )
  const tabToJobNames: Record<string, string[]> = {
    cleaner_function: cleanerJobs.map((j) => j.jobId),
    patrol_function: patrolJobs.map((j) => j.jobId),
  }

  const renderJobCards = (jobs: typeof JOB_CONFIGS) => {
    if (jobsQuery.isLoading) {
      return (
        <div className="grid gap-4 lg:grid-cols-2">
          <Skeleton className="h-56 w-full" />
          <Skeleton className="h-56 w-full" />
        </div>
      )
    }

    if (jobsQuery.isError && !jobsQuery.data) {
      return (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border p-4 text-sm">
          {t('cronPolicy.loadFailed')}
          <Button variant="outline" size="sm" onClick={() => jobsQuery.refetch()}>
            {t('common.refresh')}
          </Button>
        </div>
      )
    }

    const jobData = jobsQuery.data ?? {}

    return (
      <div className="grid gap-4 lg:grid-cols-2">
        {jobs.map((job) => {
          const config = jobData[job.jobId]
          if (!config) return null

          const liveStatus = statusQuery.data?.[job.jobId]
          const currentStatus = liveStatus?.status ?? config.status

          return (
            <CronJobCard
              key={job.jobId}
              jobId={job.jobId}
              jobName={job.jobName}
              status={currentStatus}
              executing={liveStatus?.executing ?? config.executing}
              scheduled={liveStatus?.scheduled}
              nextRun={liveStatus?.next_run}
              timezone={liveStatus?.timezone}
              spec={config.spec}
              params={config.config as Record<string, number | string | string[]>}
              onUpdate={() => {
                jobsQuery.refetch()
                statusQuery.refetch()
              }}
            />
          )
        })}
      </div>
    )
  }

  return (
    <div className={cn('mx-auto flex w-full max-w-[1280px] flex-col gap-7 py-2', className)}>
      <header>
        <h1 className="text-foreground text-2xl font-semibold tracking-tight">
          {t('cronPolicy.title')}
        </h1>
        <p className="text-muted-foreground mt-1.5 text-sm">{t('cronPolicy.description')}</p>
      </header>
      <Tabs value={activeTab} onValueChange={setActiveTab} className="gap-4">
        <TabsList className="h-10 w-full sm:w-fit">
          <TabsTrigger value="cleaner_function" className="gap-2 px-3">
            <TimerResetIcon aria-hidden />
            {t('cronPolicy.cleanerJobsTitle')}
          </TabsTrigger>
          <TabsTrigger value="patrol_function" className="gap-2 px-3">
            <RadarIcon aria-hidden />
            {t('cronPolicy.patrolJobsTitle')}
          </TabsTrigger>
        </TabsList>
        <TabsContent value="cleaner_function">{renderJobCards(cleanerJobs)}</TabsContent>
        <TabsContent value="patrol_function">{renderJobCards(patrolJobs)}</TabsContent>
      </Tabs>
      <CronJobRecordsTable filteredJobNames={tabToJobNames[activeTab]} />
    </div>
  )
}
