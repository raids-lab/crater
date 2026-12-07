import {
  CheckCircle2Icon,
  CheckIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  CircleEllipsisIcon,
  CircleXIcon,
  ExternalLinkIcon,
  LoaderCircleIcon,
  type LucideIcon,
  TriangleAlertIcon,
  XIcon,
} from 'lucide-react'
import { Suspense, lazy, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'

import type { AgentFormPatch, AgentFormRuntime } from '@/components/agent/agent-context'
import {
  isAgentNavigationDestination,
  needsAgentFormOptions,
} from '@/components/agent/form-capabilities'

import type { AgentIdentity, AgentToolStatus } from '@/services/api/agent'

import { cn } from '@/lib/utils'

import { type PreparedAgentSubmission, readAgentSubmission } from './agent-form-submission'
import { toolDisplayName, toolStatusLabel } from './agent-tool-label'
import { resolveToolGroupStatus, resolveToolStatus } from './agent-tool-status'
import { formatAgentFormPatchPreview } from './form-patch-values'

export interface AgentToolPart {
  type: string
  toolCallId: string
  state: string
  input?: unknown
  output?: unknown
  errorText?: string
}

export function isAgentConfirmationTool(type: string) {
  return (
    type === 'tool-navigate_to_page' ||
    type === 'tool-navigate_to_job_detail' ||
    type === 'tool-propose_form_patch'
  )
}

export function isAgentMetricTrend(part: AgentToolPart) {
  const { type, output } = part
  if (type !== 'tool-get_job_resource_metrics' && type !== 'tool-get_node_network_metrics')
    return false
  return (
    part.state === 'output-available' &&
    isRecord(output) &&
    isRecord(output.data) &&
    isRecord(output.data.trend)
  )
}

const AgentMetricChart = lazy(() => import('./agent-metric-chart'))

export function confirmedAgentJobName(part: AgentToolPart) {
  const submission = readAgentSubmission(part.output)
  if (submission?.phase === 'submitted' && isAgentJobName(submission.jobName ?? '')) {
    return submission.jobName
  }
  if (part.type !== 'tool-navigate_to_job_detail' || part.state !== 'output-available') return
  const output = part.output
  if (!isRecord(output) || output.status !== 'accepted') return
  const jobName = stringValue(output.jobName)
  if (isAgentJobName(jobName)) return jobName
}

function acceptedReceipt(type: string) {
  if (type === 'tool-navigate_to_page' || type === 'tool-navigate_to_job_detail')
    return 'craterAgent.toolPageOpened'
  if (type === 'tool-propose_form_patch') return 'craterAgent.formApplied'
  return 'craterAgent.toolAccepted'
}

export interface AgentCloneCardActions {
  draft?: PreparedAgentSubmission & { account: string; jobType: string }
  prepare: () => Promise<void>
  submit: () => Promise<void>
  edit: () => void
  reconcile: () => Promise<void>
  view: (jobName: string) => void
  track: (jobName: string) => void
}

interface AgentToolCardProps {
  identity: AgentIdentity
  part: AgentToolPart
  runtime?: AgentFormRuntime
  busy: boolean
  navigationBlocked?: boolean
  onNavigate: (path: string) => Promise<void>
  onNavigateJob: (jobName: string) => Promise<void>
  onApply: (patches: readonly AgentFormPatch[]) => Promise<string[]>
  onReject: () => Promise<void>
  onContinue?: () => Promise<void>
  clone?: AgentCloneCardActions
}

const toolStatusTone: Record<AgentToolStatus, string> = {
  waiting: 'text-primary',
  awaitingConfirmation: 'text-primary',
  skipped: 'text-muted-foreground',
  success: 'text-emerald-700 dark:text-emerald-300',
  partial: 'text-amber-700 dark:text-amber-300',
  error: 'text-destructive',
  canceled: 'text-muted-foreground',
  superseded: 'text-muted-foreground',
  unavailable: 'text-muted-foreground',
  unknown: 'text-muted-foreground',
}

export function AgentToolCard({
  identity,
  part,
  runtime,
  busy,
  navigationBlocked = false,
  onNavigate,
  onNavigateJob,
  onApply,
  onReject,
  onContinue,
  clone,
}: AgentToolCardProps) {
  const { t } = useTranslation()
  const [working, setWorking] = useState(false)
  const [actionError, setActionError] = useState<string>()
  const input = isRecord(part.input) ? part.input : {}
  const resolved = part.state === 'output-available' || part.state === 'output-error'
  const output = isRecord(part.output) ? part.output : {}
  // A tool error has no user decision to show.
  const confirmationResult =
    part.state === 'output-available' ? (
      <ToolResult accepted={output.status === 'accepted'} type={part.type} />
    ) : null
  const toolName = part.type.replace(/^tool-/, '')
  const title = toolDisplayName(toolName, t)
  const status = resolveToolStatus(part.state, part.output, actionError)
  const awaitingConfirmation =
    part.state === 'input-available' && !working && isAgentConfirmationTool(part.type)
  const errorText = actionError || part.errorText || stringValue(output.error)

  const run = async (action: () => Promise<void>) => {
    setActionError(undefined)
    setWorking(true)
    try {
      await action()
    } catch (error) {
      const message = error instanceof Error ? error.message : t('craterAgent.toolFailed')
      setActionError(message)
      toast.error(message)
    } finally {
      setWorking(false)
    }
  }

  if (part.type === 'tool-navigate_to_page') {
    const path = typeof input.path === 'string' ? input.path : ''
    const allowed = isAgentNavigationDestination(identity, path)
    if (typeof input.cloneJobName === 'string' && clone) {
      const receipt = readAgentSubmission(output)
      const phase = receipt?.phase ?? (output.status === 'rejected' ? 'canceled' : undefined)
      const draft =
        phase === 'prepared' && clone.draft?.revision === receipt?.revision
          ? clone.draft
          : undefined
      const uncertain = phase === 'confirmed' || phase === 'submitting' || phase === 'unknown'
      const activeSubmit = working && (Boolean(draft) || uncertain)
      const terminal =
        uncertain || phase === 'submitted' || phase === 'failed' || phase === 'canceled'
      const jobName = receipt?.jobName ?? ''
      return (
        <ConfirmationToolCard
          title={t('craterAgent.clone.title')}
          status={
            working
              ? 'waiting'
              : phase === 'submitted'
                ? 'success'
                : phase === 'failed'
                  ? 'error'
                  : phase === 'canceled'
                    ? 'canceled'
                    : uncertain
                      ? 'unavailable'
                      : 'awaitingConfirmation'
          }
          pending={Boolean(draft)}
          errorText={errorText}
        >
          <p className="text-sm wrap-anywhere">
            {t('craterAgent.clone.source', { name: input.cloneJobName })}
          </p>
          <p className="text-muted-foreground text-xs">
            {t(
              `craterAgent.clone.${activeSubmit ? 'submitting' : uncertain ? 'unknown' : (phase ?? 'preparing')}`
            )}
          </p>
          {draft && <CloneJobConfiguration draft={draft} />}
          {phase === 'failed' && receipt?.errorCode && (
            <p className="text-destructive text-xs">
              {t(`craterAgent.clone.error.${receipt.errorCode}`)}
            </p>
          )}
          {phase === 'submitted' && isAgentJobName(jobName) ? (
            <>
              <p className="text-sm font-medium wrap-anywhere">{jobName}</p>
              <div className="flex flex-wrap gap-2">
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  onClick={() => clone.view(jobName)}
                >
                  {t('craterAgent.createdJob.view')}
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={busy}
                  onClick={() => clone.track(jobName)}
                >
                  {t('craterAgent.followUp.jobStatus')}
                </Button>
              </div>
            </>
          ) : uncertain ? (
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={busy || working}
              onClick={() => void run(clone.reconcile)}
            >
              {t('craterAgent.clone.reconcile')}
            </Button>
          ) : (
            !terminal && (
              <div className="flex flex-wrap items-center justify-between gap-2">
                {resolved && (
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    disabled={busy || working}
                    onClick={clone.edit}
                  >
                    {t('craterAgent.clone.edit')}
                  </Button>
                )}
                <ToolActions
                  disabled={busy || working || navigationBlocked}
                  confirmDisabled={!allowed}
                  working={working}
                  confirmIcon={draft ? CheckIcon : undefined}
                  confirmLabel={t(draft ? 'craterAgent.clone.submit' : 'craterAgent.clone.prepare')}
                  onConfirm={() => void run(draft ? clone.submit : clone.prepare)}
                  onReject={() => void run(onReject)}
                />
              </div>
            )
          )}
        </ConfirmationToolCard>
      )
    }
    const assistance =
      needsAgentFormOptions(input, path) &&
      output.status === 'accepted' &&
      !['completed', 'skipped'].includes(String(output.assistanceStatus))
    return (
      <ConfirmationToolCard
        title={title}
        status={status}
        pending={awaitingConfirmation}
        errorText={errorText}
      >
        <p className="text-sm font-medium wrap-anywhere">{stringValue(input.label) || path}</p>
        {!resolved && navigationBlocked && (
          <p className="text-muted-foreground text-xs">{t('craterAgent.navigationWaiting')}</p>
        )}
        {assistance ? (
          <>
            <p className="text-muted-foreground text-xs">
              {t(`craterAgent.formStep.${String(output.assistanceStatus || 'waiting')}`)}
            </p>
            {(!busy || output.assistanceStatus !== 'running') && (
              <ToolActions
                disabled={busy || working || navigationBlocked}
                confirmDisabled={!allowed || !onContinue || output.assistanceStatus === 'proposed'}
                working={working}
                confirmLabel={t('craterAgent.continueForm')}
                onConfirm={() => void run(() => onContinue?.() ?? Promise.resolve())}
                onReject={() => void run(onReject)}
              />
            )}
          </>
        ) : resolved ? (
          confirmationResult
        ) : (
          <ToolActions
            disabled={busy || working || !awaitingConfirmation || navigationBlocked}
            confirmDisabled={!allowed}
            working={working}
            confirmLabel={t('craterAgent.openPage')}
            onConfirm={() => void run(() => onNavigate(path))}
            onReject={() => void run(onReject)}
          />
        )}
      </ConfirmationToolCard>
    )
  }

  if (part.type === 'tool-navigate_to_job_detail') {
    const jobName = stringValue(input.jobName)
    return (
      <ConfirmationToolCard
        title={title}
        status={status}
        pending={awaitingConfirmation}
        errorText={errorText}
      >
        <p className="text-sm font-medium wrap-anywhere">{stringValue(input.label) || jobName}</p>
        {!resolved && navigationBlocked && (
          <p className="text-muted-foreground text-xs">{t('craterAgent.navigationWaiting')}</p>
        )}
        {resolved ? (
          confirmationResult
        ) : (
          <ToolActions
            disabled={busy || working || !awaitingConfirmation || navigationBlocked}
            confirmDisabled={!isAgentJobName(jobName)}
            working={working}
            confirmLabel={t('craterAgent.openJobDetail')}
            onConfirm={() => void run(() => onNavigateJob(jobName))}
            onReject={() => void run(onReject)}
          />
        )}
      </ConfirmationToolCard>
    )
  }

  if (part.type === 'tool-propose_form_patch') {
    const capabilityID = stringValue(input.capabilityId)
    const schemaVersion = numberValue(input.schemaVersion)
    const patches = parsePatches(input.patches)
    const compatible =
      runtime?.instanceId === input.instanceId &&
      runtime?.capability.id === capabilityID &&
      runtime.capability.schemaVersion === schemaVersion &&
      patches.length > 0
    return (
      <ConfirmationToolCard
        title={title}
        status={status}
        pending={awaitingConfirmation}
        errorText={errorText}
      >
        {stringValue(input.summary) && (
          <p className="text-muted-foreground text-xs wrap-anywhere">
            {stringValue(input.summary)}
          </p>
        )}
        <div className="divide-y overflow-hidden rounded-md border">
          {patches.map((patch) => (
            <div key={patch.path} className="space-y-1 px-3 py-2 text-sm">
              <p className="font-medium wrap-anywhere">
                {runtime?.fields.find((field) => field.path === patch.path)?.label ?? patch.path}
              </p>
              <pre className="bg-muted/60 max-h-48 overflow-auto rounded-md px-2.5 py-1.5 text-xs wrap-anywhere whitespace-pre-wrap">
                <code>{formatAgentFormPatchPreview(patch.value)}</code>
              </pre>
              <p className="text-muted-foreground text-xs wrap-anywhere">{patch.reason}</p>
            </div>
          ))}
        </div>
        {!compatible && !resolved && (
          <div className="space-y-2">
            <p className="text-destructive text-xs">{t('craterAgent.formChanged')}</p>
            {typeof input.sourceToolCallId === 'string' && onContinue && (
              <Button
                size="sm"
                variant="outline"
                disabled={busy || working}
                onClick={() => void run(onContinue)}
              >
                {t('craterAgent.regenerateForm')}
              </Button>
            )}
          </div>
        )}
        {!resolved &&
          runtime?.preview?.(patches).map((notice) => (
            <p key={notice} className="text-muted-foreground text-xs wrap-anywhere">
              {notice}
            </p>
          ))}
        {resolved ? (
          confirmationResult
        ) : (
          <ToolActions
            disabled={busy || working || !awaitingConfirmation}
            confirmDisabled={!compatible}
            working={working}
            confirmIcon={CheckIcon}
            confirmLabel={t('craterAgent.applyForm')}
            onConfirm={() =>
              void run(async () => {
                await onApply(patches)
              })
            }
            onReject={() => void run(onReject)}
          />
        )}
      </ConfirmationToolCard>
    )
  }

  return (
    <ToolFrame
      toolName={toolName}
      title={title}
      status={status}
      input={part.input}
      output={part.output}
      errorText={errorText}
      trend={isAgentMetricTrend(part)}
    />
  )
}

function recordedToolStatus(part: AgentToolPart, interrupted: boolean): AgentToolStatus {
  if (interrupted && part.state !== 'output-available' && part.state !== 'output-error') {
    return 'canceled'
  }
  return resolveToolStatus(part.state, part.output)
}

export function AgentRecordedToolCard({
  part,
  interrupted = false,
}: {
  part: AgentToolPart
  interrupted?: boolean
}) {
  const { t } = useTranslation()
  const toolName = part.type.slice('tool-'.length)
  const output = isRecord(part.output) ? part.output : {}
  const pending =
    !interrupted && part.state === 'input-available' && isAgentConfirmationTool(part.type)
  return (
    <ToolFrame
      toolName={toolName}
      title={toolDisplayName(toolName, t)}
      status={recordedToolStatus(part, interrupted)}
      statusLabel={pending ? t('craterAgent.toolStatus.awaitingConfirmation') : undefined}
      input={part.input}
      output={part.output}
      errorText={part.errorText || stringValue(output.error)}
      trend={isAgentMetricTrend(part)}
    >
      {isAgentConfirmationTool(part.type) && part.state === 'output-available' && (
        <ToolResult accepted={output.status === 'accepted'} type={part.type} />
      )}
    </ToolFrame>
  )
}

export function AgentToolGroup({
  parts,
  interrupted = false,
  children,
}: {
  parts: readonly AgentToolPart[]
  interrupted?: boolean
  children: React.ReactNode
}) {
  const { t } = useTranslation()
  const status = resolveToolGroupStatus(parts.map((part) => recordedToolStatus(part, interrupted)))

  return (
    <ToolFrame title={t('craterAgent.toolGroup', { count: parts.length })} status={status}>
      <div className="space-y-1.5">{children}</div>
    </ToolFrame>
  )
}

function ConfirmationToolCard({
  title,
  status,
  pending,
  errorText,
  children,
}: {
  title: string
  status: AgentToolStatus
  pending: boolean
  errorText?: string
  children: React.ReactNode
}) {
  const { t } = useTranslation()
  const statusLabel = pending
    ? t('craterAgent.toolStatus.awaitingConfirmation')
    : toolStatusLabel(status, t)

  return (
    <div className="bg-muted/25 max-w-full min-w-0 rounded-lg border p-3">
      <div className="flex min-w-0 items-center gap-2 text-xs font-medium">
        {pending ? (
          <CircleEllipsisIcon className="text-primary size-4 shrink-0" />
        ) : (
          <ToolStatusIcon status={status} />
        )}
        <span className="min-w-0 flex-1 truncate">{title}</span>
        <span className={cn('shrink-0', toolStatusTone[status])}>{statusLabel}</span>
      </div>
      <div className="text-foreground mt-2.5 space-y-2.5">{children}</div>
      {errorText && <p className="text-destructive mt-2 text-xs wrap-anywhere">{errorText}</p>}
    </div>
  )
}

function ToolFrame({
  toolName,
  title,
  status,
  statusLabel,
  input,
  output,
  errorText,
  trend = false,
  children,
}: {
  toolName?: string
  title: string
  status: AgentToolStatus
  statusLabel?: string
  input?: unknown
  output?: unknown
  errorText?: string
  trend?: boolean
  children?: React.ReactNode
}) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const reused = isRecord(output) && output.executionStatus === 'reused'
  const label = statusLabel ?? toolStatusLabel(status, t, reused)

  const card = (
    <Collapsible
      open={open}
      onOpenChange={setOpen}
      className="bg-muted/25 max-w-full min-w-0 overflow-hidden rounded-lg border"
    >
      <CollapsibleTrigger asChild>
        <Button
          type="button"
          variant="ghost"
          className="h-auto min-h-8 w-full min-w-0 justify-start gap-2 rounded-none px-2.5 py-1.5 text-left text-xs font-medium focus-visible:ring-inset"
          aria-label={`${title} · ${label}`}
          title={open ? t('craterAgent.toolCollapse') : t('craterAgent.toolExpand')}
        >
          <ToolStatusIcon status={status} />
          <span className="min-w-0 flex-1 truncate">{title}</span>
          <span className={cn('shrink-0', toolStatusTone[status])}>{label}</span>
          {open ? (
            <ChevronDownIcon className="size-3.5 shrink-0" />
          ) : (
            <ChevronRightIcon className="size-3.5 shrink-0" />
          )}
        </Button>
      </CollapsibleTrigger>
      <CollapsibleContent>
        <div className="bg-background text-foreground space-y-2.5 border-t p-2.5">
          {toolName && <ToolDetail label={t('craterAgent.toolCommand')} value={toolName} />}
          {input !== undefined && (
            <ToolDetail label={t('craterAgent.toolInput')} value={displayValue(input, true)} />
          )}
          {toolName && status === 'waiting' && (
            <p className="text-muted-foreground text-xs">{t('craterAgent.toolRunning')}</p>
          )}
          {output !== undefined && (
            <ToolDetail label={t('craterAgent.toolOutput')} value={displayValue(output, true)} />
          )}
          {errorText && <ToolDetail label={t('craterAgent.toolError')} value={errorText} error />}
          {children}
        </div>
      </CollapsibleContent>
    </Collapsible>
  )

  if (!trend) return card

  return (
    <div className="min-w-0 space-y-1.5">
      <Suspense>
        <AgentMetricChart output={output} />
      </Suspense>
      {card}
    </div>
  )
}

