import type { AgentFormFieldDescriptor } from './agent-context'

export function formatAgentFormPatchPreview(value: unknown): string {
  if (typeof value === 'string') return value
  if (Array.isArray(value) && value.length > 0) {
    if (value.every(isAgentEnvironmentVariable)) {
      return value
        .map(({ name, value }) => `${name}=${/\s/.test(value) ? JSON.stringify(value) : value}`)
        .join('\n')
    }
    if (value.every((item) => typeof item === 'string')) return value.join('\n')
  }
  return JSON.stringify(value, null, 2) ?? ''
}

export function matchesValueType(value: unknown, valueType: AgentFormFieldDescriptor['valueType']) {
  switch (valueType) {
    case 'string':
      return typeof value === 'string'
    case 'script':
      return typeof value === 'string' && !containsCredential(value)
    case 'number':
      return typeof value === 'number' && Number.isFinite(value)
    case 'boolean':
      return typeof value === 'boolean'
    case 'string-array':
      return Array.isArray(value) && value.every((item) => typeof item === 'string')
    case 'option-array':
      return Array.isArray(value) && value.every(isAgentOption)
    case 'volume-mount-array':
      return Array.isArray(value) && value.every(isAgentVolumeMount)
    case 'forward-array':
      return Array.isArray(value) && value.every(isAgentForward)
    case 'env-array':
      return (
        Array.isArray(value) &&
        value.length <= 32 &&
        value.every(isAgentEnvironmentVariable) &&
        new Set(value.map((item) => item.name)).size === value.length
      )
    case 'tensorboard-source-array':
      return (
        Array.isArray(value) &&
        value.length <= 10 &&
        value.every(isAgentTensorboardSource) &&
        new Set(value.map((item) => item.jobName)).size === value.length
      )
  }
}

const credentialText =
  /(?:\b(?:sk-|ghp_|github_pat_)[\w-]{10,}|\beyJ[\w-]{10,}\.[\w-]+\.[\w-]+|\bbearer\s+[\w.-]{10,}|-----BEGIN [A-Z ]*PRIVATE KEY-----|\b(?:password|passwd|secret|token|api[_ -]?key|access[_ -]?key|authorization)\s*[:=]\s*['"]?(?!\$)[^\s'"]+)/i

function containsCredential(value: string) {
  return credentialText.test(value)
}

const privateMountPath =
  /(?:^|\/)(?:\.ssh|\.gnupg|\.kube|\.aws|\.docker|\.env(?:\.[^/]+)?)(?:\/|$)/i

function projectAgentMount(value: unknown) {
  if (!isAgentVolumeMount(value)) return undefined
  const { type, subPath, mountPath, datasetID } = value
  if (
    [subPath, mountPath].some((path) => privateMountPath.test(path) || containsCredential(path))
  ) {
    return undefined
  }
  return { type, subPath, mountPath, ...(datasetID === undefined ? {} : { datasetID }) }
}

export function projectAgentFormValue(
  valueType: AgentFormFieldDescriptor['valueType'] | undefined,
  value: unknown
) {
  if (valueType !== 'volume-mount-array' || !Array.isArray(value)) return value
  const visible = value.map(projectAgentMount).filter((mount) => mount !== undefined)
  return visible.length || !value.length ? visible : undefined
}

export function preservePrivateAgentMounts(current: unknown, updates: unknown[]) {
  if (!Array.isArray(current)) return updates
  const hidden = current.filter((mount) => projectAgentMount(mount) === undefined)
  const destinations = new Set(hidden.filter(isAgentVolumeMount).map(({ mountPath }) => mountPath))
  return [
    ...updates.filter((mount) => !isAgentVolumeMount(mount) || !destinations.has(mount.mountPath)),
    ...hidden,
  ]
}

function isAgentEnvironmentVariable(value: unknown): value is { name: string; value: string } {
  return (
    isRecord(value) &&
    typeof value.name === 'string' &&
    /^[A-Za-z_][A-Za-z0-9_]{0,127}$/.test(value.name) &&
    !/(?:^|_)(?:PASSWORD|PASSWD|TOKEN|SECRET|CREDENTIALS?|API_?KEY|ACCESS_?KEY|PRIVATE_?KEY|AUTHORIZATION)(?:_|$)/i.test(
      value.name
    ) &&
    typeof value.value === 'string' &&
    value.value.length <= 1_024 &&
    !containsCredential(value.value)
  )
}

function isAgentTensorboardSource(value: unknown): value is { jobName: string; logDir?: string } {
  return (
    isRecord(value) &&
    typeof value.jobName === 'string' &&
    value.jobName.length <= 253 &&
    /^[a-z0-9](?:[-a-z0-9.]*[a-z0-9])?$/.test(value.jobName) &&
    (value.logDir === undefined ||
      (typeof value.logDir === 'string' &&
        value.logDir.length <= 1_024 &&
        value.logDir.startsWith('/') &&
        !/\p{Cc}/u.test(value.logDir)))
  )
}

export function mergeAgentEnvironment(
  current: unknown,
  updates: { name: string; value: string }[]
) {
  const values = new Map<string, { name: string; value: string }>()
  if (Array.isArray(current)) {
    for (const value of current) {
      if (isRecord(value) && typeof value.name === 'string' && typeof value.value === 'string')
        values.set(value.name, { name: value.name, value: value.value })
    }
  }
  for (const { name, value } of updates) values.set(name, { name, value })
  return [...values.values()]
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function isAgentOption(value: unknown) {
  return isRecord(value) && typeof value.value === 'string'
}

function isAgentVolumeMount(
  value: unknown
): value is { type: number; subPath: string; mountPath: string; datasetID?: number } {
  return (
    isRecord(value) &&
    typeof value.type === 'number' &&
    Number.isInteger(value.type) &&
    (value.type === 1 || value.type === 2) &&
    typeof value.subPath === 'string' &&
    typeof value.mountPath === 'string' &&
    (value.datasetID === undefined ||
      (typeof value.datasetID === 'number' &&
        Number.isInteger(value.datasetID) &&
        value.datasetID >= 0))
  )
}

function isAgentForward(value: unknown) {
  return (
    isRecord(value) &&
    typeof value.name === 'string' &&
    typeof value.port === 'number' &&
    Number.isInteger(value.port) &&
    value.port >= 1 &&
    value.port <= 65_535
  )
}
