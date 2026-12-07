import type { UIMessage } from 'ai'

import { apiClient, apiRequest, apiV1Get } from '@/services/client'

import { IResponse } from '../types'

export type LLMConfigSource = 'personal' | 'platform' | ''
export type AgentIdentity = 'user' | 'admin'

export const agentIdentityHeader = 'X-Crater-Agent-Identity'

const identityOptions = (identity: AgentIdentity) => ({
  headers: { [agentIdentityHeader]: identity },
})

const agentRequest = <T>(
  method: 'delete' | 'get' | 'post' | 'put',
  url: string,
  identity: AgentIdentity,
  json?: unknown
) =>
  apiRequest(() =>
    apiClient[method](`v1/${url}`, { ...identityOptions(identity), json }).json<IResponse<T>>()
  )

export interface PersonalLLMConfigStatus {
  baseUrl: string
  modelName: string
  apiKey: string
  personalConfigured: boolean
  platformConfigured: boolean
  effectiveSource: LLMConfigSource
}

export interface AgentAvailability {
  enabled: boolean
}

export interface PersonalLLMConfigInput {
  baseUrl: string
  modelName: string
  apiKey: string
  validate?: boolean
}

export interface AgentConversation {
  id: string
  title: string
  customTitle: boolean
  createdAt: number
  updatedAt: number
}

export type AgentChatMessage = UIMessage & {
  run?: { id: string; status: 'completed' | 'failed' | 'canceled'; error?: string }
}

export interface AdminAgentConversation extends AgentConversation {
  userId: number
  username: string
  nickname: string
  identityScope: AgentIdentity
  messageCount: number
}

export interface AdminAgentConversationPage {
  items: AdminAgentConversation[]
  total: number
  page: number
  pageSize: number
}

export interface AdminAgentSubject {
  userId: number
  username: string
  nickname: string
  identityScope: AgentIdentity
  conversationCount: number
  messageCount: number
  updatedAt: number
}

export interface AdminAgentSubjectPage {
  items: AdminAgentSubject[]
  total: number
  page: number
  pageSize: number
}

export interface AdminAgentSubjectQuery {
  page: number
  pageSize: number
  search?: string
  identityScope?: AgentIdentity
}

export interface AdminAgentConversationQuery {
  page: number
  pageSize: number
  search?: string
  identityScope?: AgentIdentity
  userId?: number
}

export const apiGetPersonalLLMConfig = () =>
  agentRequest<PersonalLLMConfigStatus>('get', 'agent/llm-config', 'user')

export const apiGetAgentAvailability = () =>
  agentRequest<AgentAvailability>('get', 'agent/availability', 'user')

export const apiUpdatePersonalLLMConfig = (data: PersonalLLMConfigInput) =>
  agentRequest<string>('put', 'agent/llm-config', 'user', data)

export const apiTestPersonalLLMConfig = (data: PersonalLLMConfigInput) =>
  agentRequest<string>('post', 'agent/llm-config/test', 'user', data)

export const apiDeletePersonalLLMConfig = () =>
  agentRequest<string>('delete', 'agent/llm-config', 'user')

export const apiGetAgentConversations = (identity: AgentIdentity) =>
  agentRequest<AgentConversation[]>('get', 'agent/conversations', identity)

export const apiGetAgentConversationMessages = (identity: AgentIdentity, conversationID: string) =>
  agentRequest<AgentChatMessage[]>(
    'get',
    `agent/conversations/${conversationID}/messages`,
    identity
  )

export const apiCancelAgentConversationRun = (
  identity: AgentIdentity,
  conversationID: string,
  triggerMessageId: string
) =>
  agentRequest<boolean>('post', `agent/conversations/${conversationID}/cancel`, identity, {
    triggerMessageId,
  })

export interface AgentToolOutputInput {
  messageId: string
  toolCallId: string
  state: 'output-available' | 'output-error'
  output?: unknown
  errorText?: string
  pageContext?: unknown
}

export interface AgentToolOutputResult extends AgentToolOutputInput {
  message?: AgentChatMessage
}

export const apiSaveAgentToolOutput = (
  identity: AgentIdentity,
  conversationID: string,
  input: AgentToolOutputInput
) =>
  agentRequest<AgentToolOutputResult | string>(
    'post',
    `agent/conversations/${conversationID}/tool-output`,
    identity,
    input
  )

export const apiRenameAgentConversation = (
  identity: AgentIdentity,
  conversationID: string,
  title: string
) => agentRequest<string>('put', `agent/conversations/${conversationID}`, identity, { title })

export const apiDeleteAgentConversation = (identity: AgentIdentity, conversationID: string) =>
  agentRequest<string>('delete', `agent/conversations/${conversationID}`, identity)

export const apiAdminGetAgentConversations = (
  params: AdminAgentConversationQuery,
  signal?: AbortSignal
) => {
  const searchParams: Record<string, string | number> = {
    page: params.page,
    pageSize: params.pageSize,
  }
  if (params.search) searchParams.search = params.search
  if (params.identityScope) searchParams.identityScope = params.identityScope
  if (params.userId) searchParams.userId = params.userId
  return apiV1Get<IResponse<AdminAgentConversationPage>>('admin/agent/conversations', {
    searchParams,
    signal,
  })
}

export const apiAdminGetAgentSubjects = (params: AdminAgentSubjectQuery, signal?: AbortSignal) => {
  const searchParams: Record<string, string | number> = {
    page: params.page,
    pageSize: params.pageSize,
  }
  if (params.search) searchParams.search = params.search
  if (params.identityScope) searchParams.identityScope = params.identityScope
  return apiV1Get<IResponse<AdminAgentSubjectPage>>('admin/agent/subjects', {
    searchParams,
    signal,
  })
}

export type AgentToolStatus =
  | 'waiting'
  | 'success'
  | 'error'
  | 'canceled'
  | 'superseded'
  | 'awaitingConfirmation'
  | 'skipped'
  | 'partial'
  | 'unavailable'
  | 'unknown'

export interface AdminAgentAuditTool {
  name: string
  status: AgentToolStatus
  reused?: boolean
  assistanceStatus?: 'waiting' | 'options-error' | 'skipped'
}

export interface AdminAgentAuditMessage {
  id: string
  role: 'user' | 'assistant'
  text: string
  runId?: string
  tools?: AdminAgentAuditTool[]
}

export interface AdminAgentAuditRun {
  id: string
  triggerMessageId: string
  formAssistance?: boolean
  superseded?: boolean
  accountId?: number
  accountName?: string
  accountNickname?: string
  status: 'running' | 'unconfirmed' | 'completed' | 'failed' | 'canceled' | 'unknown'
  startedAt?: number
  finishedAt?: number
  failureReason?:
    | 'noAnswer'
    | 'timeout'
    | 'responseTooLarge'
    | 'saveFailed'
    | 'unavailable'
    | 'unknown'
  tools?: AdminAgentAuditTool[]
}

export interface AdminAgentAuditDetail {
  messages: AdminAgentAuditMessage[]
  runs: AdminAgentAuditRun[]
  unattributedTools?: AdminAgentAuditTool[]
}

export const apiAdminGetAgentConversationAudit = (conversationID: string, signal?: AbortSignal) =>
  apiV1Get<IResponse<AdminAgentAuditDetail>>(`admin/agent/conversations/${conversationID}/audit`, {
    signal,
  })
