import { useQuery } from '@tanstack/react-query'
import { format } from 'date-fns'
import { ChevronRightIcon, RefreshCwIcon } from 'lucide-react'
import { memo } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'

import { toolDisplayName, toolStatusLabel } from '@/components/agent/agent-tool-label'
import { CopyButton } from '@/components/button/copy-button'
import { MarkdownRenderer } from '@/components/form/markdown-renderer'
import TooltipLink from '@/components/label/tooltip-link'

import {
  type AdminAgentAuditDetail,
  type AdminAgentAuditMessage,
  type AdminAgentAuditRun,
  type AdminAgentAuditTool,
  apiAdminGetAgentConversationAudit,
} from '@/services/api/agent'

import { cn } from '@/lib/utils'

const dateFormat = 'yyyy-MM-dd HH:mm:ss'

type AuditRunEntry = { run: AdminAgentAuditRun; sequence: number }

function AuditTools({
  tools,
  unattributed = false,
}: {
  tools: AdminAgentAuditTool[]
  unattributed?: boolean
}) {
  const { t } = useTranslation()
  return (
    <div className="min-w-0 space-y-1">
      {unattributed && (
        <p className="text-muted-foreground text-xs">{t('agentAudit.unattributedTools')}</p>
      )}
      <ul className="divide-y" aria-label={t('agentAudit.tools')}>
        {tools.map((tool, index) => (
          <li key={index} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-1.5">
            <span className="text-sm">{toolDisplayName(tool.name, t)}</span>
            <Badge variant={tool.status === 'error' ? 'destructive' : 'outline'}>
              {toolStatusLabel(tool.status, t, tool.reused)}
            </Badge>
            {tool.assistanceStatus && (
              <span
                className={cn(
                  'text-muted-foreground text-xs',
                  tool.assistanceStatus === 'options-error' && 'text-destructive'
                )}
              >
                {t('agentAudit.assistance.label')} ·{' '}
                {t('agentAudit.assistance.' + tool.assistanceStatus)}
              </span>
            )}
          </li>
        ))}
      </ul>
    </div>
  )
}

