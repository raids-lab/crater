import { t } from 'i18next'

import { KthenaService } from '@/services/api/inference'

import { PhaseBadge, PhaseBadgeData } from './phase-badge'

export type KthenaDisplayState =
  | 'suspended'
  | 'stopping'
  | 'deleting'
  | 'queued'
  | 'scheduling'
  | 'deploying'
  | 'running'
  | 'degraded'
  | 'failed'

export const getKthenaDisplayState = (
  service: Pick<KthenaService, 'phase'>
): KthenaDisplayState => {
  const phase = service.phase || 'Pending'
  if (phase === 'Deleting') return 'deleting'
  if (phase === 'Suspended') return 'suspended'
  if (phase === 'Stopping') return 'stopping'
  if (phase === 'Prequeue') return 'queued'
  if (phase === 'Failed' || phase === 'Invalid') return 'failed'
  if (phase === 'Degraded') return 'degraded'
  if (phase === 'Ready' || phase === 'Active') return 'running'
  if (phase === 'Pending') return 'scheduling'
  return 'deploying'
}

export const getKthenaStatusLabel = (state: KthenaDisplayState): PhaseBadgeData => {
  switch (state) {
    case 'suspended':
      return {
        label: t('kthena.stop.stopped'),
        description: t('kthena.stop.resourcesReleased'),
        color: 'bg-highlight-slate/20 text-highlight-slate',
      }
    case 'stopping':
      return {
        label: t('kthena.stop.stopping'),
        description: t('kthena.stop.resourcesReleasing'),
        color: 'bg-highlight-slate/20 text-highlight-slate',
      }
    case 'deleting':
      return {
        label: t('kthena.singleNode.deleting'),
        color: 'bg-highlight-slate/20 text-highlight-slate',
        description: t('kthena.singleNode.deleting'),
      }
    case 'queued':
      return {
        label: t('kthena.state.queued'),
        color: 'bg-highlight-slate/20 text-highlight-slate',
        description: t('kthena.stateDescription.queued'),
      }
    case 'scheduling':
      return {
        label: t('kthena.state.scheduling'),
        color: 'bg-highlight-purple/20 text-highlight-purple',
        description: t('kthena.stateDescription.scheduling'),
      }
    case 'deploying':
      return {
        label: t('kthena.state.deploying'),
        color: 'bg-highlight-blue/20 text-highlight-blue',
        description: t('kthena.stateDescription.deploying'),
      }
    case 'running':
      return {
        label: t('kthena.state.running'),
        color: 'bg-highlight-blue/20 text-highlight-blue',
        description: t('kthena.stateDescription.running'),
      }
    case 'degraded':
      return {
        label: t('kthena.state.degraded'),
        color: 'bg-highlight-orange/20 text-highlight-orange',
        description: t('kthena.stateDescription.degraded'),
      }
    case 'failed':
      return {
        label: t('kthena.state.failed'),
        color: 'bg-highlight-red/20 text-highlight-red',
        description: t('kthena.stateDescription.failed'),
      }
  }
}

export default function KthenaStatusBadge({ service }: { service: Pick<KthenaService, 'phase'> }) {
  return <PhaseBadge phase={getKthenaDisplayState(service)} getPhaseLabel={getKthenaStatusLabel} />
}
