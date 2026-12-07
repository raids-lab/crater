import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import type { ColumnDef } from '@tanstack/react-table'
import { format } from 'date-fns'
import { ArrowLeftIcon, BotIcon, EyeIcon } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { ScrollArea } from '@/components/ui/scroll-area'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import {
  AgentAssistantContent,
  agentAssistantBlocks,
  agentMessageText,
} from '@/components/agent/agent-message-content'
import { AgentProgressCard } from '@/components/agent/agent-progress-card'
import { getSavedAgentProgress } from '@/components/agent/agent-response-progress'
import { AgentRecordedToolCard } from '@/components/agent/agent-tool-card'
import { RemoteDataTable } from '@/components/query-table/remote'

import {
  type AdminAgentConversation,
  type AdminAgentSubject,
  type AgentIdentity,
  apiAdminGetAgentConversationMessages,
  apiAdminGetAgentConversations,
  apiAdminGetAgentSubjects,
} from '@/services/api/agent'

import useRemoteTableState, { type RemoteTableState } from '@/hooks/use-remote-table-state'

import { cn } from '@/lib/utils'

export const Route = createFileRoute('/admin/agent/')({
  component: AgentOperationsPage,
})

function identityLabel(identity: AgentIdentity, t: ReturnType<typeof useTranslation>['t']) {
  return identity === 'admin' ? t('agentAudit.identityAdmin') : t('agentAudit.identityUser')
}

function ConversationMessages({ conversation }: { conversation: AdminAgentConversation }) {
  const { t } = useTranslation()
  const { data, isLoading, isFetching, isError, refetch } = useQuery({
    queryKey: ['admin', 'agent', 'conversations', conversation.id, 'messages'],
    queryFn: () => apiAdminGetAgentConversationMessages(conversation.id).then((res) => res.data),
    refetchInterval: (query) =>
      query.state.data?.some((message) => message.run?.status === 'running') ? 2_000 : false,
  })

  if (isLoading) {
    return (
      <p className="text-muted-foreground py-8 text-center text-sm">
        {t('agentAudit.loadingMessages')}
      </p>
    )
  }

  return (
    <div className="min-w-0 space-y-3">
      <div className="text-muted-foreground flex flex-wrap items-center justify-between gap-2 text-xs">
        <p className="wrap-anywhere">
          {t('agentAudit.conversationID')} <code>{conversation.id}</code>
        </p>
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={isFetching}
          onClick={() => void refetch()}
        >
          {t('common.refresh')}
        </Button>
      </div>
      {isError && (
        <p role="alert" className="text-destructive text-sm">
          {t('agentAudit.loadMessagesFailed')}
        </p>
      )}
      <ScrollArea className="h-[min(58vh,640px)] pr-4">
        <div className="space-y-4">
          {(data ?? []).map((message) => {
            const fromUser = message.role === 'user'
            const blocks = fromUser ? [] : agentAssistantBlocks(message.parts)
            const progress = getSavedAgentProgress(message)
            const interrupted = message.run?.status === 'canceled'
            return (
              <div
                key={message.id}
                className={cn('flex min-w-0 flex-col', fromUser ? 'items-end' : 'items-start')}
              >
                <div
                  className={cn(
                    'max-w-[90%] min-w-0 space-y-2 rounded-xl px-4 py-3 text-sm leading-6 wrap-anywhere',
                    fromUser ? 'bg-primary text-primary-foreground' : 'bg-muted'
                  )}
                >
                  {fromUser ? (
                    <p className="whitespace-pre-wrap">{agentMessageText(message)}</p>
                  ) : (
                    <AgentAssistantContent
                      blocks={blocks}
                      interrupted={interrupted}
                      renderTool={(part) => (
                        <AgentRecordedToolCard
                          key={part.toolCallId}
                          part={part}
                          interrupted={interrupted}
                        />
                      )}
                    />
                  )}
                  {!fromUser && blocks.length === 0 && !progress && (
                    <p className="text-muted-foreground">{t('agentAudit.structuredMessage')}</p>
                  )}
                  {!fromUser && message.run?.status === 'completed' && (
                    <p className="text-muted-foreground text-xs">
                      {t('craterAgent.progress.phase.complete')}
                    </p>
                  )}
                </div>
                {progress && (
                  <div className="max-w-[90%] min-w-0 px-2">
                    <AgentProgressCard progress={progress} />
                  </div>
                )}
              </div>
            )
          })}
          {!isError && !data?.length && (
            <p className="text-muted-foreground py-8 text-center text-sm">
              {t('agentAudit.noMessages')}
            </p>
          )}
        </div>
      </ScrollArea>
    </div>
  )
}

