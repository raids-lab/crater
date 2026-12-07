import { useQuery } from '@tanstack/react-query'
import { format } from 'date-fns'
import {
  ArrowLeftIcon,
  BotIcon,
  ChevronRightIcon,
  RefreshCwIcon,
  UserRoundIcon,
} from 'lucide-react'
import { Fragment, type ReactNode, memo } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader } from '@/components/ui/card'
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
  type AdminAgentConversation,
  apiAdminGetAgentConversationAudit,
} from '@/services/api/agent'

import { cn } from '@/lib/utils'

import { type AuditRunEntry, buildAgentAuditTimeline } from './agent-audit-timeline'

const dateFormat = 'yyyy-MM-dd HH:mm:ss'
const sectionPadding = 'px-4 py-3.5 sm:px-6'
const submissionNotes = [
  ['preparedAt', 'agentAudit.clonePrepared'],
  ['confirmedAt', 'agentAudit.cloneConfirmed'],
  ['submittedAt', 'agentAudit.cloneSubmitted'],
] as const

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
            {tool.cloneSourceJobName && (
              <span className="text-muted-foreground text-xs wrap-anywhere">
                {t('craterAgent.clone.source', { name: tool.cloneSourceJobName })}
              </span>
            )}
            {tool.submissionStatus && (
              <span className="text-muted-foreground text-xs wrap-anywhere">
                {t('craterAgent.clone.' + tool.submissionStatus)}
                {tool.submittedJobName && (
                  <>
                    {' '}
                    · <code>{tool.submittedJobName}</code>
                  </>
                )}
                {tool.submissionErrorCode && (
                  <> · {t('craterAgent.clone.error.' + tool.submissionErrorCode)}</>
                )}
              </span>
            )}
            {tool.preparedAt && (
              <ul className="text-muted-foreground flex w-full flex-wrap gap-x-4 gap-y-1 text-xs tabular-nums">
                {submissionNotes.map(([field, label]) => {
                  const timestamp = tool[field]
                  return timestamp ? (
                    <li key={field}>
                      {t(label)} ·{' '}
                      <time
                        dateTime={new Date(timestamp).toISOString()}
                        title={format(timestamp, dateFormat)}
                      >
                        {format(timestamp, 'HH:mm:ss')}
                      </time>
                    </li>
                  ) : null
                })}
              </ul>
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
  const text = message.text || message.actionSummary
  return (
    <section className={cn('min-w-0 space-y-2', sectionPadding, fromUser && 'bg-muted/20')}>
      <div className="text-muted-foreground flex flex-wrap items-center gap-x-2 gap-y-1 text-xs">
        <h3 className="text-foreground flex items-center gap-2 text-sm font-medium">
          {fromUser ? (
            <UserRoundIcon aria-hidden className="size-4" />
          ) : (
            <BotIcon aria-hidden className="size-4" />
          )}
          {t(fromUser ? 'agentAudit.userMessage' : 'agentAudit.assistantReply')}
        </h3>
        {!fromUser && (
          <span>
            {sequence === undefined
              ? t('agentAudit.unknownRun')
              : t('agentAudit.runNumber', { sequence })}
          </span>
        )}
      </div>
      <div className="min-w-0 space-y-2 text-sm leading-6 wrap-anywhere">
        {text ? (
          fromUser ? (
            <p className="whitespace-pre-wrap">{text}</p>
          ) : (
            <MarkdownRenderer className="min-w-0 [&_table]:min-w-full [&_table:has(thead_th:nth-child(4))]:min-w-[32rem] [&_th]:whitespace-nowrap">
              {text}
            </MarkdownRenderer>
          )
        ) : (
          <p className="text-muted-foreground">{t('agentAudit.structuredMessage')}</p>
        )}
        {message.tools?.length ? <AuditTools tools={message.tools} unattributed /> : null}
      </div>
    </section>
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

function AuditRun({ run, sequence, missingReply }: AuditRunEntry) {
  const { t, i18n } = useTranslation()
  const account = run.accountNickname || run.accountName
  const tools = run.tools ?? []
  const duration = auditDuration(run, i18n.resolvedLanguage ?? 'en')
  const counts = auditToolCounts(tools)
  const optionsFailed = tools.some((tool) => tool.assistanceStatus === 'options-error')
  return (
    <Collapsible className="group bg-background min-w-0 rounded-lg border">
      <CollapsibleTrigger asChild>
        <Button
          variant="ghost"
          className="h-auto w-full min-w-0 items-start justify-between gap-3 rounded-lg p-3 text-start font-normal whitespace-normal group-data-[state=open]:rounded-b-none"
        >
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
              <Badge
                variant={run.status === 'failed' ? 'destructive' : 'secondary'}
                className={run.status === 'completed' ? 'text-success' : undefined}
              >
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
              <span className="text-foreground font-medium">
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
          <ChevronRightIcon
            aria-hidden
            className="text-muted-foreground mt-0.5 shrink-0 transition-transform group-data-[state=open]:rotate-90"
          />
        </Button>
      </CollapsibleTrigger>
      <CollapsibleContent className="min-w-0 space-y-3 border-t p-3">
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

function AuditExecutions({ label, entries }: { label: string; entries: AuditRunEntry[] }) {
  return (
    <section className={cn('bg-muted/15 min-w-0 space-y-2', sectionPadding)}>
      <h3 className="text-sm font-medium">{label}</h3>
      <div className="space-y-2">
        {entries.map((entry) => (
          <AuditRun key={entry.run.id} {...entry} />
        ))}
      </div>
    </section>
  )
}

const AuditTranscript = memo(function AuditTranscript({ data }: { data: AdminAgentAuditDetail }) {
  const { t } = useTranslation()
  if (!data.messages.length && !data.runs.length && !data.unattributedTools?.length) {
    return (
      <Card className="text-muted-foreground px-4 py-8 text-center text-sm shadow-xs">
        <p>{t('agentAudit.noMessages')}</p>
      </Card>
    )
  }

  const { turns, earlierRuns, unmatchedRuns } = buildAgentAuditTimeline(data)

  return (
    <div className="min-w-0 space-y-4">
      {turns.length > 0 && (
        <ol className="min-w-0 space-y-4">
          {turns.map(({ sequence, entries }) => (
            <li key={entries[0].message.id} className="min-w-0">
              <Card className="min-w-0 gap-0 overflow-hidden p-0 shadow-xs">
                <CardHeader className="bg-muted/45 px-4 py-2.5 sm:px-6">
                  <h2 className="text-sm font-semibold tabular-nums">
                    {sequence === undefined
                      ? t('agentAudit.unpairedMessages')
                      : t('agentAudit.turnNumber', { sequence })}
                  </h2>
                </CardHeader>
                <CardContent className="min-w-0 divide-y border-t p-0">
                  {entries.map(({ message, runSequence, executions }) => (
                    <Fragment key={message.id}>
                      <AuditMessage message={message} sequence={runSequence} />
                      {executions.length > 0 && (
                        <AuditExecutions label={t('agentAudit.executions')} entries={executions} />
                      )}
                    </Fragment>
                  ))}
                </CardContent>
              </Card>
            </li>
          ))}
        </ol>
      )}
      {(
        [
          ['agentAudit.earlierRuns', earlierRuns],
          ['agentAudit.unknownRuns', unmatchedRuns],
        ] as const
      ).map(
        ([label, entries]) =>
          entries.length > 0 && (
            <Card key={label} className="min-w-0 gap-0 overflow-hidden p-0 shadow-xs">
              <AuditExecutions label={t(label)} entries={entries} />
            </Card>
          )
      )}
      {data.unattributedTools?.length ? (
        <Card className={cn('min-w-0 gap-0 shadow-xs', sectionPadding)}>
          <AuditTools tools={data.unattributedTools} unattributed />
        </Card>
      ) : null}
    </div>
  )
})

export function AdminAgentConversationAudit({
  conversation,
  heading,
  onBack,
}: {
  conversation: AdminAgentConversation
  heading: ReactNode
  onBack: () => void
}) {
  const { t } = useTranslation()
  const { id: conversationId, createdAt, messageCount } = conversation
  const { data, dataUpdatedAt, isLoading, isError, isFetching, isRefetchError, refetch } = useQuery(
    {
      queryKey: ['admin', 'agent', 'conversations', conversationId, 'audit'],
      queryFn: ({ signal }) =>
        apiAdminGetAgentConversationAudit(conversationId, signal).then((res) => res.data),
      refetchOnWindowFocus: false,
    }
  )
  const refreshLabel = t(isError && !data ? 'agentAudit.retry' : 'agentAudit.refresh')

  return (
    <section className="mx-auto w-full max-w-4xl min-w-0 space-y-4" aria-busy={isFetching}>
      <Button
        type="button"
        variant="ghost"
        size="sm"
        className="text-muted-foreground -ml-2 h-7 gap-1.5 px-2"
        onClick={onBack}
      >
        <ArrowLeftIcon aria-hidden className="size-3.5" />
        {t('agentAudit.backToConversationList')}
      </Button>
      <Card className="min-w-0 gap-0 p-0 shadow-xs">
        <CardHeader className={sectionPadding}>
          <div className="flex min-w-0 items-start justify-between gap-3">
            <div className="min-w-0 flex-1">{heading}</div>
            <Button
              size="sm"
              variant="outline"
              aria-label={refreshLabel}
              title={refreshLabel}
              disabled={isFetching}
              onClick={() => void refetch()}
            >
              <RefreshCwIcon className={cn(isFetching && 'motion-safe:animate-spin')} />
              <span className="hidden sm:inline">{refreshLabel}</span>
            </Button>
          </div>
        </CardHeader>
        <CardContent className={cn('min-w-0 space-y-3 border-t', sectionPadding)}>
          <dl className="grid min-w-0 grid-cols-2 gap-x-6 gap-y-3 text-sm sm:grid-cols-[max-content_max-content_minmax(0,1fr)]">
            <div className="min-w-0 space-y-1">
              <dt className="text-muted-foreground text-xs">{t('agentAudit.createdAt')}</dt>
              <dd className="tabular-nums">
                <time dateTime={new Date(createdAt).toISOString()}>
                  {format(createdAt, dateFormat)}
                </time>
              </dd>
            </div>
            <div className="space-y-1">
              <dt className="text-muted-foreground text-xs">{t('agentAudit.messageCount')}</dt>
              <dd className="tabular-nums">{data?.messages.length ?? messageCount}</dd>
            </div>
            <div className="col-span-2 min-w-0 space-y-0.5 sm:col-span-1">
              <dt className="text-muted-foreground text-xs">{t('agentAudit.conversationID')}</dt>
              <dd className="flex min-w-0 items-center gap-1.5 text-xs">
                <code className="min-w-0 wrap-anywhere">{conversationId}</code>
                <CopyButton className="shrink-0" content={conversationId} />
              </dd>
            </div>
          </dl>
          {isRefetchError && (
            <p role="status" className="text-destructive text-sm">
              {t('agentAudit.refreshFailed', { time: format(dataUpdatedAt, dateFormat) })}
            </p>
          )}
        </CardContent>
      </Card>
      {!data && (isLoading || isError) && (
        <Card className="px-4 py-8 text-center text-sm shadow-xs">
          {isLoading ? (
            <p role="status" className="text-muted-foreground">
              {t('agentAudit.loadingMessages')}
            </p>
          ) : (
            <p role="alert" className="text-destructive">
              {t('agentAudit.loadFailed')}
            </p>
          )}
        </Card>
      )}
      {data && <AuditTranscript data={data} />}
    </section>
  )
}
