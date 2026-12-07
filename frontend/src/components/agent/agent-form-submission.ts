import type { FieldValues, UseFormReturn } from 'react-hook-form'

import type { ConfirmJobSubmission, IJobCreateResult } from '@/services/api/vcjob'
import type { IResponse } from '@/services/types'

import {
  type ResourceSchema,
  type TaskSchema,
  aggregateResourceLists,
  buildNodeSelectors,
  convertToResourceList,
  convertToTaskRequest,
} from '@/utils/form'

export interface AgentJobSummary {
  name: string
  tasks: {
    name: string
    replicas: number
    image: string
    cpu: number
    memory: number
    gpu?: ResourceSchema['gpu']
    vgpu?: ResourceSchema['vgpu']['models']
    rdma?: string
    workingDir?: string
    changes: string[]
  }[]
  totals: Record<string, string>
  mounts: string[]
  selectors: string[]
  changes: string[]
}

export interface PreparedAgentSubmission {
  revision: string
  summary: AgentJobSummary
}

export interface AgentFormSubmissionAdapter<T extends FieldValues> {
  sourceJob: string
  loadId: string
  status: 'loading' | 'ready' | 'error'
  isReady: () => boolean
  baseline: () => T | undefined
  retry: () => void
  validate?: (values: T) => boolean
  submit: (
    values: T,
    confirmation: ConfirmJobSubmission
  ) => Promise<IResponse<IJobCreateResult> | undefined> | undefined
}

export interface AgentFormSubmissionRuntime {
  sourceJob: string
  loadStatus: () => AgentFormSubmissionAdapter<FieldValues>['status']
  retryLoad: () => void
  prepare: () => Promise<PreparedAgentSubmission | undefined>
  matches: (revision: string) => boolean
  submit: (
    revision: string,
    confirm: ConfirmJobSubmission,
    staleError: () => Error
  ) => Promise<IJobCreateResult | undefined>
  invalidate: () => void
}

function differentFields(before: Record<string, unknown>, after: Record<string, unknown>) {
  return Object.keys(after).filter(
    (key) => JSON.stringify(before[key]) !== JSON.stringify(after[key])
  )
}

function requestedAccelerators(resource: ResourceSchema) {
  const { gpu, network, vgpu } = resource
  const hasGPU = gpu.count > 0 && Boolean(gpu.model)
  return {
    gpu: hasGPU ? gpu : undefined,
    rdma: hasGPU && network.enabled ? network.model || undefined : undefined,
    vgpu: hasGPU && vgpu.enabled && vgpu.models?.length ? vgpu.models : undefined,
  }
}

export function agentJobSummary(values: FieldValues, baseline?: FieldValues): AgentJobSummary {
  // Use the same roles, replica counts and resources as the create request.
  const roles = values.task ? ['task'] : ['ps', 'worker']
  const totals: Parameters<typeof aggregateResourceLists>[0] = []
  const tasks = roles.map((role) => {
    const task = values[role] as TaskSchema
    const previous = baseline?.[role] as TaskSchema | undefined
    const { resource } = task
    const request = values.task
      ? { name: task.taskName, replicas: 1, resource: convertToResourceList(resource) }
      : convertToTaskRequest(task)
    totals.push({ resources: request.resource, replicas: request.replicas })
    const comparable = (task: TaskSchema) => ({
      replicas: values.task ? 1 : task.replicas,
      cpu: task.resource.cpu,
      memory: task.resource.memory,
      ...requestedAccelerators(task.resource),
      image: task.image,
      workingDir: task.workingDir ?? '',
      command: task.command ?? '',
      shell: task.shell ?? '',
      ports: task.ports,
    })
    // Sensitive configuration appears only as a changed or inherited label.
    const changes = previous ? differentFields(comparable(previous), comparable(task)) : []
    return {
      name: request.name,
      replicas: request.replicas,
      image: task.image.imageLink.replace(/(\/\/[^/\s]*@)|[?#].*$/g, ''),
      cpu: resource.cpu,
      memory: resource.memory,
      ...requestedAccelerators(resource),
      workingDir: task.workingDir,
      changes,
    }
  })
  const normalize = (form: FieldValues) => ({
    name: form.jobName,
    mounts: form.volumeMounts ?? [],
    environment: form.envs ?? [],
    selectors: form.nodeSelector ? (buildNodeSelectors(form.nodeSelector) ?? []) : [],
    forwards: form.forwards ?? [],
    tensorboard: form.tensorboardLogDir?.trim() ?? '',
    alerts: Boolean(form.alertEnabled),
    privileges: Boolean(form.sysAdminEnabled),
    cpuPinning: Boolean(form.cpuPinningEnabled),
  })
  return {
    name: String(values.jobName),
    tasks,
    totals: aggregateResourceLists(totals),
    mounts: Array.isArray(values.volumeMounts)
      ? values.volumeMounts.map(({ mountPath }) => String(mountPath))
      : [],
    selectors: values.nodeSelector
      ? (buildNodeSelectors(values.nodeSelector)?.map(
          ({ operator, values }) => `${operator}: ${values?.join(', ') ?? ''}`
        ) ?? [])
      : [],
    changes: baseline ? differentFields(normalize(baseline), normalize(values)) : [],
  }
}

export function bindAgentFormSubmission<T extends FieldValues>(
  form: UseFormReturn<T>,
  sourceJob: string,
  loadId: string,
  adapter: () => AgentFormSubmissionAdapter<T> | undefined
): AgentFormSubmissionRuntime {
  let prepared: { revision: string; values: string; validated: string } | undefined
  const currentAdapter = () => {
    const current = adapter()
    return current?.sourceJob === sourceJob && current.loadId === loadId ? current : undefined
  }
  const loadStatus = () => {
    const current = currentAdapter()
    if (!current) return 'loading'
    return current.status === 'ready' && !current.isReady() ? 'loading' : current.status
  }
  const matches = (revision: string) =>
    prepared?.revision === revision &&
    loadStatus() === 'ready' &&
    prepared.values === JSON.stringify(form.getValues())
  return {
    sourceJob,
    loadStatus,
    retryLoad: () => currentAdapter()?.retry(),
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
        plan = { revision, summary: agentJobSummary(values, currentAdapter()?.baseline()) }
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
