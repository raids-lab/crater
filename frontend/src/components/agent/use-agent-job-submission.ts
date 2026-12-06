import { useStore } from 'jotai'

import type { AgentConversationScope, AgentCreatedJob } from '@/components/agent/agent-context'

import type { IJobCreateResult } from '@/services/api/vcjob'
import type { IResponse } from '@/services/types'

import {
  atomAgentConversationScope,
  atomAgentCreatedJob,
  atomUserContext,
  atomUserInfo,
} from '@/utils/store'

type JobSubmissionScope = AgentConversationScope & { submittedAt: number }

export function createdAgentJob(
  scope: JobSubmissionScope,
  result?: IJobCreateResult
): AgentCreatedJob | undefined {
  const jobName = result?.metadata?.name
  if (!jobName || jobName.length > 253 || !/^[a-z0-9](?:[-a-z0-9.]*[a-z0-9])?$/.test(jobName)) {
    return undefined
  }
  return { ...scope, kind: 'job', jobName }
}

export function useAgentJobSubmission() {
  const store = useStore()
  const sameAccount = (scope: AgentConversationScope) =>
    store.get(atomUserInfo)?.id === scope.userId &&
    store.get(atomUserContext)?.queue === scope.account

  return {
    captureJobSubmissionScope: () => {
      const scope = store.get(atomAgentConversationScope)
      return scope && sameAccount(scope) ? { ...scope, submittedAt: Date.now() } : undefined
    },
    attachCreatedJob: (response: IResponse<IJobCreateResult>, scope?: JobSubmissionScope) => {
      if (!scope || !sameAccount(scope)) return
      const job = createdAgentJob(scope, response.data)
      if (job) store.set(atomAgentCreatedJob, job)
    },
  }
}
