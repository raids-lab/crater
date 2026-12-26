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
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { PackageIcon } from 'lucide-react'
import { useEffect, useState } from 'react'

import { AgentActionButton } from '@/components/agent/agent-action-button'
import DocsButton from '@/components/button/docs-button'
import { useNewJobLink } from '@/components/job/new-job-button'
import TooltipLink from '@/components/label/tooltip-link'
import DataList, { DataListRemoteQuery } from '@/components/layout/data-list'
import { confirmedRemotePageTotal } from '@/components/query-table/remote-state'

import { deleteJobTemplate, listJobTemplate } from '@/services/api/jobtemplate'
import { JobType } from '@/services/api/vcjob'
import { accountListQueryKey, accountListQueryOptions } from '@/services/query/account-list-scope'

import { useAccountListScope } from '@/hooks/use-account-list-scope'

export const Route = createFileRoute('/portal/templates/')({
  component: RouteComponent,
})

const defaultListQuery: DataListRemoteQuery = {
  page: 1,
  pageSize: 10,
  search: '',
  owner: 'all',
  sortField: 'createdAt',
  sortDirection: 'descending',
}

function templateJobType(template: string): JobType {
  try {
    const { type } = JSON.parse(template)
    return Object.values(JobType).includes(type) ? type : JobType.Jupyter
  } catch {
    return JobType.Jupyter
  }
}

function TemplateLink({ template, id, name }: { template: string; id: number; name: string }) {
  const link = useNewJobLink(templateJobType(template))
  if (!link) return <p className="font-semibold">{name}</p>
  return (
    <TooltipLink
      {...link}
      search={{ fromTemplate: id }}
      name={<p className="text-left">{name}</p>}
      tooltip="使用该模板"
      className="font-semibold"
    />
  )
}

function RouteComponent() {
  const { scope, isCurrentScope } = useAccountListScope()
  if (!scope) return null
  return <AccountTemplates key={scope} scope={scope} isCurrentScope={isCurrentScope} />
}

function AccountTemplates({
  scope,
  isCurrentScope,
}: {
  scope: string
  isCurrentScope: () => boolean
}) {
  const queryClient = useQueryClient()
  const [listQuery, setListQuery] = useState(defaultListQuery)
  const [debouncedSearch, setDebouncedSearch] = useState(listQuery.search)

  useEffect(() => {
    const timeout = window.setTimeout(() => setDebouncedSearch(listQuery.search), 300)
    return () => window.clearTimeout(timeout)
  }, [listQuery.search])

  const requestQuery = {
    ...listQuery,
    search: debouncedSearch,
  }

  const templateQuery = useQuery({
    ...accountListQueryOptions(
      accountListQueryKey(['data', 'jobtemplate'], scope, requestQuery),
      isCurrentScope,
      (signal) =>
        listJobTemplate(
          {
            page: requestQuery.page,
            pageSize: requestQuery.pageSize,
            search: requestQuery.search,
            owner: requestQuery.owner,
            sort: requestQuery.sortDirection,
          },
          signal
        )
    ),
    select: (res) => res.data,
    placeholderData: keepPreviousData,
  })

  const { data: templatePage, isFetching, isError, isPlaceholderData, refetch } = templateQuery
  const rowsPending = isPlaceholderData || listQuery.search !== debouncedSearch

  const { mutate: handleDelete } = useMutation({
    mutationFn: (id: number) => deleteJobTemplate(id),
    onSuccess: () => {
      // 删除成功后，刷新数据
      queryClient.invalidateQueries({ queryKey: ['data', 'jobtemplate'] })
    },
  })

  return (
    <DataList
      items={
        templatePage?.items.map((jobTemplate) => ({
          id: jobTemplate.id,
          name: jobTemplate.name,
          desc: jobTemplate.describe,
          tag: [], // 假设 API 返回的是 tags 字段
          createdAt: jobTemplate.createdAt,
          template: jobTemplate.template,
          owner: jobTemplate.userInfo,
        })) || []
      }
      remote={{
        query: listQuery,
        total: rowsPending
          ? undefined
          : confirmedRemotePageTotal(templateQuery, listQuery.page, listQuery.pageSize),
        displayTotal: templatePage?.total,
        isPlaceholderData: rowsPending,
        isLoading: isFetching,
        isError,
        onRetry: () => void refetch(),
        availableSortFields: ['createdAt'],
        onQueryChange: setListQuery,
      }}
      title="作业模板"
      handleDelete={(id) => {
        if (!rowsPending && !isError) handleDelete(id)
      }}
      mainArea={(item) => {
        return (
          <div className="flex items-center gap-2">
            <div
              className={`bg-primary/10 text-primary flex size-10 items-center justify-center rounded-lg p-1`}
            >
              <PackageIcon />
            </div>
            <TemplateLink template={item.template || ''} id={item.id} name={item.name} />
          </div>
        )
      }}
      actionArea={
        <div className="flex w-full flex-wrap gap-2 sm:w-auto sm:flex-nowrap sm:gap-3">
          <AgentActionButton
            context={{
              action: 'choose-template',
              title: '选择作业模板',
              prompt: '说明作业目标，Agent 将解释模板选择原则；具体模板仍以当前页面列表为准。',
              route: '/portal/templates',
            }}
            label="AI 帮我选择模板"
          />
          <DocsButton title={'作业模板文档'} url="quick-start/jobtemplate" />
        </div>
      }
    />
  )
}
