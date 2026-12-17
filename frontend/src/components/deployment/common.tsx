// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { CircleHelp, Info, RefreshCw } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'

import type { Deployment, DeploymentCapabilities } from '@/services/api/deployment'

import { isAdopting, statusOf } from './model'

export function Hint({ text, children }: { text?: string; children?: ReactNode }) {
  if (!text) return children
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        {children ?? (
          <button
            className="text-muted-foreground inline-flex align-middle"
            type="button"
            aria-label={text}
          >
            <CircleHelp className="size-4" />
          </button>
        )}
      </TooltipTrigger>
      <TooltipContent className="max-w-xs">{text}</TooltipContent>
    </Tooltip>
  )
}
export function Section({
  title,
  help,
  action,
  children,
}: {
  title: string
  help?: string
  action?: ReactNode
  children: ReactNode
}) {
  return (
    <Card className="min-w-0 gap-4 py-5">
      <CardHeader>
        <CardTitle className="flex flex-wrap items-center gap-2 text-base">
          {title}
          <Hint text={help} />
          {action && <div className="ml-auto">{action}</div>}
        </CardTitle>
      </CardHeader>
      <CardContent className="min-w-0 space-y-4">{children}</CardContent>
    </Card>
  )
}
export function Notice({ children, warn = false }: { children: ReactNode; warn?: boolean }) {
  return (
    <Alert
      variant={warn ? 'destructive' : 'default'}
      className={warn ? 'border-destructive/40 bg-destructive/5' : 'border-primary/30 bg-primary/5'}
    >
      <Info />
      <AlertDescription>{children}</AlertDescription>
    </Alert>
  )
}
export function Billing({ caps }: { caps?: DeploymentCapabilities }) {
  const { t } = useTranslation()
  if (!caps?.billingActive) return null
  if (!caps.canCreate) return <Notice warn>{t('deployments.billingBlocked')}</Notice>
  return caps.billingExempt ? <Notice>{t('deployments.billingExempt')}</Notice> : null
}
export function Refresh({ busy, refresh }: { busy: boolean; refresh: () => void }) {
  const { t } = useTranslation()
  return (
    <Button type="button" variant="outline" size="sm" disabled={busy} onClick={refresh}>
      <RefreshCw className={busy ? 'animate-spin' : ''} />
      {t('deployments.refresh')}
    </Button>
  )
}
export function Status({ d }: { d: Deployment }) {
  const { t } = useTranslation()
  const status = statusOf(d)
  const colors = {
    running: 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-400',
    degraded: 'bg-destructive/10 text-destructive',
    paused: 'bg-amber-500/10 text-amber-700 dark:text-amber-400',
    stopped: 'bg-muted text-muted-foreground',
    progressing: 'bg-blue-500/10 text-blue-700 dark:text-blue-400',
  }
  return (
    <Badge variant="outline" className={colors[status]}>
      {t('deployments.' + status)}
    </Badge>
  )
}
export function Health({ d }: { d: Deployment }) {
  const { t } = useTranslation()
  return (
    <Hint text={isAdopting(d) ? t('deployments.adopting') : d.reason}>
      <span
        tabIndex={d.reason ? 0 : undefined}
        className={d.reconcileHealth === 'Ready' ? 'text-emerald-600' : 'text-destructive'}
      >
        {t(d.reconcileHealth === 'Ready' ? 'deployments.healthy' : 'deployments.degraded')}
      </span>
    </Hint>
  )
}
export function Progress({ d, detail = false }: { d: Deployment; detail?: boolean }) {
  const { t } = useTranslation()
  return (
    <div className="space-y-1 tabular-nums">
      <div>{t('deployments.readyCount', { ready: d.readyReplicas, total: d.replicas })}</div>
      {(detail || d.rolling) && (
        <div className="text-muted-foreground text-xs">
          {t('deployments.updatedCount', { updated: d.updatedReplicas, total: d.replicas })}
        </div>
      )}
    </div>
  )
}
export function Empty({
  loading = false,
  failed = false,
}: {
  loading?: boolean
  failed?: boolean
}) {
  const { t } = useTranslation()
  return (
    <p className="text-muted-foreground py-6 text-center text-sm">
      {t(failed ? 'deployments.failed' : loading ? 'deployments.loading' : 'deployments.empty')}
    </p>
  )
}
