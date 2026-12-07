import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import type { ColumnDef } from '@tanstack/react-table'
import { ArrowLeftIcon, ChevronRightIcon, MessageSquareIcon, ShieldIcon } from 'lucide-react'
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
import TooltipButton from '@/components/button/tooltip-button'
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
const auditTableClassName =
  '@container/audit min-w-0 [&_[data-slot=table]]:table-fixed [&_[data-slot=table-header]]:bg-muted/40 [&_[data-slot=table-head]]:h-9'
const countColumn = {
  className: 'w-16 px-2 text-center whitespace-normal tabular-nums @lg/audit:w-22',
}
const subjectCountColumn = {
  className: 'w-[14%] px-2 text-center whitespace-normal tabular-nums',
}

function IdentityBadge({ identity }: { identity: AgentIdentity }) {
  const { t } = useTranslation()
  const isAdmin = identity === 'admin'
  return (
    <Badge
      variant={isAdmin ? 'outline' : 'secondary'}
      className={isAdmin ? 'border-primary/20 bg-primary/5 text-primary' : 'text-muted-foreground'}
    >
      {isAdmin && <ShieldIcon aria-hidden />}
      {t(isAdmin ? 'agentAudit.identityAdmin' : 'agentAudit.identityUser')}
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
      meta: { className: 'w-[24%]' },
      cell: ({ row }) => <UserLabel info={row.original} detailed />,
    },
    {
      id: 'identity',
      accessorKey: 'identityScope',
      header: t('agentAudit.identity'),
      meta: { className: 'w-[16%] px-2' },
      cell: ({ row }) => <IdentityBadge identity={row.original.identityScope} />,
    },
    {
      accessorKey: 'conversationCount',
      header: t('agentAudit.conversationCount'),
      meta: subjectCountColumn,
    },
    {
      accessorKey: 'messageCount',
      header: t('agentAudit.messageCount'),
      meta: subjectCountColumn,
    },
    {
      accessorKey: 'updatedAt',
      header: t('agentAudit.updatedAt'),
      meta: { className: 'text-muted-foreground w-[24%] px-2 text-right tabular-nums' },
      cell: ({ row }) => <TimeDistance date={new Date(row.original.updatedAt).toISOString()} />,
    },
    {
      id: 'history',
      header: () => <span className="sr-only">{t('agentAudit.actions')}</span>,
      enableHiding: false,
      meta: {
        className:
          'w-[8%] px-1 text-right @lg/audit:text-start @max-lg/audit:sticky @max-lg/audit:right-0 @max-lg/audit:border-s @max-lg/audit:bg-background',
      },
      cell: ({ row }) => (
        <TooltipButton
          type="button"
          variant="ghost"
          size="icon"
          className="text-muted-foreground hover:text-primary size-8"
          aria-label={t('agentAudit.viewHistory')}
          tooltipContent={t('agentAudit.viewHistory')}
          onClick={() => onSelect(row.original)}
        >
          <ChevronRightIcon aria-hidden className="size-3.5" />
        </TooltipButton>
      ),
    },
  ]

  return (
    <div className="max-w-6xl space-y-4">
      <PageTitle title={t('navigation.agentConversations')} className="sm:h-auto" />
      <RemoteDataTable
        query={query}
        state={state}
        columns={columns}
        getRowId={(row) => row.userId + ':' + row.identityScope}
        pageSizeOptions={auditPageSizes}
        className={`${auditTableClassName} [&_[data-slot=table]]:min-w-[35rem]`}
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
      cell: ({ row, table }) => {
        const { title, messageCount, updatedAt } = row.original
        const label = title || t('craterAgent.newConversation')
        const hasMessageCount = table.getColumn('messageCount')?.getIsVisible()
        const hasUpdatedAt = table.getColumn('updatedAt')?.getIsVisible()
        return (
          <div className="min-w-0">
            <Button
              type="button"
              variant="ghost"
              className="group/conversation hover:text-primary h-auto min-h-6 w-full min-w-0 justify-start gap-2.5 px-0 py-0 text-start whitespace-normal hover:bg-transparent focus-visible:ring-inset has-[>svg]:px-0 dark:hover:bg-transparent"
              title={label}
              onClick={() => onSelect(row.original)}
            >
              <span
                aria-hidden="true"
                className="bg-muted text-muted-foreground hidden size-8 shrink-0 place-items-center rounded-md @lg/audit:grid"
              >
                <MessageSquareIcon className="size-4" />
              </span>
              <span className="line-clamp-2 min-w-0 flex-1 wrap-anywhere">{label}</span>
              <ChevronRightIcon
                aria-hidden
                className="text-muted-foreground group-hover/conversation:text-primary size-3.5"
              />
            </Button>
            {(hasMessageCount || hasUpdatedAt) && (
              <div className="text-muted-foreground mt-0.5 flex items-center gap-2 text-xs tabular-nums @lg/audit:hidden">
                {hasMessageCount && (
                  <span
                    className="inline-flex items-center gap-1"
                    title={t('agentAudit.messageCount')}
                  >
                    <MessageSquareIcon aria-hidden className="size-3" />
                    <span className="sr-only">{t('agentAudit.messageCount')} </span>
                    {messageCount}
                  </span>
                )}
                {hasMessageCount && hasUpdatedAt && <span aria-hidden>·</span>}
                {hasUpdatedAt && <TimeDistance date={new Date(updatedAt).toISOString()} />}
              </div>
            )}
          </div>
        )
      },
    },
    {
      accessorKey: 'messageCount',
      header: t('agentAudit.messageCount'),
      meta: { className: `${countColumn.className} @max-lg/audit:hidden` },
    },
    {
      accessorKey: 'updatedAt',
      header: t('agentAudit.updatedAt'),
      meta: { className: 'text-muted-foreground w-44 px-4 tabular-nums @max-lg/audit:hidden' },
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
      className={auditTableClassName}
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

  const heading = (
    <div className="min-w-0 space-y-1">
      <h1 className="text-xl leading-tight font-bold wrap-anywhere">
        {conversation
          ? conversation.title || t('craterAgent.newConversation')
          : t('agentAudit.conversations')}
      </h1>
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <UserLabel info={subject} className="text-muted-foreground" />
        <IdentityBadge identity={subject.identityScope} />
      </div>
    </div>
  )

  if (conversation) {
    return (
      <AdminAgentConversationAudit
        key={conversation.id}
        conversation={conversation}
        heading={heading}
        onBack={() => setConversation(undefined)}
      />
    )
  }

  return (
    <div className="min-w-0 space-y-4">
      <header className="flex min-w-0 items-start gap-2">
        <TooltipButton
          type="button"
          variant="ghost"
          size="icon"
          className="text-muted-foreground -ml-1 size-8"
          aria-label={t('agentAudit.backToUsers')}
          tooltipContent={t('agentAudit.backToUsers')}
          onClick={() => setSubject(undefined)}
        >
          <ArrowLeftIcon aria-hidden />
        </TooltipButton>
        {heading}
      </header>
      <SubjectConversationList
        subject={subject}
        state={conversationTable}
        onSelect={setConversation}
      />
    </div>
  )
}
