import { t } from 'i18next'

import { KthenaService } from '@/services/api/inference'

import { PhaseBadge, PhaseBadgeData } from './phase-badge'

const phaseStates = {
  Suspended: 'suspended',
  Stopping: 'stopping',
  Deleting: 'deleting',
  Prequeue: 'queued',
  Pending: 'scheduling',
  Progressing: 'deploying',
  Ready: 'running',
  Active: 'running',
  Degraded: 'degraded',
  Failed: 'failed',
  Invalid: 'failed',
} as const

type KthenaDisplayState = (typeof phaseStates)[keyof typeof phaseStates]
const neutral = 'bg-highlight-slate/20 text-highlight-slate'
const blue = 'bg-highlight-blue/20 text-highlight-blue'
const colors: Record<KthenaDisplayState, string> = {
  queued: neutral,
  suspended: neutral,
  stopping: neutral,
  deleting: neutral,
  scheduling: 'bg-highlight-purple/20 text-highlight-purple',
  deploying: blue,
  running: blue,
  degraded: 'bg-highlight-orange/20 text-highlight-orange',
  failed: 'bg-highlight-red/20 text-highlight-red',
}

const lifecycleCopy = {
  suspended: ['kthena.stop.stopped', 'kthena.stop.resourcesReleased'],
  stopping: ['kthena.stop.stopping', 'kthena.stop.resourcesReleasing'],
  deleting: ['kthena.singleNode.deleting', 'kthena.singleNode.deleting'],
}

export const getKthenaDisplayState = ({
  phase,
}: Pick<KthenaService, 'phase'>): KthenaDisplayState =>
  phaseStates[(phase || 'Pending') as keyof typeof phaseStates] ?? 'deploying'

export const getKthenaStatusLabel = (state: KthenaDisplayState): PhaseBadgeData => {
  const [label, description] = lifecycleCopy[state as keyof typeof lifecycleCopy] ?? [
    `kthena.state.${state}`,
    `kthena.stateDescription.${state}`,
  ]
  return { label: t(label), description: t(description), color: colors[state] }
}

export default function KthenaStatusBadge({ service }: { service: Pick<KthenaService, 'phase'> }) {
  return <PhaseBadge phase={getKthenaDisplayState(service)} getPhaseLabel={getKthenaStatusLabel} />
}
