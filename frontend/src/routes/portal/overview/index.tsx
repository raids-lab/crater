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
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { type Locale, enUS, ja, ko, zhCN } from 'date-fns/locale'
import { useAtomValue } from 'jotai'
import { ClockIcon, FlaskConicalIcon, GpuIcon, UsersRoundIcon } from 'lucide-react'
import { useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Tabs, TabsContent } from '@/components/ui/tabs'

import DocsButton from '@/components/button/docs-button'
import { BillingSummaryCards } from '@/components/custom/billing-summary-cards'
import { DeploymentsUnavailableNotice } from '@/components/job/deployments-unavailable-notice'
import { getWorkloadHeader, jobColumns } from '@/components/job/job-columns'
import ListedNewJobButton from '@/components/job/new-job-button'
import { JobDateRangeSelect } from '@/components/job/overview/job-date-range-select'
import {
  AcceleratorPanel,
  AccountQueuePanel,
  JobActivityPanel,
  UserSubmissionsPanel,
  getAcceleratorAllocations,
} from '@/components/job/overview/overview-panels'
import { QueueBoard } from '@/components/job/queue/board'
import { JobPageTabs } from '@/components/job/queue/navigation'
import { getJobOverviewPhases, getRemoteJobToolbarConfig } from '@/components/job/statuses'
import PageTitle from '@/components/layout/page-title'
import { SectionCards } from '@/components/metrics/section-cards'
import { useAccountNameLookup } from '@/components/node/getaccountnickname'
import { getNodeColumns, nodesToolbarConfig } from '@/components/node/node-list'
import { DataTable } from '@/components/query-table'
import { RemoteDataTable } from '@/components/query-table/remote'
import {
  type RemoteTableParams,
  buildFacetQueryKey,
  buildRemoteQueryKey,
} from '@/components/query-table/remote-state'
import { UserBanAlert } from '@/components/user/user-ban-alert'

import { Role } from '@/services/api/auth'
import { apiContextBillingSummary } from '@/services/api/context'
import { apiGetBillingStatus } from '@/services/api/system-config'
import {
  JobDisplayPhase,
  JobPhase,
  apiJobActiveCounts,
  apiJobAllFacets,
  apiJobAllList,
  encodeJobFilterPhase,
} from '@/services/api/vcjob'
import { queryNodes } from '@/services/query/node'
import { queryResources } from '@/services/query/resource'

import { useAccountListScope } from '@/hooks/use-account-list-scope'
import useJobTableState from '@/hooks/use-job-table-state'

import { isBillingVisibleForUser } from '@/utils/billing-visibility'
import { getUserPseudonym } from '@/utils/pseudonym'
import { atomUserContext, atomUserInfo, globalHideUsername, globalJobUrl } from '@/utils/store'

import { REFETCH_INTERVAL } from '@/lib/constants'

type OverviewSearch = { tab?: 'jobs' | 'queue' | 'nodes'; mine?: boolean; submitted?: boolean }

export const Route = createFileRoute('/portal/overview/')({
  validateSearch: (raw: Record<string, unknown>): OverviewSearch => ({
    tab: raw.tab === 'jobs' || raw.tab === 'nodes' || raw.tab === 'queue' ? raw.tab : undefined,
    mine: raw.tab === 'queue' && (raw.mine === true || raw.mine === 'true') ? true : undefined,
    submitted: raw.tab === 'jobs' && raw.submitted === true ? true : undefined,
  }),
  component: Overview,
})

const waitingPhases = [
  encodeJobFilterPhase(JobPhase.Init),
  JobPhase.Pending,
  JobDisplayPhase.Inqueue,
  JobDisplayPhase.Starting,
]
const activePhases = [JobPhase.Running, ...waitingPhases]

