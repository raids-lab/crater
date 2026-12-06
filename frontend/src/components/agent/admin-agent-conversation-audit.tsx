import { useQuery } from '@tanstack/react-query'
import { format } from 'date-fns'
import { RefreshCwIcon } from 'lucide-react'
import { Fragment, memo } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ScrollArea } from '@/components/ui/scroll-area'

import { toolDisplayName } from '@/components/agent/agent-tool-label'
import { MarkdownRenderer } from '@/components/form/markdown-renderer'

import {
  type AdminAgentAuditDetail,
  type AdminAgentAuditMessage,
  type AdminAgentAuditRun,
  type AdminAgentAuditTool,
  apiAdminGetAgentConversationAudit,
} from '@/services/api/agent'

import { cn } from '@/lib/utils'

const auditDateFormat = 'yyyy-MM-dd HH:mm:ss'

function AuditTools({
  tools,
  unattributed = false,
}: {
  tools: AdminAgentAuditTool[]
  unattributed?: boolean
}) {
  const { t } = useTranslation()
  return (
    <>
      {unattributed && (
        <p className="text-muted-foreground text-xs">{t('agentAudit.unattributedTools')}</p>
      )}
      <ul className="flex flex-wrap gap-2" aria-label={t('agentAudit.tools')}>
        {tools.map((tool, index) => (
          <li key={index} className="flex flex-wrap gap-2">
            <Badge variant={tool.status === 'error' ? 'destructive' : 'outline'}>
              {tool.name === 'unknown'
                ? t('agentAudit.unknownTool')
                : toolDisplayName(tool.name, t)}
              <span aria-hidden="true">·</span>
              {tool.reused && (
                <>
                  {t('craterAgent.toolStatus.reused')}
                  <span aria-hidden="true">·</span>
                </>
              )}
              {tool.status === 'unknown' ||
              tool.status === 'superseded' ||
              tool.status === 'unavailable'
                ? t(`agentAudit.status.${tool.status}`)
                : t(
                    `craterAgent.toolStatus.${tool.status === 'canceled' ? 'cancelled' : tool.status}`
                  )}
            </Badge>
            {tool.assistanceStatus && (
              <Badge
                variant={tool.assistanceStatus === 'options-error' ? 'destructive' : 'outline'}
                className="max-w-full whitespace-normal"
              >
                {t('agentAudit.assistance.label')}
                <span aria-hidden="true">·</span>
                {t(`agentAudit.assistance.${tool.assistanceStatus}`)}
              </Badge>
            )}
          </li>
        ))}
      </ul>
    </>
  )
}

function AuditMessage({ message }: { message: AdminAgentAuditMessage }) {
  const { t } = useTranslation()
  const fromUser = message.role === 'user'
  return (
    <div className={cn('flex', fromUser ? 'justify-end' : 'justify-start')}>
      <div
        className={cn(
          'max-w-[85%] min-w-0 space-y-2 rounded-xl px-4 py-3 text-sm leading-6 wrap-anywhere',
          fromUser ? 'bg-primary text-primary-foreground' : 'bg-muted'
        )}
      >
        {message.text ? (
          fromUser ? (
            <p className="whitespace-pre-wrap">{message.text}</p>
          ) : (
            <MarkdownRenderer>{message.text}</MarkdownRenderer>
          )
        ) : (
          <p className="text-muted-foreground">{t('agentAudit.structuredMessage')}</p>
        )}
        {message.tools?.length ? <AuditTools tools={message.tools} unattributed /> : null}
      </div>
    </div>
  )
}

