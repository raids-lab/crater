// SPDX-License-Identifier: Apache-2.0
import type { Deployment, DeploymentDetail, PodInfo } from '@/services/api/deployment'

type Translate = (key: string, options?: Record<string, number>) => string

export function replicaProgress(d: Deployment, t: Translate) {
  const { replicas: desired, readyReplicas: ready } = d
  const total = d.actualReplicas ?? desired
  if (total === 0) {
    return {
      primary:
        desired === 0 ? t('deployments.stoppedCount') : t('deployments.awaitingCount', { desired }),
    }
  }
  return {
    primary: t('deployments.readyCount', { ready, total }),
    secondary: total !== desired ? t('deployments.desiredCount', { desired }) : undefined,
  }
}

export function detailRefetchInterval(query: { state: { data?: DeploymentDetail } }) {
  return query.state.data?.rolling ? 3000 : 10000
}

export function podStatus(phase?: string, info?: PodInfo) {
  if (info?.deleting) return 'Terminating'
  if (phase === 'Pending') return 'Pending'
  if (phase === 'Running') {
    if (info?.ready === undefined) return 'Running'
    return info.ready ? 'Ready' : 'NotReady'
  }
  return 'Unknown'
}

function visiblePods(d: DeploymentDetail) {
  return d.pods.filter((name) => {
    const phase = d.podPhases?.[name]
    return d.podInfo?.[name]?.deleting || (phase !== 'Succeeded' && phase !== 'Failed')
  })
}

export function podRows(d: DeploymentDetail) {
  const rows = visiblePods(d).map((name) => {
    const info = d.podInfo?.[name]
    return {
      name,
      info,
      status: podStatus(d.podPhases?.[name], info),
      created: info ? Date.parse(info.createdAt) : 0,
    } as const
  })
  rows.sort((a, b) => {
    const terminating = Number(!!a.info?.deleting) - Number(!!b.info?.deleting)
    return terminating || b.created - a.created
  })
  const mixed =
    rows.some((r) => r.info?.isCurrent === true) && rows.some((r) => r.info?.isCurrent === false)
  return { rows, mixed }
}

export function rolloutNotice(d: DeploymentDetail, t: Translate) {
  if (!d.rolling) return
  const fallback = t('deployments.rolloutUpdating')
  if (d.strategy.type !== 'RollingUpdate') return fallback

  let oldReady = 0
  let oldTerminating = false
  let newReady = 0
  let newWaiting = false
  for (const name of visiblePods(d)) {
    const info = d.podInfo?.[name]
    if (info?.isCurrent === undefined) return fallback
    if (info.isCurrent) {
      if (info.deleting) continue
      if (info.ready) newReady++
      else newWaiting = true
    } else if (info.deleting) oldTerminating = true
    else if (info.ready) oldReady++
  }
  if (newWaiting && oldReady) return t('deployments.rolloutWaiting', { count: oldReady })
  if (newReady >= d.replicas && !newWaiting && oldReady === 0 && oldTerminating) {
    return t('deployments.rolloutTerminating')
  }
  return fallback
}