const auditPageSizes = [5, 10, 20, 50, 100]

function SubjectConversationList({
  subject,
  tableState,
  onSelect,
}: {
  subject: AdminAgentSubject
  tableState: RemoteTableState
  onSelect: (conversation: AdminAgentConversation) => void
}) {
  const { t } = useTranslation()
  const { page, page_size: pageSize } = tableState.params
  const query = useQuery({
    queryKey: [
      'admin',
      'agent',
      'conversations',
      subject.userId,
      subject.identityScope,
      page,
      pageSize,
    ],
    queryFn: ({ signal }) =>
      apiAdminGetAgentConversations(
        { page, pageSize, userId: subject.userId, identityScope: subject.identityScope },
        signal
      ),
    placeholderData: keepPreviousData,
  })

  const columns: ColumnDef<AdminAgentConversation>[] = [
    {
      accessorKey: 'title',
      header: t('agentAudit.conversationTitle'),
      cell: ({ row: { original } }) => {
        const title = original.title || t('craterAgent.newConversation')
        return (
          <div className="max-w-96 truncate font-medium" title={title}>
            {title}
          </div>
        )
      },
    },
    { accessorKey: 'messageCount', header: t('agentAudit.messageCount') },
    {
      accessorKey: 'updatedAt',
      header: t('agentAudit.updatedAt'),
      cell: ({ row }) => format(row.original.updatedAt, 'yyyy-MM-dd HH:mm:ss'),
    },
    {
      id: 'actions',
      header: () => <div className="text-right">{t('agentAudit.actions')}</div>,
      cell: ({ row }) => (
        <div className="text-right">
          <Button
            size="icon"
            variant="ghost"
            aria-label={t('agentAudit.viewConversation')}
            onClick={() => onSelect(row.original)}
          >
            <EyeIcon />
          </Button>
        </div>
      ),
    },
  ]

  return (
    <RemoteDataTable
      query={query}
      state={tableState}
      columns={columns}
      getRowId={(conversation) => conversation.id}
      pageSizeOptions={auditPageSizes}
      className="[&_[data-slot=table-container]]:max-h-[min(54vh,580px)]"
      withI18n
    />
  )
}

