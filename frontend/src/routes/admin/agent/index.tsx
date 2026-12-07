import { useQuery } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { format } from 'date-fns'
import { ArrowLeftIcon, BotIcon, ChevronLeftIcon, ChevronRightIcon, EyeIcon } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useDebounceValue } from 'usehooks-ts'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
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
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'

import {
  AgentAssistantContent,
  agentAssistantBlocks,
  agentMessageText,
} from '@/components/agent/agent-message-content'
import { AgentProgressCard } from '@/components/agent/agent-progress-card'
import { getSavedAgentProgress } from '@/components/agent/agent-response-progress'
import { AgentRecordedToolCard } from '@/components/agent/agent-tool-card'
import PageTitle from '@/components/layout/page-title'

import {
  type AdminAgentConversation,
  type AdminAgentSubject,
  type AgentIdentity,
  apiAdminGetAgentConversationMessages,
  apiAdminGetAgentConversations,
  apiAdminGetAgentSubjects,
} from '@/services/api/agent'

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

function SubjectConversationList({
  subject,
  onSelect,
}: {
  subject: AdminAgentSubject
  onSelect: (conversation: AdminAgentConversation) => void
}) {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const pageSize = 20
  const { data, isLoading } = useQuery({
    queryKey: [
      'admin',
      'agent',
      'conversations',
      subject.userId,
      subject.identityScope,
      page,
      pageSize,
    ],
    queryFn: () =>
      apiAdminGetAgentConversations({
        page,
        pageSize,
        userId: subject.userId,
        identityScope: subject.identityScope,
      }).then((res) => res.data),
  })
  const conversations = data?.items ?? []
  const totalPages = Math.max(1, Math.ceil((data?.total ?? 0) / pageSize))

  return (
    <div className="space-y-4">
      <ScrollArea className="h-[min(56vh,600px)] pr-3">
        <div className="overflow-x-auto rounded-md border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('agentAudit.conversationTitle')}</TableHead>
                <TableHead>{t('agentAudit.messageCount')}</TableHead>
                <TableHead>{t('agentAudit.updatedAt')}</TableHead>
                <TableHead className="w-20 text-right">{t('agentAudit.actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {conversations.map((conversation) => (
                <TableRow key={conversation.id}>
                  <TableCell
                    className="max-w-96 truncate font-medium"
                    title={conversation.title || t('craterAgent.newConversation')}
                  >
                    {conversation.title || t('craterAgent.newConversation')}
                  </TableCell>
                  <TableCell>{conversation.messageCount}</TableCell>
                  <TableCell>{format(conversation.updatedAt, 'yyyy-MM-dd HH:mm:ss')}</TableCell>
                  <TableCell className="text-right">
                    <Button
                      size="icon"
                      variant="ghost"
                      aria-label={t('agentAudit.viewConversation')}
                      onClick={() => onSelect(conversation)}
                    >
                      <EyeIcon />
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
              {!isLoading && conversations.length === 0 && (
                <TableRow>
                  <TableCell colSpan={4} className="text-muted-foreground h-24 text-center">
                    {t('agentAudit.emptyConversations')}
                  </TableCell>
                </TableRow>
              )}
              {isLoading && (
                <TableRow>
                  <TableCell colSpan={4} className="text-muted-foreground h-24 text-center">
                    {t('agentAudit.loadingConversations')}
                  </TableCell>
                </TableRow>
              )}
            </TableBody>
          </Table>
        </div>
      </ScrollArea>
      <div className="flex items-center justify-end gap-3">
        <span className="text-muted-foreground text-sm">
          {t('agentAudit.pagination', { page, totalPages, total: data?.total ?? 0 })}
        </span>
        <Button
          size="icon"
          variant="outline"
          aria-label={t('agentAudit.previousPage')}
          disabled={page <= 1 || isLoading}
          onClick={() => setPage((current) => Math.max(1, current - 1))}
        >
          <ChevronLeftIcon />
        </Button>
        <Button
          size="icon"
          variant="outline"
          aria-label={t('agentAudit.nextPage')}
          disabled={page >= totalPages || isLoading}
          onClick={() => setPage((current) => Math.min(totalPages, current + 1))}
        >
          <ChevronRightIcon />
        </Button>
      </div>
    </div>
  )
}

function AgentOperationsPage() {
  const { t } = useTranslation()
  const [search, setSearch] = useState('')
  const [debouncedSearch] = useDebounceValue(search.trim(), 300)
  const [identity, setIdentity] = useState<'all' | AgentIdentity>('all')
  const [page, setPage] = useState(1)
  const [selectedSubject, setSelectedSubject] = useState<AdminAgentSubject>()
  const [selectedConversation, setSelectedConversation] = useState<AdminAgentConversation>()
  const pageSize = 20

  const { data, isLoading } = useQuery({
    queryKey: ['admin', 'agent', 'subjects', page, pageSize, debouncedSearch, identity],
    queryFn: () =>
      apiAdminGetAgentSubjects({
        page,
        pageSize,
        search: debouncedSearch || undefined,
        identityScope: identity === 'all' ? undefined : identity,
      }).then((res) => res.data),
  })
  const subjects = data?.items ?? []
  const totalPages = Math.max(1, Math.ceil((data?.total ?? 0) / pageSize))

  const closeSubject = () => {
    setSelectedSubject(undefined)
    setSelectedConversation(undefined)
  }

  return (
    <div className="space-y-4">
      <PageTitle title={t('agentAudit.title')} description={t('agentAudit.description')} />

      <Card className="gap-0 py-0">
        <CardContent className="space-y-4 p-4">
          <div className="flex flex-col gap-3 sm:flex-row">
            <Input
              value={search}
              className="max-w-md"
              placeholder={t('agentAudit.searchPlaceholder')}
              onChange={(event) => {
                setSearch(event.target.value)
                setPage(1)
              }}
            />
            <Select
              value={identity}
              onValueChange={(value) => {
                setIdentity(value as typeof identity)
                setPage(1)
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
          <div className="overflow-x-auto rounded-md border">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('agentAudit.user')}</TableHead>
                  <TableHead>{t('agentAudit.identity')}</TableHead>
                  <TableHead>{t('agentAudit.conversationCount')}</TableHead>
                  <TableHead>{t('agentAudit.messageCount')}</TableHead>
                  <TableHead>{t('agentAudit.updatedAt')}</TableHead>
                  <TableHead className="w-20 text-right">{t('agentAudit.actions')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {subjects.map((subject) => (
                  <TableRow key={`${subject.userId}-${subject.identityScope}`}>
                    <TableCell>
                      <Button
                        variant="link"
                        className="h-auto flex-col items-start p-0 text-left"
                        onClick={() => setSelectedSubject(subject)}
                      >
                        <span className="font-medium">{subject.nickname || subject.username}</span>
                        <span className="text-muted-foreground text-xs font-normal">
                          @{subject.username}
                        </span>
                      </Button>
                    </TableCell>
                    <TableCell>
                      <Badge variant={subject.identityScope === 'admin' ? 'default' : 'secondary'}>
                        {identityLabel(subject.identityScope, t)}
                      </Badge>
                    </TableCell>
                    <TableCell>{subject.conversationCount}</TableCell>
                    <TableCell>{subject.messageCount}</TableCell>
                    <TableCell>{format(subject.updatedAt, 'yyyy-MM-dd HH:mm:ss')}</TableCell>
                    <TableCell className="text-right">
                      <Button
                        size="icon"
                        variant="ghost"
                        aria-label={t('agentAudit.viewHistory')}
                        onClick={() => setSelectedSubject(subject)}
                      >
                        <EyeIcon />
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
                {!isLoading && subjects.length === 0 && (
                  <TableRow>
                    <TableCell colSpan={6} className="text-muted-foreground h-24 text-center">
                      {t('agentAudit.empty')}
                    </TableCell>
                  </TableRow>
                )}
                {isLoading && (
                  <TableRow>
                    <TableCell colSpan={6} className="text-muted-foreground h-24 text-center">
                      {t('agentAudit.loading')}
                    </TableCell>
                  </TableRow>
                )}
              </TableBody>
            </Table>
          </div>
          <div className="flex items-center justify-end gap-3">
            <span className="text-muted-foreground text-sm">
              {t('agentAudit.subjectPagination', { page, totalPages, total: data?.total ?? 0 })}
            </span>
            <Button
              size="icon"
              variant="outline"
              aria-label={t('agentAudit.previousPage')}
              disabled={page <= 1 || isLoading}
              onClick={() => setPage((current) => Math.max(1, current - 1))}
            >
              <ChevronLeftIcon />
            </Button>
            <Button
              size="icon"
              variant="outline"
              aria-label={t('agentAudit.nextPage')}
              disabled={page >= totalPages || isLoading}
              onClick={() => setPage((current) => Math.min(totalPages, current + 1))}
            >
              <ChevronRightIcon />
            </Button>
          </div>
        </CardContent>
      </Card>

      <Dialog
        open={selectedSubject !== undefined}
        onOpenChange={(open) => {
          if (!open) closeSubject()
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
              onSelect={setSelectedConversation}
            />
          )}
        </DialogContent>
      </Dialog>
    </div>
  )
}
