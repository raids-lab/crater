import type { UIMessage } from 'ai'
import { HTTPError } from 'ky'

import { apiClient, apiFetch, apiRequest, apiV1Get } from '@/services/client'

import { IPage, IResponse } from '../types'

export type LLMConfigSource = 'personal' | 'platform' | ''
export type AgentIdentity = 'user' | 'admin'

export const agentIdentityHeader = 'X-Crater-Agent-Identity'
export const agentChatEndpoint = '/api/v1/agent/chat'

export class AgentRequestError extends Error {
  constructor(
    message: string,
    readonly status: number
  ) {
    super(message)
    this.name = 'AgentRequestError'
  }
}

export async function fetchAgentStream(input: RequestInfo | URL, init?: RequestInit) {
  const response = await apiFetch(input, init).catch((error: unknown) => {
    if (error instanceof HTTPError) return error.response
    throw error
  })
  if (response.ok) return response
  const payload = (await response
    .clone()
    .json()
    .catch(() => null)) as {
    msg?: string
    error?: string
  } | null
  throw new AgentRequestError(
    payload?.msg || payload?.error || 'AI service returned status ' + response.status,
    response.status
  )
}

const identityOptions = (identity: AgentIdentity) => ({
  headers: { [agentIdentityHeader]: identity },
})

const agentRequest = <T>(
  method: 'delete' | 'get' | 'post' | 'put',
  url: string,
  identity: AgentIdentity,
  json?: unknown,
  timeout?: number
) =>
  apiRequest(() =>
    apiClient[method](`v1/${url}`, {
      ...identityOptions(identity),
      json,
      ...(timeout === undefined ? {} : { timeout }),
    }).json<IResponse<T>>()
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

export interface AgentCapability {
  id: string
  title: string
  description: string
  example: string
}

export const apiGetAgentCapabilities = (
  identity: AgentIdentity,
  locale: string,
  pageContext?: unknown,
  pageRoute?: string
) =>
  agentRequest<AgentCapability[]>('post', 'agent/capabilities', identity, {
    locale,
    pageContext,
    pageRoute,
  })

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
  run?: { id: string; status: 'running' | 'completed' | 'failed' | 'canceled'; error?: string }
}

export interface AdminAgentConversation extends AgentConversation {
  userId: number
  username: string
  nickname: string
  identityScope: AgentIdentity
  messageCount: number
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

interface AgentAuditPage<T> {
  items: T[]
  total: number
  page: number
  pageSize: number
}

interface AgentAuditQuery {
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

export const apiGenerateAgentConversationTitle = (
  identity: AgentIdentity,
  conversationId: string,
  firstMessage: string
) =>
  agentRequest<{ title?: string }>('post', 'agent/title', identity, {
    conversationId,
    firstMessage,
  })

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
  claimed?: boolean
}

export const apiSaveAgentToolOutput = (
  identity: AgentIdentity,
  conversationID: string,
  input: AgentToolOutputInput,
  timeout?: number
) =>
  agentRequest<AgentToolOutputResult | string>(
    'post',
    `agent/conversations/${conversationID}/tool-output`,
    identity,
    input,
    timeout
  )

export const apiRenameAgentConversation = (
  identity: AgentIdentity,
  conversationID: string,
  title: string
) => agentRequest<string>('put', `agent/conversations/${conversationID}`, identity, { title })

export const apiDeleteAgentConversation = (identity: AgentIdentity, conversationID: string) =>
  agentRequest<string>('delete', `agent/conversations/${conversationID}`, identity)

async function apiAdminGetAgentPage<T>(
  resource: 'subjects' | 'conversations',
  params: AgentAuditQuery,
  signal?: AbortSignal
): Promise<IPage<T>> {
  const searchParams: Record<string, string | number> = {
    page: params.page,
    pageSize: params.pageSize,
  }
  if (params.search) searchParams.search = params.search
  if (params.identityScope) searchParams.identityScope = params.identityScope
  if (params.userId) searchParams.userId = params.userId

  const { data } = await apiV1Get<IResponse<AgentAuditPage<T>>>('admin/agent/' + resource, {
    searchParams,
    signal,
  })
  return { items: data.items, total: data.total, page: data.page, page_size: data.pageSize }
}

export const apiAdminGetAgentConversations = (params: AgentAuditQuery, signal?: AbortSignal) =>
  apiAdminGetAgentPage<AdminAgentConversation>('conversations', params, signal)

export const apiAdminGetAgentSubjects = (params: AgentAuditQuery, signal?: AbortSignal) =>
  apiAdminGetAgentPage<AdminAgentSubject>('subjects', params, signal)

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
  submissionStatus?: import('@/components/agent/agent-tool-status').AgentSubmissionPhase
  cloneSourceJobName?: string
  submittedJobName?: string
  submissionErrorCode?: string
  preparedAt?: number
  confirmedAt?: number
  submittedAt?: number
}

export interface AdminAgentAuditMessage {
  id: string
  role: 'user' | 'assistant'
  text: string
  actionSummary?: string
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
