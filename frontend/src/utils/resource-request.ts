import type { V1ResourceList } from './resource'

export interface ResourceRequestInput {
  cpu?: number
  memory?: number
  gpu?: { model?: string; count?: number }
  network?: { enabled?: boolean; model?: string }
  vgpu?: { enabled?: boolean; models?: Array<{ label?: string; value?: number }> }
}

// Form previews and submission share these rules, including incomplete edit states.
export const convertToResourceList = (resource: ResourceRequestInput): V1ResourceList => {
  const result: Record<string, string> = {
    cpu: resource.cpu === undefined ? '' : `${resource.cpu}`,
    memory: resource.memory === undefined ? '' : `${resource.memory}Gi`,
  }
  if (resource.gpu?.model && Number.isFinite(resource.gpu.count) && resource.gpu.count! > 0) {
    result[resource.gpu.model] = `${resource.gpu.count}`
    if (resource.network?.enabled && resource.network.model) result[resource.network.model] = '1'
    if (resource.vgpu?.enabled) {
      resource.vgpu.models?.forEach(({ label, value }) => {
        if (label && Number.isFinite(value) && value! >= 0) result[label] = `${value}`
      })
    }
  }
  return result
}
