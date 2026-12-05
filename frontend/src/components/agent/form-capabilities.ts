import type { AgentFormCapability } from '@/components/agent/agent-context'

import type { AgentIdentity } from '@/services/api/agent'

export const agentFormCapabilities = {
  approvalJobRequest: capability(
    'approval.job-request',
    '/portal/more/orders',
    'Job approval request'
  ),
  approvalOrderEdit: capability(
    'approval.order-edit',
    '/portal/more/orders/$id',
    'Approval order edit'
  ),
  jupyterJob: capability('job.jupyter', '/portal/jobs/new/jupyter-job', 'Jupyter Lab'),
  webIDEJob: capability('job.webide', '/portal/jobs/new/webide-job', 'Web IDE'),
  singleJob: capability('job.single', '/portal/jobs/new/single-job', 'Single Job'),
  pytorchJob: capability('job.pytorch-ddp', '/portal/jobs/new/pytorch-ddp-job', 'PyTorch DDP'),
  tensorflowJob: capability(
    'job.tensorflow-ps',
    '/portal/jobs/new/tensorflow-ps-job',
    'TensorFlow PS'
  ),
  imageImport: capability('image.import', '/portal/env/images', 'Image Import'),
  datasetCreate: capability('data.dataset-create', '/portal/data/datasets', 'Dataset'),
  modelCreate: capability('data.model-create', '/portal/data/models', 'Model'),
  sharedFileCreate: capability('data.shared-file-create', '/portal/data/blocks', 'Shared File'),
  modelDownload: capability('data.model-download', '/portal/data/models', 'Model Download'),
  datasetDownload: capability('data.dataset-download', '/portal/data/datasets', 'Dataset Download'),
} as const

export function isAgentFormDestination(path: string): boolean {
  return Object.values(agentFormCapabilities).some((capability) => capability.route === path)
}

export function needsAgentFormOptions(input: unknown, path: string): boolean {
  return (
    isAgentFormDestination(path) &&
    typeof input === 'object' &&
    input !== null &&
    !Array.isArray(input) &&
    'assistForm' in input &&
    input.assistForm === true
  )
}

export function agentNavigationFormTarget(input: unknown, path: string): string | undefined {
  if (!needsAgentFormOptions(input, path)) return undefined
  const candidates = Object.values(agentFormCapabilities).filter(
    (capability) => capability.route === path
  )
  const requested = (input as { capabilityId?: unknown }).capabilityId
  if (typeof requested === 'string')
    return candidates.find((candidate) => candidate.id === requested)?.id
  return candidates.length === 1 ? candidates[0]?.id : undefined
}

export function isAgentNavigationBlocked(
  parts: readonly {
    type: string
    toolCallId?: string
    state?: string
    input?: unknown
    output?: unknown
  }[],
  toolCallID: string
): boolean {
  const index = parts.findIndex((part) => part.toolCallId === toolCallID)
  if (index < 0) return true
  if (!isNavigationPart(parts[index]?.type)) return false
  return parts.slice(0, index).some(isAgentNavigationUnfinished)
}

export function isAgentNavigationUnfinished(part: {
  type?: string
  state?: string
  input?: unknown
  output?: unknown
}) {
  if (!isNavigationPart(part.type)) return false
  if (part.state === 'input-available') return true
  const input = part.input as { assistForm?: boolean; path?: string } | undefined
  const output = part.output as { status?: string; assistanceStatus?: string } | undefined
  return (
    needsAgentFormOptions(input, input?.path ?? '') &&
    output?.status === 'accepted' &&
    output.assistanceStatus !== 'completed' &&
    output.assistanceStatus !== 'skipped'
  )
}

function isNavigationPart(type: string | undefined) {
  return type === 'tool-navigate_to_page' || type === 'tool-navigate_to_job_detail'
}

export const agentUserNavigationDestinations = [
  '/portal/overview',
  '/portal/monitor/gpu',
  '/portal/monitor/idle',
  '/portal/monitor/network',
  '/portal/jobs/new/jupyter-job',
  '/portal/jobs/new/webide-job',
  '/portal/jobs/new/single-job',
  '/portal/jobs/new/pytorch-ddp-job',
  '/portal/jobs/new/tensorflow-ps-job',
  '/portal/jobs/inter',
  '/portal/jobs/custom',
  '/portal/templates',
  '/portal/env/images',
  '/portal/env/registry',
  '/portal/data/datasets',
  '/portal/data/models',
  '/portal/data/blocks',
  '/portal/files',
  '/portal/more/orders',
  '/portal/more/user',
] as const

export const agentAdminNavigationDestinations = [
  '/admin/jobs',
  '/admin/more/orders',
  '/admin/cluster/nodes',
  '/admin/cluster/resources',
  '/admin/monitor/gpu',
  '/admin/monitor/idle',
  '/admin/monitor/network',
  '/admin/env/registry',
  '/admin/data',
  '/admin/agent',
  '/admin/more',
] as const

export function isAgentNavigationDestination(identity: AgentIdentity, path: string): boolean {
  const destinations: readonly string[] =
    identity === 'admin' ? agentAdminNavigationDestinations : agentUserNavigationDestinations
  return destinations.includes(path)
}

function capability(id: string, route: string, title: string): AgentFormCapability {
  return { id, route, title, schemaVersion: 1 }
}