function Overview() {
  const { i18n, t } = useTranslation()
  const [overviewDays, setOverviewDays] = useState(7)
  const account = useAtomValue(atomUserContext)
  const nodeScope = useAccountListScope()
  const username = useAtomValue(atomUserInfo)?.name
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const volcano = useAtomValue(globalJobUrl) === 'vcjobs'
  const tab = search.tab === 'queue' && !volcano ? 'overview' : (search.tab ?? 'overview')
  const setTab = (next: string) =>
    void navigate({
      search: { tab: next === 'overview' ? undefined : (next as OverviewSearch['tab']) },
    })
  const nodeQuery = useQuery({
    ...queryNodes(true, nodeScope),
    enabled: !!nodeScope.scope && (tab === 'overview' || tab === 'nodes'),
    staleTime: REFETCH_INTERVAL,
    refetchInterval: tab === 'overview' ? 3 * REFETCH_INTERVAL : false,
  })
  const { getNicknameByName } = useAccountNameLookup()
  const { data: billingStatus } = useQuery({
    queryKey: ['system-config', 'billing-status'],
    queryFn: () => apiGetBillingStatus().then((res) => res.data),
  })
  const billingVisible = isBillingVisibleForUser(billingStatus)
  const tableState = useJobTableState('overview_joblist', {
    sorting: [{ id: 'createdAt', desc: true }],
    columnFilters: [
      { id: 'days', value: ['7'] },
      { id: 'status', value: activePhases },
    ],
  })
  const tableDays = Number(tableState.params.filters.days?.[0] ?? 7)
  const selectedPhases = tableState.params.filters.status
  const showOccupiedDeployments =
    selectedPhases?.length === activePhases.length &&
    activePhases.every((phase) => selectedPhases.includes(phase))
  const tableParams: RemoteTableParams = search.submitted
    ? tableState.params
    : {
        ...tableState.params,
        filters: {
          ...tableState.params.filters,
          include_running: ['true'],
          include_deployments: ['true'],
          ...(showOccupiedDeployments ? { include_occupied_deployments: ['true'] } : {}),
        },
      }
  const overviewSummaryParams: RemoteTableParams = {
    page: 1,
    page_size: 1,
    filters: { days: [String(overviewDays)], summary: ['submissions'] },
  }

  // 获取当前语言对应的 date-fns locale
  const getDateLocale = useCallback((): Locale => {
    switch (i18n.language) {
      case 'en':
        return enUS
      case 'ja':
        return ja
      case 'ko':
        return ko
      default:
        return zhCN
    }
  }, [i18n.language])

  const columns = useMemo(
    () =>
      jobColumns({
        layout: 'cluster',
        billingVisible,
        adminLinks: account?.rolePlatform === Role.Admin,
        canOpenJob: (job) =>
          !!username &&
          job.userInfo?.username === username &&
          !!account &&
          (account.rolePlatform === Role.Admin || job.accountName === account.queue),
      }),
    [account, billingVisible, username]
  )

  const jobQuery = useQuery({
    queryKey: buildRemoteQueryKey('overview-jobs', tableParams),
    queryFn: async ({ signal }) => (await apiJobAllList(tableParams, signal)).data,
    enabled: tab === 'jobs',
    placeholderData: keepPreviousData,
    refetchInterval: REFETCH_INTERVAL,
  })
  const jobFacetsQuery = useQuery({
    queryKey: buildFacetQueryKey('overview-jobs', tableParams),
    queryFn: async ({ signal }) => (await apiJobAllFacets(tableParams, signal)).data,
    enabled: tab === 'jobs',
    refetchInterval: REFETCH_INTERVAL,
  })
  const jobSummaryFacetsQuery = useQuery({
    queryKey: buildFacetQueryKey('overview-job-summary', overviewSummaryParams),
    queryFn: async ({ signal }) => (await apiJobAllFacets(overviewSummaryParams, signal)).data,
    enabled: tab === 'overview',
    refetchInterval: overviewDays > 14 ? 3 * REFETCH_INTERVAL : REFETCH_INTERVAL,
  })
  const activeJobCountsQuery = useQuery({
    queryKey: ['overview', 'active-job-counts'],
    queryFn: async ({ signal }) => (await apiJobActiveCounts(signal)).data,
    enabled: volcano && tab === 'overview',
    refetchInterval: REFETCH_INTERVAL,
  })
  const toolbarConfig = (() => {
    const config = getRemoteJobToolbarConfig(jobFacetsQuery.data)
    return {
      ...config,
      getHeader: getWorkloadHeader,
      filterOptions: config.filterOptions.map((filter) =>
        filter.key === 'status' ? { ...filter, defaultValues: activePhases } : filter
      ),
    }
  })()

  const resourcesQuery = useQuery({
    ...queryResources(true, (resource) => resource.type === 'gpu'),
    enabled: tab === 'overview' || tab === 'nodes',
  })
  const billingSummaryQuery = useQuery({
    queryKey: ['context', 'billing-summary', 'overview'],
    queryFn: () => apiContextBillingSummary().then((res) => res.data),
    enabled: billingVisible,
  })

  const jobStatus = getJobOverviewPhases(jobSummaryFacetsQuery.data)
  const activeJobCounts = activeJobCountsQuery.data

  const hideUsername = useAtomValue(globalHideUsername)
  const userSubmissions = (jobSummaryFacetsQuery.data?.facets.submitter ?? []).map(
    ({ value, label, count }) => ({
      id: value,
      label: hideUsername || !label ? getUserPseudonym(value) : label,
      value: count,
    })
  )

  const hasAccountScheduling = nodeQuery.data?.every(
    (node) => node.schedulableForAccount !== undefined
  )
  const accelerators = useMemo(
    () =>
      hasAccountScheduling
        ? getAcceleratorAllocations(nodeQuery.data ?? [], resourcesQuery.data ?? [])
        : [],
    [hasAccountScheduling, nodeQuery.data, resourcesQuery.data]
  )
  const acceleratorSummary = accelerators.reduce(
    (sum, row) => ({
      total: sum.total + row.total,
      schedulable: sum.schedulable + row.schedulable,
      used: sum.used + row.used,
    }),
    { total: 0, schedulable: 0, used: 0 }
  )
  const allocation = acceleratorSummary.schedulable
    ? Math.round((acceleratorSummary.used / acceleratorSummary.schedulable) * 100)
    : undefined
  const jobPanelState = {
    loading: jobSummaryFacetsQuery.isPending,
    error: jobSummaryFacetsQuery.isError,
  }

  const openClusterJobs = (phases: string[], days = overviewDays) => {
    tableState.setSearch('')
    tableState.setColumnFilters([
      { id: 'days', value: [String(days)] },
      { id: 'status', value: phases },
    ])
    void navigate({ search: { tab: 'jobs', submitted: days > 0 || undefined } })
  }

  return (
    <Tabs value={tab} onValueChange={setTab} className="min-w-0 gap-4">
      <UserBanAlert />
      <PageTitle title={t('queueBoard.platform')}>
        <div className="flex flex-wrap items-center justify-end gap-2">
          {billingVisible ? (
            <BillingSummaryCards
              summary={billingSummaryQuery.data}
              emphasis="inline"
              compact
              className="shrink-0"
            />
          ) : null}
          <DocsButton title="平台文档" url="" />
          <ListedNewJobButton mode="all" />
        </div>
      </PageTitle>
      <JobPageTabs
        label={t('queueBoard.platform')}
        items={[
          { value: 'overview', label: t('queueBoard.overview') },
          { value: 'jobs', label: t('queueBoard.clusterJobs') },
          ...(volcano ? [{ value: 'queue', label: t('queueBoard.accountQueue') }] : []),
          { value: 'nodes', label: t('queueBoard.nodes') },
        ]}
      />
      <TabsContent value="overview" className="grid min-w-0 gap-4">
        <DeploymentsUnavailableNotice unavailable={activeJobCounts?.deploymentsUnavailable} />
        <SectionCards
          items={[
            ...(volcano
              ? [
                  {
                    title: t('overviewDashboard.allocatedWorkloads'),
                    value: activeJobCounts?.running ?? '—',
                    className: 'text-highlight-blue',
                    description: t('overviewDashboard.workloadScope'),
                    icon: FlaskConicalIcon,
                  },
                  {
                    title: t('jobs.statuses.waiting.label'),
                    value: activeJobCounts ? (
                      <button
                        type="button"
                        className="hover:underline"
                        aria-label={t('queueBoard.currentWaiting')}
                        onClick={() => openClusterJobs(waitingPhases, -1)}
                      >
                        {activeJobCounts.waiting}
                      </button>
                    ) : (
                      '—'
                    ),
                    className: 'text-highlight-purple',
                    description: t('overviewDashboard.waitingHint'),
                    icon: ClockIcon,
                  },
                  {
                    title: t('overviewDashboard.activeUsers'),
                    value: activeJobCounts?.activeUsers ?? '—',
                    className: 'text-highlight-emerald',
                    description: t('overviewDashboard.currentActiveUsersHint'),
                    icon: UsersRoundIcon,
                  },
                ]
              : []),
            {
              title: t('overviewDashboard.allocation'),
              value: allocation === undefined ? '—' : `${allocation}%`,
              className: 'text-highlight-orange',
              description: t('overviewDashboard.allocationHint'),
              icon: GpuIcon,
            },
          ]}
        />
        <section aria-labelledby="submission-statistics-title" className="grid min-w-0 gap-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2
              id="submission-statistics-title"
              className="text-muted-foreground text-sm font-medium"
            >
              {t('overviewDashboard.trainingSubmissions')}
            </h2>
            <JobDateRangeSelect days={overviewDays} onChange={setOverviewDays} size="sm" />
          </div>
          <div className="grid min-w-0 gap-4 @4xl/main:grid-cols-2">
            <JobActivityPanel
              rows={jobStatus}
              days={overviewDays}
              onOpen={(phase) => openClusterJobs([phase])}
              {...jobPanelState}
            />
            <UserSubmissionsPanel rows={userSubmissions} days={overviewDays} {...jobPanelState} />
          </div>
        </section>
        <div className="grid min-w-0 gap-4 @4xl/main:grid-cols-2">
          <AcceleratorPanel
            rows={accelerators}
            summary={acceleratorSummary}
            loading={nodeQuery.isPending || resourcesQuery.isPending}
            error={nodeQuery.isError || resourcesQuery.isError || hasAccountScheduling === false}
            onOpen={() => setTab('nodes')}
          />
          {volcano && <AccountQueuePanel onOpen={() => setTab('queue')} />}
        </div>
      </TabsContent>
      <TabsContent value="jobs">
        <DeploymentsUnavailableNotice
          unavailable={
            jobQuery.data?.deploymentsUnavailable || jobFacetsQuery.data?.deploymentsUnavailable
          }
        />
        <RemoteDataTable
          info={{
            title: '作业信息',
            description:
              tableDays === -1
                ? t('overviewDashboard.allClusterJobs')
                : t(
                    search.submitted
                      ? 'overviewDashboard.clusterJobsRange'
                      : 'overviewDashboard.clusterJobsWithRunning',
                    { days: tableDays }
                  ),
          }}
          query={jobQuery}
          state={tableState}
          columns={columns}
          getRowId={(row) => row.deployment?.id ?? row.jobName}
          toolbarConfig={toolbarConfig}
        >
          <JobDateRangeSelect
            days={tableDays}
            allowAll
            onChange={(value) =>
              tableState.setColumnFilters((current) => [
                ...current.filter(({ id }) => id !== 'days'),
                { id: 'days', value: [String(value)] },
              ])
            }
          />
        </RemoteDataTable>
      </TabsContent>
      {volcano && (
        <TabsContent value="queue">
          <QueueBoard
            mine={search.mine}
            onMineChange={(mine) =>
              void navigate({ search: { tab: 'queue', mine: mine || undefined } })
            }
          />
        </TabsContent>
      )}
      <TabsContent value="nodes">
        <DataTable
          info={{
            title: '节点信息',
            description: '集群节点维度的资源分配情况',
          }}
          storageKey="overview_nodelist"
          query={nodeQuery}
          columns={getNodeColumns(
            getNicknameByName,
            resourcesQuery.data?.map((r) => r.name),
            false,
            getDateLocale()
          )}
          toolbarConfig={nodesToolbarConfig}
        />
      </TabsContent>
    </Tabs>
  )
}
