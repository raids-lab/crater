import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import type { ColumnDef } from '@tanstack/react-table'
import { ArrowLeftIcon, ChevronRightIcon } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import { AdminAgentConversationAudit } from '@/components/agent/admin-agent-conversation-audit'
import { TimeDistance } from '@/components/custom/time-distance'
import UserLabel from '@/components/label/user-label'
import PageTitle from '@/components/layout/page-title'
import { RemoteDataTable } from '@/components/query-table/remote'

import {
  type AdminAgentConversation,
  type AdminAgentSubject,
  type AgentIdentity,
  apiAdminGetAgentConversations,
  apiAdminGetAgentSubjects,
} from '@/services/api/agent'

import useRemoteTableState, { type RemoteTableState } from '@/hooks/use-remote-table-state'

export const Route = createFileRoute('/admin/agent/')({
  component: AgentOperationsPage,
})

const auditPageSizes = [5, 10, 20, 50, 100]

function IdentityBadge({ identity }: { identity: AgentIdentity }) {
  const { t } = useTranslation()
  return (
    <Badge variant={identity === 'admin' ? 'default' : 'secondary'}>
      {t(identity === 'admin' ? 'agentAudit.identityAdmin' : 'agentAudit.identityUser')}
    </Badge>
  )
}

function SubjectList({ onSelect }: { onSelect: (subject: AdminAgentSubject) => void }) {
  const { t } = useTranslation()
  const state = useRemoteTableState('admin-agent-subjects', { pageSize: 10 })
  const { page, page_size: pageSize, search, filters } = state.params
  const scope = filters.identityScope?.[0]
  const identityScope = scope === 'user' || scope === 'admin' ? scope : undefined
  const query = useQuery({
    queryKey: ['admin', 'agent', 'subjects', page, pageSize, search, identityScope],
    queryFn: ({ signal }) =>
      apiAdminGetAgentSubjects({ page, pageSize, search, identityScope }, signal),
    placeholderData: keepPreviousData,
  })
  const columns: ColumnDef<AdminAgentSubject>[] = [
    {
      id: 'user',
      accessorKey: 'username',
      header: t('agentAudit.user'),
      cell: ({ row }) => <UserLabel info={row.original} />,
    },
    {
      id: 'identity',
      accessorKey: 'identityScope',
      header: t('agentAudit.identity'),
      cell: ({ row }) => <IdentityBadge identity={row.original.identityScope} />,
    },
    {
      accessorKey: 'conversationCount',
      header: t('agentAudit.conversationCount'),
    },
    {
      accessorKey: 'messageCount',
      header: t('agentAudit.messageCount'),
    },
    {
      accessorKey: 'updatedAt',
      header: t('agentAudit.updatedAt'),
      cell: ({ row }) => <TimeDistance date={new Date(row.original.updatedAt).toISOString()} />,
    },
    {
      id: 'history',
      header: t('agentAudit.actions'),
      enableHiding: false,
      cell: ({ row }) => (
        <Button variant="ghost" size="sm" onClick={() => onSelect(row.original)}>
          {t('agentAudit.viewHistory')}
          <ChevronRightIcon />
        </Button>
      ),
    },
  ]

  return (
    <div className="space-y-4">
      <PageTitle title={t('agentAudit.title')} description={t('agentAudit.description')} />
      <RemoteDataTable
        query={query}
        state={state}
        columns={columns}
        getRowId={(row) => row.userId + ':' + row.identityScope}
        pageSizeOptions={auditPageSizes}
        toolbarConfig={{
          globalSearch: { enabled: true, placeholder: t('agentAudit.searchPlaceholder') },
          filterOptions: [],
          getHeader: (key) => t('agentAudit.' + key),
        }}
        withI18n
      >
        <Select
          value={identityScope ?? 'all'}
          onValueChange={(value) =>
            state.setColumnFilters(value === 'all' ? [] : [{ id: 'identityScope', value }])
          }
        >
          <SelectTrigger
            className="bg-background w-full sm:w-auto"
            aria-label={t('agentAudit.identityFilter')}
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">{t('agentAudit.identityAll')}</SelectItem>
            <SelectItem value="user">{t('agentAudit.identityUser')}</SelectItem>
            <SelectItem value="admin">{t('agentAudit.identityAdmin')}</SelectItem>
          </SelectContent>
        </Select>
      </RemoteDataTable>
    </div>
  )
}