function AuditRun({ run, sequence }: { run: AdminAgentAuditRun; sequence: number }) {
  const { t } = useTranslation()
  return (
    <div className="space-y-2 rounded-lg border px-3 py-2.5 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium">
          {t(run.formAssistance ? 'agentAudit.formAssistanceRunNumber' : 'agentAudit.runNumber', {
            sequence,
          })}
        </span>
        <Badge variant={run.status === 'failed' ? 'destructive' : 'secondary'}>
          {t(`agentAudit.status.${run.status}`)}
        </Badge>
      </div>
      <dl className="text-muted-foreground flex flex-wrap gap-x-4 gap-y-1 text-xs">
        <div className="flex flex-wrap gap-x-1">
          <dt>{t('agentAudit.startedAt')}</dt>
          <dd className="tabular-nums">{format(run.startedAt, auditDateFormat)}</dd>
        </div>
        {run.finishedAt != null && (
          <div className="flex flex-wrap gap-x-1">
            <dt>{t('agentAudit.finishedAt')}</dt>
            <dd className="tabular-nums">{format(run.finishedAt, auditDateFormat)}</dd>
          </div>
        )}
      </dl>
      {run.failureReason && (
        <p>
          {t('agentAudit.failureReason')} · {t(`agentAudit.failure.${run.failureReason}`)}
        </p>
      )}
      {run.tools?.length ? (
        <AuditTools tools={run.tools} />
      ) : (
        <p className="text-muted-foreground text-xs">{t('agentAudit.noToolRecords')}</p>
      )}
    </div>
  )
}

const AuditTranscript = memo(function AuditTranscript({ data }: { data: AdminAgentAuditDetail }) {
  const { t } = useTranslation()
  if (!data.messages.length && !data.runs.length && !data.unattributedTools?.length) {
    return (
      <p className="text-muted-foreground py-8 text-center text-sm">{t('agentAudit.noMessages')}</p>
    )
  }

  const messageIds = new Set(data.messages.map((message) => message.id))
  const runsByMessage = new Map<string, { run: AdminAgentAuditRun; sequence: number }[]>()
  const earlierRuns: { run: AdminAgentAuditRun; sequence: number }[] = []
  data.runs.forEach((run, index) => {
    const entry = { run, sequence: index + 1 }
    if (!messageIds.has(run.triggerMessageId)) {
      earlierRuns.push(entry)
      return
    }
    const entries = runsByMessage.get(run.triggerMessageId) ?? []
    entries.push(entry)
    runsByMessage.set(run.triggerMessageId, entries)
  })

  return (
    <ScrollArea className="h-[min(62vh,680px)] pr-4">
      <div className="space-y-3">
        {data.messages.map((message) => (
          <Fragment key={message.id}>
            <AuditMessage message={message} />
            {runsByMessage.get(message.id)?.map(({ run, sequence }) => (
              <AuditRun key={run.id} run={run} sequence={sequence} />
            ))}
          </Fragment>
        ))}
        {earlierRuns.length > 0 && (
          <section className="space-y-2">
            <h3 className="text-muted-foreground text-sm">{t('agentAudit.earlierRuns')}</h3>
            {earlierRuns.map(({ run, sequence }) => (
              <AuditRun key={run.id} run={run} sequence={sequence} />
            ))}
          </section>
        )}
        {data.unattributedTools?.length ? (
          <section className="space-y-2 rounded-lg border px-3 py-2.5">
            <AuditTools tools={data.unattributedTools} unattributed />
          </section>
        ) : null}
      </div>
    </ScrollArea>
  )
})

export function AdminAgentConversationAudit({ conversationId }: { conversationId: string }) {
  const { t } = useTranslation()
  const { data, isLoading, isError, isFetching, isRefetchError, refetch } = useQuery({
    queryKey: ['admin', 'agent', 'conversations', conversationId, 'audit'],
    queryFn: () => apiAdminGetAgentConversationAudit(conversationId).then((res) => res.data),
  })

  if (isLoading) {
    return (
      <p className="text-muted-foreground py-8 text-center text-sm">
        {t('agentAudit.loadingMessages')}
      </p>
    )
  }
  if (isError && !data) {
    return (
      <div className="flex flex-col items-center gap-3 py-8 text-sm">
        <p>{t('agentAudit.loadFailed')}</p>
        <Button size="sm" variant="outline" onClick={() => void refetch()}>
          {t('agentAudit.retry')}
        </Button>
      </div>
    )
  }
  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center justify-end gap-2">
        {isRefetchError && (
          <p role="status" className="text-destructive mr-auto text-sm">
            {t('agentAudit.refreshFailed')}
          </p>
        )}
        <Button size="sm" variant="outline" disabled={isFetching} onClick={() => void refetch()}>
          <RefreshCwIcon className={cn(isFetching && 'motion-safe:animate-spin')} />
          {t('agentAudit.refresh')}
        </Button>
      </div>
      {data && <AuditTranscript data={data} />}
    </div>
  )
}
