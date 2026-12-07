import type { AgentFormSubmissionRuntime } from './agent-form-submission'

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
  usageGuide?: string
  examples?: readonly string[]
  constraints?: {
    minimum?: number
    maximum?: number
    integer?: boolean
    unit?: string
    format?: string
  }
  dependencies?: string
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
  hasMore?: boolean
  status?: 'loading' | 'error'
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

export interface AgentConversationScope {
  conversationId: string
  userId: number
  account: string
}

export function sameAgentScope(
  expected: AgentConversationScope,
  current: AgentConversationScope | undefined
) {
  return (
    current?.conversationId === expected.conversationId &&
    current.userId === expected.userId &&
    current.account === expected.account
  )
}

export interface AgentCreatedJob extends AgentConversationScope {
  kind: 'job'
  jobName: string
  submittedAt: number
}

export interface AgentFormPatch {
  path: string
  value: unknown
  reason: string
}

export interface AgentFormFeedback {
  fieldErrors?: { path: string; code: string }[]
  submission?: {
    status: 'pending' | 'failed' | 'succeeded'
    code?: string
    backendCode?: number
  }
}

export interface AgentFormRuntime {
  instanceId: string
  account?: string
  capability: AgentFormCapability
  fields: readonly AgentFormFieldDescriptor[]
  snapshot: () => Record<string, unknown>
  defaultValuePaths?: (values: Record<string, unknown>) => string[]
  feedback?: () => AgentFormFeedback | undefined
  optionsReady: () => boolean
  optionsStatus?: () => 'loading' | 'ready' | 'error'
  retryOptions?: () => Promise<void>
  options: () => Record<string, AgentFormOptionSet>
  preview?: (patches: readonly AgentFormPatch[]) => readonly string[]
  submission?: AgentFormSubmissionRuntime
  hasAppliedPatch: (toolCallId: string) => boolean
  apply: (
    patches: readonly AgentFormPatch[],
    beforeApply?: (changedPaths: readonly string[]) => Promise<void>,
    applicationId?: string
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
    defaultValuePaths?: readonly string[]
    options?: Record<string, AgentFormOptionSet>
    feedback?: AgentFormFeedback
  }
  resource?: Omit<AgentResourceContext, 'route'>
}