function SubjectConversationList({
  subject,
  state,
  onSelect,
}: {
  subject: AdminAgentSubject
  state: RemoteTableState
  onSelect: (conversation: AdminAgentConversation) => void
}) {
  const { t } = useTranslation()
  const { page, page_size: pageSize, search } = state.params
  const { userId, identityScope } = subject
  const query = useQuery({
    queryKey: ['admin', 'agent', 'conversations', userId, identityScope, page, pageSize, search],
    queryFn: ({ signal }) =>
      apiAdminGetAgentConversations({ page, pageSize, search, userId, identityScope }, signal),
    placeholderData: keepPreviousData,
  })
  const columns: ColumnDef<AdminAgentConversation>[] = [
    {
      id: 'conversationTitle',
      accessorKey: 'title',
      header: t('agentAudit.conversationTitle'),
      enableHiding: false,
      cell: ({ row }) => {
        const title = row.original.title || t('craterAgent.newConversation')
        return (
          <Button
            variant="link"
            className="h-auto max-w-[min(26rem,52vw)] justify-start px-0 py-1 text-left whitespace-normal"
            onClick={() => onSelect(row.original)}
          >
            <span className="line-clamp-2 wrap-anywhere" title={title}>
              {title}
            </span>
          </Button>
        )
      },
    },
    {
      accessorKey: 'messageCount',
      header: t('agentAudit.messageCount'),
    },
    {
      accessorKey: 'updatedAt',
      header: t('agentAudit.updatedAt'),
      cell: ({ row }) => <TimeDistance date={new Date(row.original.updatedAt).toISOString()} />,
    },
  ]

  return (
    <RemoteDataTable
      query={query}
      state={state}
      columns={columns}
      getRowId={(row) => row.id}
      pageSizeOptions={auditPageSizes}
      toolbarConfig={{
        globalSearch: { enabled: true, placeholder: t('agentAudit.searchConversations') },
        filterOptions: [],
        getHeader: (key) => t('agentAudit.' + key),
      }}
      withI18n
    />
  )
}

function AgentOperationsPage() {
  const { t } = useTranslation()
  const [subject, setSubject] = useState<AdminAgentSubject>()
  const [conversation, setConversation] = useState<AdminAgentConversation>()
  const conversationTable = useRemoteTableState('admin-agent-conversations', { pageSize: 10 })

  if (!subject) {
    return (
      <SubjectList
        onSelect={(selected) => {
          conversationTable.setSearch('')
          setSubject(selected)
        }}
      />
    )
  }

  return (
    <div className="min-w-0 space-y-4">
      <Button
        variant="ghost"
        size="sm"
        className="-ml-2 px-2"
        onClick={() => (conversation ? setConversation(undefined) : setSubject(undefined))}
      >
        <ArrowLeftIcon />
        {t(conversation ? 'agentAudit.backToConversationList' : 'agentAudit.backToUsers')}
      </Button>
      <header className="min-w-0 space-y-2">
        <h1 className="text-xl font-bold wrap-anywhere">
          {conversation
            ? conversation.title || t('craterAgent.newConversation')
            : t('agentAudit.conversations')}
        </h1>
        <div className="flex flex-wrap items-center gap-2">
          <UserLabel info={subject} />
          <IdentityBadge identity={subject.identityScope} />
        </div>
      </header>

      {conversation ? (
        <AdminAgentConversationAudit key={conversation.id} conversationId={conversation.id} />
      ) : (
        <SubjectConversationList
          subject={subject}
          state={conversationTable}
          onSelect={setConversation}
        />
      )}
    </div>
  )
}