function AgentOperationsPage() {
  const { t } = useTranslation()
  const subjectTable = useRemoteTableState('admin-agent-subjects', { pageSize: 10 })
  const conversationTable = useRemoteTableState('admin-agent-conversations', { pageSize: 10 })
  const [identity, setIdentity] = useState<'all' | AgentIdentity>('all')
  const [selectedSubject, setSelectedSubject] = useState<AdminAgentSubject>()
  const [selectedConversation, setSelectedConversation] = useState<AdminAgentConversation>()
  const { page, page_size: pageSize, search } = subjectTable.params

  const query = useQuery({
    queryKey: ['admin', 'agent', 'subjects', page, pageSize, search, identity],
    queryFn: ({ signal }) =>
      apiAdminGetAgentSubjects(
        { page, pageSize, search, identityScope: identity === 'all' ? undefined : identity },
        signal
      ),
    placeholderData: keepPreviousData,
  })

  const openSubject = (subject: AdminAgentSubject) => {
    conversationTable.setPagination((current) => ({ ...current, pageIndex: 0 }))
    setSelectedSubject(subject)
  }

  const subjectColumns: ColumnDef<AdminAgentSubject>[] = [
    {
      accessorKey: 'username',
      header: t('agentAudit.user'),
      cell: ({ row: { original } }) => (
        <Button
          variant="link"
          className="h-auto flex-col items-start p-0 text-left"
          onClick={() => openSubject(original)}
        >
          <span className="font-medium">{original.nickname || original.username}</span>
          <span className="text-muted-foreground text-xs font-normal">@{original.username}</span>
        </Button>
      ),
    },
    {
      accessorKey: 'identityScope',
      header: t('agentAudit.identity'),
      cell: ({ row: { original } }) => (
        <Badge variant={original.identityScope === 'admin' ? 'default' : 'secondary'}>
          {identityLabel(original.identityScope, t)}
        </Badge>
      ),
    },
    { accessorKey: 'conversationCount', header: t('agentAudit.conversationCount') },
    { accessorKey: 'messageCount', header: t('agentAudit.messageCount') },
    {
      accessorKey: 'updatedAt',
      header: t('agentAudit.updatedAt'),
      cell: ({ row }) => format(row.original.updatedAt, 'yyyy-MM-dd HH:mm:ss'),
    },
    {
      id: 'actions',
      header: () => <div className="text-right">{t('agentAudit.actions')}</div>,
      cell: ({ row }) => (
        <div className="text-right">
          <Button
            size="icon"
            variant="ghost"
            aria-label={t('agentAudit.viewHistory')}
            onClick={() => openSubject(row.original)}
          >
            <EyeIcon />
          </Button>
        </div>
      ),
    },
  ]

  return (
    <div className="space-y-4">
      <RemoteDataTable
        info={{ title: t('agentAudit.title'), description: t('agentAudit.description') }}
        query={query}
        state={subjectTable}
        columns={subjectColumns}
        getRowId={(subject) => subject.userId + '-' + subject.identityScope}
        pageSizeOptions={auditPageSizes}
        withI18n
        briefChildren={
          <div className="flex flex-col gap-3 sm:flex-row">
            <Input
              value={subjectTable.search}
              className="max-w-md"
              placeholder={t('agentAudit.searchPlaceholder')}
              onChange={(event) => subjectTable.setSearch(event.target.value)}
            />
            <Select
              value={identity}
              onValueChange={(value) => {
                setIdentity(value as typeof identity)
                subjectTable.setPagination((current) => ({ ...current, pageIndex: 0 }))
              }}
            >
              <SelectTrigger className="w-full sm:w-40" aria-label={t('agentAudit.identityFilter')}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t('agentAudit.identityAll')}</SelectItem>
                <SelectItem value="user">{t('agentAudit.identityUser')}</SelectItem>
                <SelectItem value="admin">{t('agentAudit.identityAdmin')}</SelectItem>
              </SelectContent>
            </Select>
          </div>
        }
      />

      <Dialog
        open={selectedSubject !== undefined}
        onOpenChange={(open) => {
          if (!open) {
            setSelectedConversation(undefined)
            setSelectedSubject(undefined)
          }
        }}
      >
        <DialogContent className="max-h-[90vh] overflow-hidden sm:max-w-5xl">
          <DialogHeader>
            {selectedConversation && (
              <div>
                <Button
                  variant="ghost"
                  className="-ml-2 h-8 px-2"
                  onClick={() => setSelectedConversation(undefined)}
                >
                  <ArrowLeftIcon />
                  {t('agentAudit.backToConversationList')}
                </Button>
              </div>
            )}
            <DialogTitle className="flex items-center gap-2 pr-8">
              <BotIcon className="text-primary size-5 shrink-0" />
              <span className="truncate">
                {selectedConversation
                  ? selectedConversation.title || t('craterAgent.newConversation')
                  : selectedSubject?.nickname || selectedSubject?.username}
              </span>
            </DialogTitle>
            <DialogDescription>
              {selectedSubject &&
                t('agentAudit.dialogDescription', {
                  nickname: selectedSubject.nickname || selectedSubject.username,
                  username: selectedSubject.username,
                  identity: identityLabel(selectedSubject.identityScope, t),
                })}
            </DialogDescription>
          </DialogHeader>
          {selectedSubject && selectedConversation && (
            <ConversationMessages conversation={selectedConversation} />
          )}
          {selectedSubject && !selectedConversation && (
            <SubjectConversationList
              key={`${selectedSubject.userId}-${selectedSubject.identityScope}`}
              subject={selectedSubject}
              tableState={conversationTable}
              onSelect={setSelectedConversation}
            />
          )}
        </DialogContent>
      </Dialog>
    </div>
  )
}