function ToolStatusIcon({ status }: { status: AgentToolStatus }) {
  const Icon =
    status === 'waiting'
      ? LoaderCircleIcon
      : status === 'success'
        ? CheckCircle2Icon
        : status === 'partial'
          ? TriangleAlertIcon
          : status === 'error' || status === 'canceled'
            ? CircleXIcon
            : CircleEllipsisIcon
  return (
    <Icon
      aria-hidden="true"
      className={cn(
        'size-3.5 shrink-0',
        toolStatusTone[status],
        status === 'waiting' && 'motion-safe:animate-spin'
      )}
    />
  )
}

function ToolDetail({
  label,
  value,
  error = false,
}: {
  label: string
  value: string
  error?: boolean
}) {
  return (
    <div className="min-w-0 space-y-1">
      <p className="text-muted-foreground text-xs font-medium">{label}</p>
      <pre
        className={cn(
          'max-h-64 max-w-full overflow-auto rounded-md p-2 font-mono text-xs leading-5 break-all whitespace-pre-wrap',
          error ? 'bg-red-50 text-red-800 dark:bg-red-950/30 dark:text-red-200' : 'bg-muted/70'
        )}
      >
        {value}
      </pre>
    </div>
  )
}

function ToolActions({
  disabled,
  confirmDisabled,
  working,
  confirmIcon: ConfirmIcon = ExternalLinkIcon,
  confirmLabel,
  onConfirm,
  onReject,
}: {
  disabled: boolean
  confirmDisabled: boolean
  working: boolean
  confirmIcon?: LucideIcon
  confirmLabel: string
  onConfirm: () => void
  onReject: () => void
}) {
  const { t } = useTranslation()
  return (
    <div className="flex flex-wrap justify-end gap-2">
      <Button type="button" size="sm" variant="ghost" disabled={disabled} onClick={onReject}>
        <XIcon />
        {t('craterAgent.reject')}
      </Button>
      <Button type="button" size="sm" disabled={disabled || confirmDisabled} onClick={onConfirm}>
        {working ? <LoaderCircleIcon className="motion-safe:animate-spin" /> : <ConfirmIcon />}
        {confirmLabel}
      </Button>
    </div>
  )
}