function AuditMessage({
  message,
  sequence,
}: {
  message: AdminAgentAuditMessage
  sequence?: number
}) {
  const { t } = useTranslation()
  const fromUser = message.role === 'user'
  return (
    <div className={cn('flex min-w-0 flex-col gap-1.5', fromUser && 'items-end')}>
      <div className="text-muted-foreground flex flex-wrap items-center gap-2 text-xs">
        <span className="text-foreground font-medium">
          {t(fromUser ? 'agentAudit.user' : 'agentAudit.assistant')}
        </span>
        {!fromUser && (
          <span>
            {sequence === undefined
              ? t('agentAudit.unknownRun')
              : t('agentAudit.runNumber', { sequence })}
          </span>
        )}
      </div>
      <div
        className={cn(
          'min-w-0 space-y-2 text-sm leading-6 wrap-anywhere',
          fromUser && 'bg-muted max-w-[min(100%,48rem)] rounded-xl px-3.5 py-2'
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

function auditDuration(run: AdminAgentAuditRun, language: string) {
  if (run.startedAt == null || run.finishedAt == null || run.finishedAt < run.startedAt) {
    return undefined
  }
  const ms = run.finishedAt - run.startedAt
  return new Intl.NumberFormat(language, {
    style: 'unit',
    unit: ms < 1000 ? 'millisecond' : 'second',
    maximumFractionDigits: 1,
  }).format(ms < 1000 ? ms : ms / 1000)
}

function auditToolCounts(tools: AdminAgentAuditTool[]) {
  const counts = { executed: 0, reused: 0, skipped: 0, error: 0, unavailable: 0 }
  for (const tool of tools) {
    if (tool.reused) counts.reused++
    else if (['success', 'partial', 'error', 'unavailable'].includes(tool.status)) counts.executed++

    if (tool.status === 'skipped' || tool.status === 'error' || tool.status === 'unavailable') {
      counts[tool.status]++
    }
  }
  return counts
}

function AuditRun({ run, sequence, missingReply }: AuditRunEntry & { missingReply?: boolean }) {
  const { t, i18n } = useTranslation()
  const account = run.accountNickname || run.accountName
  const tools = run.tools ?? []
  const duration = auditDuration(run, i18n.resolvedLanguage ?? 'en')
  const counts = auditToolCounts(tools)
  const optionsFailed = tools.some((tool) => tool.assistanceStatus === 'options-error')
  return (
    <Collapsible className="group min-w-0">
      <CollapsibleTrigger asChild>
        <Button
          variant="ghost"
          className="h-auto w-full min-w-0 items-start justify-start gap-2 rounded-md px-2 py-2 text-left font-normal whitespace-normal"
        >
          <ChevronRightIcon className="text-muted-foreground mt-0.5 shrink-0 transition-transform group-data-[state=open]:rotate-90" />
          <span className="min-w-0 flex-1 space-y-1">
            <span className="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1">
              <span className="font-medium">
                {t(
                  run.formAssistance
                    ? 'agentAudit.formAssistanceRunNumber'
                    : 'agentAudit.runNumber',
                  {
                    sequence,
                  }
                )}
              </span>
              <Badge variant={run.status === 'failed' ? 'destructive' : 'secondary'}>
                {t('agentAudit.status.' + run.status)}
              </Badge>
              {run.superseded && <Badge variant="outline">{t('agentAudit.supersededRun')}</Badge>}
              <span className="text-muted-foreground text-xs wrap-anywhere">
                {t('agentAudit.accountSummary', { account: account || t('agentAudit.unknown') })}
              </span>
              <span className="text-muted-foreground text-xs tabular-nums">
                {t('agentAudit.durationSummary', { duration: duration ?? t('agentAudit.unknown') })}
              </span>
            </span>
            <span className="text-muted-foreground flex flex-wrap gap-x-3 gap-y-1 text-xs tabular-nums">
              <span>
                {tools.length
                  ? t('agentAudit.toolsTotal', { count: tools.length })
                  : t('agentAudit.noToolRecords')}
              </span>
              {Object.entries(counts).map(([key, count]) =>
                count ? <span key={key}>{t('agentAudit.toolCount.' + key, { count })}</span> : null
              )}
            </span>
            {(run.failureReason || missingReply || optionsFailed) && (
              <span className="text-muted-foreground flex flex-wrap gap-x-3 gap-y-1 text-xs">
                {run.failureReason && (
                  <span className="text-destructive">
                    {t('agentAudit.failure.' + run.failureReason)}
                  </span>
                )}
                {missingReply && <span>{t('agentAudit.noAssistantReply')}</span>}
                {optionsFailed && (
                  <span className="text-destructive">
                    {t('agentAudit.assistance.options-error')}
                  </span>
                )}
              </span>
            )}
          </span>
        </Button>
      </CollapsibleTrigger>
      <CollapsibleContent className="space-y-3 pr-2 pb-3 pl-8">
        <dl className="text-muted-foreground flex flex-wrap items-center gap-x-5 gap-y-1 text-xs">
          <div className="flex flex-wrap items-center gap-x-1.5">
            <dt>{t('agentAudit.startedAt')}</dt>
            <dd className="text-foreground tabular-nums">
              {run.startedAt == null ? t('agentAudit.unknown') : format(run.startedAt, dateFormat)}
            </dd>
          </div>
          <div className="flex flex-wrap items-center gap-x-1.5">
            <dt>{t('agentAudit.finishedAt')}</dt>
            <dd className="text-foreground tabular-nums">
              {run.finishedAt == null
                ? t('agentAudit.unknown')
                : format(run.finishedAt, dateFormat)}
            </dd>
          </div>
          <div className="flex min-w-0 flex-wrap items-center gap-x-1.5">
            <dt>{t('agentAudit.runId')}</dt>
            <dd className="text-foreground flex min-w-0 items-center gap-1">
              <code className="min-w-0 wrap-anywhere">{run.id}</code>
              <CopyButton className="shrink-0" content={run.id} />
            </dd>
          </div>
          {run.accountId && (
            <div className="flex min-w-0 flex-wrap items-center gap-x-1.5">
              <dt>{t('agentAudit.accountId')}</dt>
              <dd className="text-foreground tabular-nums">
                {account ? (
                  <TooltipLink
                    to="/admin/accounts/$id"
                    params={{ id: String(run.accountId) }}
                    name={run.accountId}
                    tooltip={run.accountName || account}
                    className="underline underline-offset-2"
                  />
                ) : (
                  run.accountId
                )}
              </dd>
            </div>
          )}
        </dl>
        {tools.length ? (
          <div className="border-t pt-1.5">
            <AuditTools tools={tools} />
          </div>
        ) : null}
      </CollapsibleContent>
    </Collapsible>
  )
}

const AuditTranscript = memo(function AuditTranscript({ data }: { data: AdminAgentAuditDetail }) {
  const { t } = useTranslation()
  if (!data.messages.length && !data.runs.length && !data.unattributedTools?.length) {
    return (
      <p className="text-muted-foreground py-10 text-center text-sm">
        {t('agentAudit.noMessages')}
      </p>
    )
  }

  const messageIds = new Set(data.messages.map((message) => message.id))
  const runsWithText = new Set(
    data.messages.filter((message) => message.text).map((message) => message.runId)
  )
  const runNumbers = new Map<string, number>()
  const runsByMessage = new Map<string, AuditRunEntry[]>()
  const earlierRuns: AuditRunEntry[] = []
  const unknownRuns: AuditRunEntry[] = []
  data.runs.forEach((run, index) => {
    const entry = { run, sequence: index + 1 }
    runNumbers.set(run.id, entry.sequence)
    if (run.superseded) {
      earlierRuns.push(entry)
    } else if (!messageIds.has(run.triggerMessageId)) {
      unknownRuns.push(entry)
    } else {
      const entries = runsByMessage.get(run.triggerMessageId) ?? []
      entries.push(entry)
      runsByMessage.set(run.triggerMessageId, entries)
    }
  })

  return (
    <div className="mx-auto w-full max-w-5xl min-w-0 space-y-7">
      {data.messages.length > 0 && (
        <ol className="min-w-0 space-y-6">
          {data.messages.map((message) => {
            const runs = runsByMessage.get(message.id)
            return (
              <li key={message.id} className="min-w-0 space-y-3">
                <AuditMessage message={message} sequence={runNumbers.get(message.runId ?? '')} />
                {runs && (
                  <div className="divide-y rounded-md border">
                    {runs.map((entry) => (
                      <AuditRun
                        key={entry.run.id}
                        {...entry}
                        missingReply={
                          !entry.run.formAssistance &&
                          (entry.run.status === 'failed' || entry.run.status === 'canceled') &&
                          !runsWithText.has(entry.run.id)
                        }
                      />
                    ))}
                  </div>
                )}
              </li>
            )
          })}
        </ol>
      )}
      {(
        [
          ['agentAudit.earlierRuns', earlierRuns],
          ['agentAudit.unknownRuns', unknownRuns],
        ] as const
      ).map(
        ([label, entries]) =>
          entries.length > 0 && (
            <section key={label} className="min-w-0 space-y-2">
              <h2 className="text-muted-foreground text-sm font-medium">{t(label)}</h2>
              <div className="divide-y rounded-md border">
                {entries.map((entry) => (
                  <AuditRun key={entry.run.id} {...entry} />
                ))}
              </div>
            </section>
          )
      )}
      {data.unattributedTools?.length ? (
        <AuditTools tools={data.unattributedTools} unattributed />
      ) : null}
    </div>
  )
})

export function AdminAgentConversationAudit({ conversationId }: { conversationId: string }) {
  const { t } = useTranslation()
  const { data, dataUpdatedAt, isLoading, isError, isFetching, isRefetchError, refetch } = useQuery(
    {
      queryKey: ['admin', 'agent', 'conversations', conversationId, 'audit'],
      queryFn: ({ signal }) =>
        apiAdminGetAgentConversationAudit(conversationId, signal).then((res) => res.data),
      refetchOnWindowFocus: false,
    }
  )

  return (
    <section className="space-y-5" aria-busy={isFetching}>
      <div className="flex flex-wrap items-center justify-end gap-3 border-b pb-3">
        {isRefetchError && (
          <p role="status" className="text-destructive mr-auto text-sm">
            {t('agentAudit.refreshFailed', { time: format(dataUpdatedAt, dateFormat) })}
          </p>
        )}
        <Button size="sm" variant="outline" disabled={isFetching} onClick={() => void refetch()}>
          <RefreshCwIcon className={cn(isFetching && 'motion-safe:animate-spin')} />
          {t(isError && !data ? 'agentAudit.retry' : 'agentAudit.refresh')}
        </Button>
      </div>
      {isLoading && (
        <p role="status" className="text-muted-foreground py-8 text-center text-sm">
          {t('agentAudit.loadingMessages')}
        </p>
      )}
      {isError && !data && (
        <p role="alert" className="text-destructive py-8 text-center text-sm">
          {t('agentAudit.loadFailed')}
        </p>
      )}
      {data && <AuditTranscript data={data} />}
    </section>
  )
}
