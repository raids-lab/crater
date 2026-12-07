import type { FieldValues, UseFormReturn } from 'react-hook-form'

import type { ConfirmJobSubmission, IJobCreateResult } from '@/services/api/vcjob'
import type { IResponse } from '@/services/types'

import type { ResourceSchema, TaskSchema } from '@/utils/form'

export type AgentSubmissionPhase =
  | 'prepared'
  | 'confirmed'
  | 'submitting'
  | 'submitted'
  | 'failed'
  | 'unknown'
  | 'canceled'

export interface AgentSubmissionRecord {
  phase: AgentSubmissionPhase
  revision?: string
  instanceId?: string
  schemaVersion?: number
  jobName?: string
  errorCode?: string
}

export function readAgentSubmission(output: unknown): AgentSubmissionRecord | undefined {
  if (!output || typeof output !== 'object' || !('submission' in output)) return
  const record = output.submission
  if (
    !record ||
    typeof record !== 'object' ||
    !('phase' in record) ||
    !['prepared', 'confirmed', 'submitting', 'submitted', 'failed', 'unknown', 'canceled'].includes(
      String(record.phase)
    )
  )
    return
  return record as AgentSubmissionRecord
}

export interface AgentJobSummary {
  name: string
  tasks: {
    name: string
    replicas: number
    image: string
    cpu: number
    memory: number
    gpu: ResourceSchema['gpu']
    vgpu: ResourceSchema['vgpu']['models']
    shell?: string
    hasCommand: boolean
  }[]
  mounts: string[]
}

export interface PreparedAgentSubmission {
  revision: string
  summary: AgentJobSummary
}

export interface AgentFormSubmissionAdapter<T extends FieldValues> {
  sourceJob: string
  loadStatus: () => 'loading' | 'ready' | 'error'
  validate?: (values: T) => boolean
  submit: (
    values: T,
    confirmation: ConfirmJobSubmission
  ) => Promise<IResponse<IJobCreateResult> | undefined> | undefined
}

export interface AgentFormSubmissionRuntime {
  sourceJob: string
  loadStatus: AgentFormSubmissionAdapter<FieldValues>['loadStatus']
  prepare: () => Promise<PreparedAgentSubmission | undefined>
  matches: (revision: string) => boolean
  submit: (
    revision: string,
    confirm: ConfirmJobSubmission,
    staleError: () => Error
  ) => Promise<IJobCreateResult | undefined>
  invalidate: () => void
}

export function agentJobSummary(values: FieldValues): AgentJobSummary {
  // Only this allowlist reaches the local card. Commands, environments and
  // serialized templates stay in the real form and never enter Agent history.
  const tasks = (values.task ? [values.task] : [values.ps, values.worker]) as TaskSchema[]
  return {
    name: String(values.jobName),
    tasks: tasks.filter(Boolean).map((task) => ({
      name: task.taskName,
      replicas: task.replicas,
      image: task.image.imageLink.replace(/(\/\/[^/\s]*@)|[?#].*$/g, ''),
      cpu: task.resource.cpu,
      memory: task.resource.memory,
      gpu: task.resource.gpu,
      vgpu: task.resource.vgpu?.enabled ? task.resource.vgpu.models : undefined,
      shell: 'shell' in task && typeof task.shell === 'string' ? task.shell : undefined,
      hasCommand: Boolean(task.command),
    })),
    mounts: Array.isArray(values.volumeMounts)
      ? values.volumeMounts.map(({ mountPath }) => String(mountPath))
      : [],
  }
}

export function bindAgentFormSubmission<T extends FieldValues>(
  form: UseFormReturn<T>,
  sourceJob: string,
  adapter: () => AgentFormSubmissionAdapter<T> | undefined
): AgentFormSubmissionRuntime {
  let prepared: { revision: string; values: string; validated: string } | undefined
  const currentAdapter = () => {
    const current = adapter()
    return current?.sourceJob === sourceJob ? current : undefined
  }
  const loadStatus = () => currentAdapter()?.loadStatus() ?? 'loading'
  const matches = (revision: string) =>
    prepared?.revision === revision &&
    loadStatus() === 'ready' &&
    prepared.values === JSON.stringify(form.getValues())
  return {
    sourceJob,
    loadStatus,
    matches,
    invalidate: () => {
      if (prepared && !matches(prepared.revision)) prepared = undefined
    },
    prepare: async () => {
      if (loadStatus() !== 'ready') return undefined
      const valuesBeforeValidation = JSON.stringify(form.getValues())
      let plan: PreparedAgentSubmission | undefined
      await form.handleSubmit((values) => {
        if (
          loadStatus() !== 'ready' ||
          valuesBeforeValidation !== JSON.stringify(form.getValues()) ||
          currentAdapter()?.validate?.(values) === false
        )
          return
        const revision = crypto.randomUUID()
        prepared = { revision, values: valuesBeforeValidation, validated: JSON.stringify(values) }
        plan = { revision, summary: agentJobSummary(values) }
      })()
      return plan
    },
    submit: async (revision, confirm, staleError) => {
      if (!matches(revision)) return undefined
      let result: IJobCreateResult | undefined
      await form.handleSubmit(async (values) => {
        if (
          !matches(revision) ||
          prepared?.validated !== JSON.stringify(values) ||
          currentAdapter()?.validate?.(values) === false
        )
          return
        const adapter = currentAdapter()
        if (!adapter) return
        const response = await adapter.submit(values, async (digest) => {
          if (!matches(revision)) throw staleError()
          const confirmation = await confirm(digest)
          if (!matches(revision)) throw staleError()
          prepared = undefined
          return confirmation
        })
        result = response?.data
      })()
      return result
    },
  }
}