function ToolResult({ accepted, type }: { accepted: boolean; type: string }) {
  const { t } = useTranslation()
  return (
    <p className="text-muted-foreground flex items-center gap-1.5 text-xs">
      {accepted ? <CheckIcon className="text-success size-4" /> : <XIcon className="size-4" />}
      {accepted ? t(acceptedReceipt(type)) : t('craterAgent.toolRejected')}
    </p>
  )
}

function CloneJobConfiguration({
  draft,
}: {
  draft: PreparedAgentSubmission & { account: string; jobType: string }
}) {
  const { t } = useTranslation()
  return (
    <div className="bg-muted/40 space-y-2 rounded-md border p-2.5 text-xs wrap-anywhere">
      <p className="text-foreground text-sm font-medium">{draft.summary.name}</p>
      <p className="text-muted-foreground">
        {draft.jobType} · {t('craterAgent.clone.account', { account: draft.account })}
      </p>
      <ul className="divide-y">
        {draft.summary.tasks.map((task, index) => (
          <li key={index} className="space-y-1 py-1.5">
            <p className="font-medium">
              {t('craterAgent.clone.task', { name: task.name, count: task.replicas })}
            </p>
            <p>{task.image}</p>
            <p>
              {task.cpu} CPU · {task.memory} GiB · GPU {task.gpu.count}
              {task.gpu.count > 0 && task.gpu.model ? ` (${task.gpu.model})` : ''}
              {task.vgpu?.map(({ label, value }) => ` · ${value} ${label}`)}
            </p>
            {task.hasCommand && (
              <p className="text-muted-foreground">
                {t('craterAgent.clone.commandConfigured')}
                {task.shell ? ` · ${task.shell}` : ''}
              </p>
            )}
          </li>
        ))}
      </ul>
      {draft.summary.mounts.length > 0 && (
        <p className="text-muted-foreground">
          {t('craterAgent.clone.mounts', { mounts: draft.summary.mounts.join(', ') })}
        </p>
      )}
    </div>
  )
}

export function parsePatches(value: unknown): AgentFormPatch[] {
  if (!Array.isArray(value)) return []
  return value.flatMap((candidate) => {
    if (!isRecord(candidate) || typeof candidate.path !== 'string') return []
    return [
      {
        path: candidate.path,
        value: candidate.value,
        reason: stringValue(candidate.reason),
      },
    ]
  })
}

function displayValue(value: unknown, pretty = false) {
  if (typeof value === 'string') return value
  if (value === undefined) return ''
  try {
    return JSON.stringify(value, null, pretty ? 2 : undefined)
  } catch {
    return String(value)
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function stringValue(value: unknown) {
  return typeof value === 'string' ? value : ''
}

function numberValue(value: unknown) {
  return typeof value === 'number' ? value : 0
}

function isAgentJobName(value: string) {
  return value.length <= 253 && /^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$/.test(value)
}
