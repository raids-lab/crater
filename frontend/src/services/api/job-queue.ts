import { apiV1Get } from '@/services/client'
import type { IResponse } from '@/services/types'

import type { DeploymentRow } from './inference'
import type { IUserInfo, JobType } from './vcjob'

export interface QueueJob {
  deployment?: DeploymentRow
  name: string
  jobName: string
  jobType: JobType
  accountId: number
  account: string
  userInfo: IUserInfo
  resources?: Record<string, string>
  createdAt: string
  phase: 'Init' | 'Pending' | 'Inqueue'
  reason?: string
}

export interface QueueSnapshot {
  deploymentsUnavailable?: boolean
  observedAt: string
  jobs: QueueJob[]
  reasonsAvailable: boolean
}

export const apiJobQueue = (admin: boolean, mine: boolean, signal?: AbortSignal) =>
  apiV1Get<IResponse<QueueSnapshot>>(admin ? 'admin/vcjobs/queue' : 'vcjobs/queue', {
    searchParams: { include_deployments: 'true', ...(mine && !admin ? { mine: 'true' } : {}) },
    signal,
  })
