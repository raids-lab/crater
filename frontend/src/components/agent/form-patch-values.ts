import type { AgentFormFieldDescriptor } from './agent-context'

export function matchesValueType(value: unknown, valueType: AgentFormFieldDescriptor['valueType']) {
  switch (valueType) {
    case 'string':
      return typeof value === 'string'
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
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function isAgentOption(value: unknown) {
  return isRecord(value) && typeof value.value === 'string'
}

function isAgentVolumeMount(value: unknown) {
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
