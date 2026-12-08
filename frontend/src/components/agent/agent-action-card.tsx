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
import {
  CheckCircle2Icon,
  CircleEllipsisIcon,
  CircleXIcon,
  ExternalLinkIcon,
  LoaderCircleIcon,
  type LucideIcon,
  TriangleAlertIcon,
  XIcon,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import type { AgentToolStatus } from '@/services/api/agent'

import { cn } from '@/lib/utils'

import { toolStatusLabel } from './agent-tool-label'

export const toolStatusTone: Record<AgentToolStatus, string> = {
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

export function ConfirmationToolCard({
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

export function ToolStatusIcon({ status }: { status: AgentToolStatus }) {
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

export function ToolActions({
  disabled,
  confirmDisabled,
  working,
  confirmIcon: ConfirmIcon = ExternalLinkIcon,
  confirmLabel,
  onConfirm,
  onReject,
  rejectLabel,
}: {
  disabled: boolean
  confirmDisabled: boolean
  working: boolean
  confirmIcon?: LucideIcon
  confirmLabel: string
  onConfirm: () => void
  onReject: () => void
  rejectLabel?: string
}) {
  const { t } = useTranslation()
  return (
    <div className="flex flex-wrap justify-end gap-2">
      <Button type="button" size="sm" variant="ghost" disabled={disabled} onClick={onReject}>
        <XIcon />
        {rejectLabel ?? t('craterAgent.reject')}
      </Button>
      <Button type="button" size="sm" disabled={disabled || confirmDisabled} onClick={onConfirm}>
        {working ? <LoaderCircleIcon className="motion-safe:animate-spin" /> : <ConfirmIcon />}
        {confirmLabel}
      </Button>
    </div>
  )
}
