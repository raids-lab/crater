export type AgentActionKind =
  | 'choose-job-type'
  | 'choose-template'
  | 'assist-form'
  | 'find-platform-resource'
  | 'recreate-job'
  | 'diagnose-job'

export type AgentFieldValueType =
  | 'string'
  | 'number'
  | 'boolean'
  | 'string-array'
  | 'option-array'
  | 'volume-mount-array'
  | 'forward-array'
  | 'env-array'
  | 'script'
  | 'tensorboard-source-array'

export interface AgentFormFieldDescriptor {
  path: string
  label: string
  valueType: AgentFieldValueType
  description?: string
  includeCurrentValue?: boolean
}

export interface AgentFormCapability {
  id: string
  schemaVersion: number
  title: string
  route: string
}

export interface AgentFormOption {
  value: string
  label: string
  tags?: string[]
}

export interface AgentFormOptionSet {
  items: AgentFormOption[]
  total: number
}

export interface AgentActionContext {
  action: AgentActionKind
  title: string
  prompt: string
  route: string
  capabilityId?: string
  resource?: AgentResourceContext
}

export interface AgentResourceContext {
  kind: 'job'
  route: string
  jobName: string
  status?: string
  jobType?: string
}

export interface AgentFormPatch {
  path: string
  value: unknown
  reason: string
}

export interface AgentFormRuntime {
  instanceId: string
  capability: AgentFormCapability
  fields: readonly AgentFormFieldDescriptor[]
  snapshot: () => Record<string, unknown>
  optionsReady: () => boolean
  optionsStatus?: () => 'loading' | 'ready' | 'error'
  retryOptions?: () => Promise<void>
  options: () => Record<string, AgentFormOptionSet>
  preview?: (patches: readonly AgentFormPatch[]) => readonly string[]
  apply: (
    patches: readonly AgentFormPatch[],
    beforeApply?: (changedPaths: readonly string[]) => Promise<void>
  ) => Promise<string[]>
}

export interface AgentPageContext {
  route: string
  action: AgentActionKind
  title: string
  prompt: string
  form?: {
    instanceId: string
    capabilityId: string
    schemaVersion: number
    title: string
    fields: readonly AgentFormFieldDescriptor[]
    currentValues: Record<string, unknown>
    options?: Record<string, AgentFormOptionSet>
  }
  resource?: Omit<AgentResourceContext, 'route'>
}
