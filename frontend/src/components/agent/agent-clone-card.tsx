/**
 * Copyright 2026 The Crater Project Team, RAIDS-Lab
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
import { CheckIcon } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import ResourceBadges from '@/components/badge/resource-badges'

import type { AgentToolStatus } from '@/services/api/agent'

import { ConfirmationToolCard, ToolActions } from './agent-action-card'
import { agentSubmissionState, readAgentSubmission } from './agent-tool-status'
import type { AgentCloneCardActions } from './use-agent-job-clone'

export function AgentCloneCard({
  source,
  output,
  actions,
  status,
  blocked,
  busy,
  working,
  errorText,
  run,
  cancel,
}: {
  source: string
  output: unknown
  actions: AgentCloneCardActions
  status: AgentToolStatus
  blocked: boolean
  busy: boolean
  working: boolean
  errorText?: string
  run: (action: () => Promise<void>) => Promise<void>
  cancel: () => Promise<void>
}) {
  const { t } = useTranslation()
  const receipt = readAgentSubmission(output)
  const phase = receipt?.phase
  const lifecycle = agentSubmissionState(phase)
  const [trackingEnded, setTrackingEnded] = useState(false)
  const { readiness } = actions
  const draft =
    phase === 'prepared' && actions.draft?.revision === receipt?.revision
      ? actions.draft
      : undefined
  const canPrepare = status !== 'canceled' && (!lifecycle || lifecycle.needsDecision)
  const reconcile = lifecycle?.canReconcile
  const jobName = phase === 'submitted' ? receipt?.jobName : undefined
  const disabled = busy || working
  const note =
    working && draft
      ? 'submitting'
      : status === 'canceled' && !phase
        ? 'canceled'
        : phase === 'prepared' && !draft
          ? 'stale'
          : (phase ?? (readiness === 'waiting-edit' ? 'waitingEdit' : 'preparing'))
  const reviewLabel = draft
    ? 'submit'
    : readiness === 'load-error'
      ? 'retryLoad'
      : phase === 'confirmed'
        ? 'reprepare'
        : 'prepare'
  return (
    <ConfirmationToolCard
      title={t('craterAgent.clone.title')}
      status={working ? 'waiting' : draft ? 'awaitingConfirmation' : status}
      pending={Boolean(draft && !working)}
      errorText={errorText}
    >
      <p className="text-sm wrap-anywhere">{t('craterAgent.clone.source', { name: source })}</p>
      <p className="text-muted-foreground text-xs">{t(`craterAgent.clone.${note}`)}</p>
      {draft && <CloneJobConfiguration draft={draft} />}
      {phase === 'failed' && receipt?.errorCode && (
        <p className="text-destructive text-xs">
          {t(`craterAgent.clone.error.${receipt.errorCode}`, {
            defaultValue: t('craterAgent.clone.error.request_failed'),
          })}
        </p>
      )}
      {jobName ? (
        <>
          <p className="text-sm font-medium wrap-anywhere">{jobName}</p>
          <div className="flex flex-wrap gap-2">
            <Button type="button" size="sm" variant="outline" onClick={() => actions.view(jobName)}>
              {t('craterAgent.createdJob.view')}
            </Button>
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={disabled || blocked}
              onClick={() => actions.track(jobName)}
            >
              {t('craterAgent.followUp.jobStatus')}
            </Button>
          </div>
        </>
      ) : reconcile ? (
        <>
          {receipt?.jobName && (
            <p className="text-xs wrap-anywhere">
              {t('craterAgent.clone.reservedJob', { jobName: receipt.jobName })}
            </p>
          )}
          <div className="flex flex-wrap gap-2">
            {trackingEnded ? (
              <Button
                type="button"
                size="sm"
                variant="ghost"
                onClick={() => setTrackingEnded(false)}
              >
                {t('craterAgent.clone.resumeTracking')}
              </Button>
            ) : (
              <>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={disabled}
                  onClick={() => void run(actions.reconcile)}
                >
                  {t('craterAgent.clone.reconcile')}
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  disabled={working}
                  onClick={() => setTrackingEnded(true)}
                >
                  {t('craterAgent.clone.endTracking')}
                </Button>
              </>
            )}
          </div>
        </>
      ) : (
        canPrepare && (
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap gap-2">
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={disabled || blocked}
                onClick={() => void run(actions.edit)}
              >
                {t('craterAgent.clone.edit')}
              </Button>
              {!draft && readiness === 'waiting-edit' && (
                <>
                  {phase !== 'confirmed' && (
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      disabled={disabled || blocked}
                      onClick={() => void run(actions.retryEdits)}
                    >
                      {t('craterAgent.regenerateForm')}
                    </Button>
                  )}
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    disabled={disabled || blocked}
                    onClick={() => void run(() => actions.prepare(true))}
                  >
                    {t('craterAgent.clone.keepCurrent')}
                  </Button>
                </>
              )}
            </div>
            <ToolActions
              disabled={disabled}
              confirmDisabled={
                blocked || (!draft && (readiness === 'loading' || readiness === 'waiting-edit'))
              }
              working={working}
              confirmIcon={draft ? CheckIcon : undefined}
              confirmLabel={t(`craterAgent.clone.${reviewLabel}`)}
              rejectLabel={t('craterAgent.clone.cancel')}
              onConfirm={() => void run(draft ? actions.submit : () => actions.prepare())}
              onReject={() => void run(cancel)}
            />
          </div>
        )
      )}
    </ConfirmationToolCard>
  )
}

function CloneJobConfiguration({ draft }: { draft: NonNullable<AgentCloneCardActions['draft']> }) {
  const { t } = useTranslation()
  const { summary } = draft
  const fieldLabel = (field: string) => t(`craterAgent.clone.field.${field}`)
  const labelChanges = (fields: string[]) => fields.map(fieldLabel).join(' · ')
  return (
    <div className="bg-muted/40 space-y-2 rounded-md border p-2.5 text-xs wrap-anywhere">
      <p className="text-foreground text-sm font-medium">{summary.name}</p>
      <p className="text-muted-foreground">
        {draft.jobType} · {t('craterAgent.clone.account', { account: draft.account })}
      </p>
      <div
        className="flex flex-wrap items-center gap-1.5"
        aria-label={t('craterAgent.clone.totals')}
      >
        <span className="mr-1 font-medium">{t('craterAgent.clone.totals')}</span>
        <ResourceBadges resources={summary.totals} showFullNames className="flex-row" />
      </div>
      <ul className="divide-y">
        {summary.tasks.map((task) => (
          <li key={task.name} className="space-y-1 py-1.5">
            <p className="font-medium">
              {t('craterAgent.clone.task', { name: task.name, count: task.replicas })}
            </p>
            <p>{task.image}</p>
            <ResourceBadges resources={task.resources} showFullNames className="flex-row" />
            {task.workingDir && (
              <p>
                {fieldLabel('workingDir')} · {task.workingDir}
              </p>
            )}
            <p className="text-muted-foreground">
              {task.changes.length
                ? t('craterAgent.clone.changes', { fields: labelChanges(task.changes) })
                : t('craterAgent.clone.inherited')}
            </p>
            {!task.changes.includes('command') && (
              <p className="text-muted-foreground">{t('craterAgent.clone.commandInherited')}</p>
            )}
          </li>
        ))}
      </ul>
      {summary.mounts.length > 0 && (
        <p>
          {fieldLabel('mounts')} · {summary.mounts.join(', ')}
        </p>
      )}
      {summary.selectors.length > 0 && (
        <p>
          {fieldLabel('selectors')} · {summary.selectors.join(', ')}
        </p>
      )}
      <p className="text-muted-foreground">
        {summary.changes.length
          ? t('craterAgent.clone.changes', { fields: labelChanges(summary.changes) })
          : t('craterAgent.clone.inherited')}
      </p>
      {!summary.changes.includes('environment') && (
        <p className="text-muted-foreground">{t('craterAgent.clone.environmentInherited')}</p>
      )}
    </div>
  )
}
