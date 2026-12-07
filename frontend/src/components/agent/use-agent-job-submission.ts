import { useQueryClient } from '@tanstack/react-query'
import { useStore } from 'jotai'
import { useRef } from 'react'
import { toast } from 'sonner'

import type { AgentConversationScope, AgentCreatedJob } from '@/components/agent/agent-context'

import type { ConfirmJobSubmission, IJobCreateResult } from '@/services/api/vcjob'
import type { IResponse } from '@/services/types'

import {
  atomAgentConversationScope,
  atomAgentCreatedJob,
  atomUserContext,
  atomUserInfo,
} from '@/utils/store'
import { showErrorToast } from '@/utils/toast'

interface JobMutationOptions {
  interactive?: boolean
  afterCreate: () => void
  handleJobCreateError: (error: unknown) => boolean
}

interface JobMutationVariables {
  values: { jobName: string }
  confirmation?: ConfirmJobSubmission
}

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

export function useAgentJobSubmission(options: JobMutationOptions) {
  const queryClient = useQueryClient()
  const store = useStore()
  const submissionInFlight = useRef(false)
  const sameAccount = (scope: AgentConversationScope) =>
    store.get(atomUserInfo)?.id === scope.userId &&
    store.get(atomUserContext)?.queue === scope.account

  return {
    manageJobSubmission: async (submit: () => Promise<IResponse<IJobCreateResult>>) => {
      if (submissionInFlight.current) return undefined
      submissionInFlight.current = true
      try {
        return await submit()
      } finally {
        submissionInFlight.current = false
      }
    },
    callbacks: {
      onMutate: ({ confirmation }: JobMutationVariables) => {
        if (confirmation) return undefined
        const scope = store.get(atomAgentConversationScope)
        return scope && sameAccount(scope) ? { ...scope, submittedAt: Date.now() } : undefined
      },
      onSuccess: async (
        response: IResponse<IJobCreateResult>,
        { values }: JobMutationVariables,
        scope?: JobSubmissionScope
      ) => {
        if (scope && sameAccount(scope)) {
          const job = createdAgentJob(scope, response.data)
          if (job) store.set(atomAgentCreatedJob, job)
        }
        if (options.interactive) {
          // Interactive jobs become visible in the jobs list after reconciliation.
          await new Promise((resolve) => setTimeout(resolve, 500))
          await queryClient.invalidateQueries({ queryKey: ['job'] })
        } else {
          await Promise.all([
            queryClient.invalidateQueries({ queryKey: ['job'] }),
            queryClient.invalidateQueries({ queryKey: ['aitask', 'stats'] }),
          ])
        }
        toast.success(`作业 ${values.jobName} 创建成功`)
        options.afterCreate()
      },
      onError: (error: unknown) => {
        if (!options.handleJobCreateError(error)) showErrorToast(error)
      },
    },
  }
}
