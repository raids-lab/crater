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
import { CircleEllipsisIcon, CircleXIcon, LoaderCircleIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import type { AgentResponseProgress } from '@/components/agent/agent-response-progress'

import { cn } from '@/lib/utils'

export function AgentProgressCard({ progress }: { progress: AgentResponseProgress }) {
  const { t } = useTranslation()
  if (progress.phase === 'complete') return null
  const active = ['waiting', 'processing', 'thinking', 'tools', 'responding'].includes(
    progress.phase
  )
  const Icon = active
    ? LoaderCircleIcon
    : progress.phase === 'failed' || progress.phase === 'stopped'
      ? CircleXIcon
      : CircleEllipsisIcon

  return (
    <span
      role="status"
      className={cn(
        'text-muted-foreground flex min-w-0 items-start gap-2 py-1 text-xs',
        progress.phase === 'failed' && 'text-destructive'
      )}
    >
      <Icon
        aria-hidden="true"
        className={cn('size-3.5 shrink-0', active && 'motion-safe:animate-spin')}
      />
      <span className="min-w-0 wrap-anywhere">
        {t(`craterAgent.progress.phase.${progress.phase}`)}
        {progress.detail && <span className="mt-0.5 block">{progress.detail}</span>}
      </span>
    </span>
  )
}
