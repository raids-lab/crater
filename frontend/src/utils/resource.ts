/**
 * Copyright 2025 RAIDS Lab
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

export type V1ResourceList = Record<string, string> | undefined

export type Resources = {
  cpu?: number
  memory?: number
  others?: Record<string, string>
}

export const convertKResourceToResource = (key: string, value?: string): number | undefined => {
  if (!value) return undefined
  const match = value.match(
    /^([+-]?(?:\d+(?:\.\d*)?|\.\d+))((?:[eE][+-]?\d+)|[numkKMGTPE]|[KMGTPE]i)?$/
  )
  if (!match) return undefined
  const suffix = match[2] ?? ''
  const factors: Record<string, number> = {
    '': 1,
    n: 1e-9,
    u: 1e-6,
    m: 1e-3,
    k: 1e3,
    K: 1e3,
    M: 1e6,
    G: 1e9,
    T: 1e12,
    P: 1e15,
    E: 1e18,
    Ki: 2 ** 10,
    Mi: 2 ** 20,
    Gi: 2 ** 30,
    Ti: 2 ** 40,
    Pi: 2 ** 50,
    Ei: 2 ** 60,
  }
  const factor = /^[eE][+-]?\d+$/.test(suffix) ? 10 ** Number(suffix.slice(1)) : factors[suffix]
  const amount = Number(match[1]) * factor
  if (!Number.isFinite(amount) || amount < 0) return undefined
  return key === 'memory' ? amount / 2 ** 30 : amount
}

export const betterResourceQuantity = (key: string, value?: number, withUnit?: boolean): string => {
  // 保留整数部分，四舍五入
  if (value === undefined) {
    return ''
  }

  switch (key) {
    case 'cpu':
      return withUnit ? `${Math.round(value)}C` : `${Math.round(value)}`
    case 'memory':
      if (value > 1024) {
        return withUnit ? `${Math.round(value / 1024)}Ti` : `${Math.round(value / 1024)}`
      }
      return withUnit ? `${Math.round(value)}Gi` : `${Math.round(value)}`
    default:
      return `${value}`
  }
}

export const convertResourceToKResource = (key: string, value?: number): string => {
  // key is cpu or memory or others
  switch (key) {
    case 'cpu':
      return `${value}`
    case 'memory':
      // "Ki", "Mi", "Gi" "Ti" => "Gi"
      return `${value}Gi`
    default:
      return `${value}`
  }
}

export const convertToResources = (resources?: V1ResourceList): Resources => {
  // if resource.cpu is string, parse to int
  // if resource.cpu is number, keep it
  if (!resources) {
    return {
      cpu: 0,
      memory: 0,
      others: {},
    }
  }
  const cpu = convertKResourceToResource('cpu', resources.cpu)
  const memory = convertKResourceToResource('memory', resources.memory)

  const others = resources
  delete others.cpu
  delete others.memory

  return {
    cpu,
    memory,
    others,
  }
}

export const convertToK8sResources = (resources: Resources): V1ResourceList => {
  const cpu = resources.cpu !== undefined && resources.cpu > -1 ? `${resources.cpu}` : undefined
  const memory =
    resources.memory !== undefined && resources.memory > -1 ? `${resources.memory}Gi` : undefined

  const k8sResource: V1ResourceList = resources.others ?? {}

  if (cpu !== undefined) {
    k8sResource['cpu'] = cpu
  }

  if (memory !== undefined) {
    k8sResource['memory'] = memory
  }

  return k8sResource
}

export const hasNvidiaGPU = (resources: V1ResourceList): boolean => {
  // key is start with nvidia.com/, means it's a gpu resource
  return Object.keys(resources ?? {}).some((key) => key.startsWith('nvidia.com/'))
}
