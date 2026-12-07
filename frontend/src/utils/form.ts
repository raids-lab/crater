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
import i18n from 'i18next'
import { z } from 'zod'

import { MetadataFormType } from '@/components/form/types'

import { NodeSelectorRequirement } from '@/services/api/vcjob'

import { V1ResourceList } from './resource'

export const jobNameSchema = z
  .string()
  .min(1, {
    message: '作业名称不能为空',
  })
  .max(40, {
    message: '作业名称最多包含 40 个字符',
  })

export const resourceSchema = z.object({
  cpu: z.number().int().min(0, {
    message: 'CPU 核数不能小于 0',
  }),
  memory: z.number().int().min(0, {
    message: '内存大小不能小于 0',
  }),
  gpu: z
    .object({
      count: z.number().int().min(0, {
        message: '指定的 GPU 卡数不能小于 0',
      }),
      model: z.string().optional(),
    })
    .refine(
      (gpu) => {
        // If a is not null, then b must not be null
        return gpu.count === 0 || (gpu.count > 0 && gpu.model !== null && gpu.model !== undefined)
      },
      {
        message: '加速卡型号不能为空',
        path: ['model'], // The path for the error message
      }
    ),
  network: z
    .object({
      enabled: z.boolean().default(false),
      model: z.string().optional(),
    })
    .refine(
      (rdma) => {
        // If a is not null, then b must not be null
        return !rdma.enabled || (rdma.enabled && rdma.model !== null && rdma.model !== undefined)
      },
      {
        message: 'RDMA 型号不能为空',
        path: ['model'], // The path for the error message
      }
    ),
  vgpu: z.object({
    enabled: z.boolean().default(false),
    models: z
      .array(
        z.object({
          label: z.string().min(1, {
            message: 'vGPU 模型名称不能为空',
          }),
          value: z.number().int().min(0, {
            message: 'vGPU 数量不能小于 0',
          }),
        })
      )
      .optional(),
  }),
})

export type ResourceSchema = z.infer<typeof resourceSchema>

export const defaultResource: ResourceSchema = {
  cpu: 1,
  memory: 2,
  gpu: {
    count: 0,
  },
  network: {
    enabled: false,
  },
  vgpu: {
    enabled: false,
  },
}

export const taskSchema = z.object({
  taskName: z.string().min(1, {
    message: '任务名称不能为空',
  }),
  replicas: z.number().int().min(1, {
    message: '副本数不能小于 1',
  }),
  resource: resourceSchema.required(),
  image: z.object({
    imageLink: z.string().min(1, {
      message: '容器镜像不能为空',
    }),
    archs: z.array(z.string()).default([]),
  }),
  shell: z.string().optional(),
  command: z.string().optional(),
  workingDir: z.string().optional(),
  ports: z.array(
    z.object({
      name: z.string().min(1, {
        message: '端口名称不能为空',
      }),
      port: z.number().int(),
    })
  ),
})

export type TaskSchema = z.infer<typeof taskSchema>

export enum VolumeMountType {
  FileType = 1,
  DataType,
}

export const volumeMountsSchema = z
  .array(
    z.object({
      type: z.number().int(),
      subPath: z.string().min(1, {
        message: '挂载源不能为空',
      }),
      datasetID: z.number().int().nonnegative().optional(),
      mountPath: z
        .string()
        .min(1, {
          message: '挂载到容器中的路径不能为空',
        })
        .refine((value) => value.startsWith('/'), {
          message: '路径需以单个斜杠 `/` 开头',
        })
        .refine((value) => !value.includes('..'), {
          message: '禁止使用相对路径 `..`',
        })
        .refine((value) => !value.includes('//'), {
          message: '避免使用多个连续的斜杠 `//`',
        })
        .refine((value) => value !== '/', {
          message: '禁止挂载到根目录 `/`',
        }),
    })
  )
  .superRefine((mounts, ctx) => {
    const indicesByPath = new Map<string, number[]>()
    mounts.forEach((mount, index) => {
      // Treat trailing slashes and /./ as the same container mount point.
      const path =
        '/' +
        mount.mountPath
          .split('/')
          .filter((part) => part && part !== '.')
          .join('/')
      if (path === '/') return
      const indices = indicesByPath.get(path) ?? []
      indices.push(index)
      indicesByPath.set(path, indices)
    })
    for (const [path, indices] of indicesByPath) {
      if (indices.length < 2) continue
      for (const index of indices) {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          path: [index, 'mountPath'],
          message: i18n.t('mountSelection.duplicateMountPoint', { path }),
        })
      }
    }
  })

export type VolumeMountsSchema = z.infer<typeof volumeMountsSchema>

export const envsSchema = z.array(
  z.object({
    name: z.string().min(1, {
      message: '环境变量名不能为空',
    }),
    value: z.string().min(1, {
      message: '环境变量值不能为空',
    }),
  })
)

export type EnvsSchema = z.infer<typeof envsSchema>

export const forwardsSchema = z.array(
  z.object({
    name: z
      .string()
      .min(1)
      .max(20)
      .regex(/^[a-z]+$/, {
        message: '只能包含小写字母',
      }),
    port: z.number().int().positive(),
  })
)

export type ForwardsSchema = z.infer<typeof forwardsSchema>

export const NodeSelectorMode = {
  Include: 'include',
  Exclude: 'exclude',
} as const

export type NodeSelectorMode = (typeof NodeSelectorMode)[keyof typeof NodeSelectorMode]

export const nodeSelectorSchema = z
  .object({
    enable: z.boolean(),
    mode: z
      .enum([NodeSelectorMode.Include, NodeSelectorMode.Exclude])
      .default(NodeSelectorMode.Include),
    nodes: z.array(z.string()).optional(),
  })
  .refine(
    (nodeSelector) => {
      return !nodeSelector.enable || (nodeSelector.nodes ?? []).some((node) => node.trim() !== '')
    },
    {
      message: '请选择工作节点',
      path: ['nodes'],
    }
  )

export type NodeSelectorSchema = z.infer<typeof nodeSelectorSchema>

// buildNodeSelectors converts the node-control form value into a k8s hostname
// affinity selector. Include mode is a whitelist; exclude mode is a blacklist.
export const buildNodeSelectors = (
  nodeSelector: NodeSelectorSchema
): NodeSelectorRequirement[] | undefined => {
  if (!nodeSelector.enable) {
    return undefined
  }

  const nodes = Array.from(
    new Set((nodeSelector.nodes ?? []).map((node) => node.trim()).filter(Boolean))
  )
  if (nodes.length === 0) {
    return undefined
  }

  return [
    {
      key: 'kubernetes.io/hostname',
      operator: nodeSelector.mode === NodeSelectorMode.Exclude ? 'NotIn' : 'In',
      values: nodes,
    },
  ]
}

export interface JobSubmitJson<T> {
  version: string
  type: string
  data: T
}

// exportToJsonFile convert T to JSON and save it to file and download it.
export const exportToJsonFile = (data: JobSubmitJson<unknown>, filename = 'data.json') => {
  const json = JSON.stringify(data, null, 2)
  const blob = new Blob([json], { type: 'application/json' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  a.click()
  URL.revokeObjectURL(url)
}

export const exportToJsonString = (metadata: MetadataFormType, data: unknown): string => {
  const jobInfo: JobSubmitJson<unknown> = {
    version: metadata.version,
    type: metadata.type,
    data,
  }
  return JSON.stringify(jobInfo, null, 2)
}

const getImportErrorMessage = (error: unknown) => {
  return error instanceof Error ? error.message : String(error)
}

const importFromJobSubmitJson = <T>(
  metadata: MetadataFormType,
  jobInfo: JobSubmitJson<unknown>
): T => {
  if (jobInfo.type !== metadata.type) {
    throw new Error(
      `当前配置类型为 ${metadata.type}，导入配置类型为 ${jobInfo.type}，无法导入，请手动创建新配置`
    )
  }

  let version = jobInfo.version
  let data = jobInfo.data
  const visitedVersions = new Set<string>()

  while (version !== metadata.version) {
    const migration = metadata.migrations?.[version]
    if (!migration) {
      throw new Error(
        `当前配置版本为 ${metadata.version}，导入配置版本为 ${jobInfo.version}，迁移到版本 ${version} 时缺少迁移函数，无法导入，请手动创建新配置`
      )
    }
    if (visitedVersions.has(version) || migration.to === version) {
      throw new Error(`配置版本 ${version} 的迁移链存在循环，无法导入`)
    }

    visitedVersions.add(version)
    try {
      data = migration.migrate(data)
    } catch (error) {
      throw new Error(
        `配置版本 ${version} 迁移到 ${migration.to} 失败：${getImportErrorMessage(error)}`
      )
    }
    version = migration.to
  }

  return (metadata.normalizeImportedData ? metadata.normalizeImportedData(data) : data) as T
}

// usage: importFromJsonFile<FormData>(metadata, file)
export const importFromJsonFile = async <T>(
  metadata: MetadataFormType,
  file?: File
): Promise<T> => {
  if (!file) {
    throw new Error('无效的配置文件')
  }
  const text = await file.text()
  const jobInfo = JSON.parse(text) as JobSubmitJson<unknown>
  return importFromJobSubmitJson<T>(metadata, jobInfo)
}

export const importFromJsonString = <T>(metadata: MetadataFormType, text: string): T => {
  const jobInfo = JSON.parse(text) as JobSubmitJson<unknown>
  return importFromJobSubmitJson<T>(metadata, jobInfo)
}

// 简化的镜像字段兼容性处理函数
// 直接处理传入的镜像字段引用，避免复杂的路径递归
export const ensureImageCompatibility = (
  imageField: unknown
): { imageLink: string; archs: string[] } | unknown => {
  // 如果镜像字段是字符串（旧格式），转换为新格式
  if (typeof imageField === 'string') {
    return {
      imageLink: imageField,
      archs: ['linux/amd64'],
    }
  }

  // 如果是对象但缺少 archs 字段，添加默认值
  if (
    typeof imageField === 'object' &&
    imageField !== null &&
    'imageLink' in imageField &&
    !('archs' in imageField)
  ) {
    return {
      ...imageField,
      archs: ['linux/amd64'],
    }
  }

  // 已经是正确格式或者不是镜像对象，直接返回
  return imageField
}

export function requestedAccelerators(resource: ResourceSchema) {
  const { gpu, network, vgpu } = resource
  const hasGPU = Boolean(gpu.model) && gpu.count > 0
  return {
    gpu: hasGPU ? gpu : undefined,
    rdma: hasGPU && network.enabled ? network.model || undefined : undefined,
    vgpu: hasGPU && vgpu.enabled && vgpu.models?.length ? vgpu.models : undefined,
  }
}

export const convertToResourceList = (resource: ResourceSchema): Record<string, string> => {
  const { gpu, rdma, vgpu } = requestedAccelerators(resource)
  const k8sResource: Record<string, string> = {
    cpu: `${resource.cpu}`,
    memory: `${resource.memory}Gi`,
  }
  if (rdma) k8sResource[rdma] = '1'
  vgpu?.forEach(({ label, value }) => {
    k8sResource[label] = `${value}`
  })
  if (gpu?.model) k8sResource[gpu.model] = `${gpu.count}`
  return k8sResource
}

export function convertToTaskRequest(task: TaskSchema) {
  const { taskName, replicas, resource, image, command, workingDir, ports } = task
  return {
    name: taskName,
    replicas,
    resource: convertToResourceList(resource),
    image,
    command,
    workingDir,
    ports,
  }
}

// Selecting a different accelerator also clears options tied to the old model.
export const gpuDependentDefaults = {
  'network.enabled': false,
  'network.model': '',
  'vgpu.enabled': false,
  'vgpu.models': [],
} as const

const multiplyQuantity = (val: string, factor: number): string => {
  const match = val.match(/^([0-9]*\.?[0-9]+)(.*)$/)
  if (!match) return val
  return `${parseFloat(match[1]) * factor}${match[2]}`
}

const addQuantities = (a: string, b: string): string => {
  const matchA = a.match(/^([0-9]*\.?[0-9]+)(.*)$/)
  const matchB = b.match(/^([0-9]*\.?[0-9]+)(.*)$/)
  if (!matchA || !matchB) return a
  // Guard: units must match for valid addition (guaranteed by convertToResourceList)
  if (matchA[2] !== matchB[2]) return a
  return `${parseFloat(matchA[1]) + parseFloat(matchB[1])}${matchA[2]}`
}

/** 聚合多组 task 资源（每组乘以 replicas 后求和），用于多任务作业的资源限额检查 */
export const aggregateResourceLists = (
  tasks: { resources: V1ResourceList; replicas: number }[]
): Record<string, string> => {
  const result: Record<string, string> = {}
  for (const { resources, replicas } of tasks) {
    if (!resources) continue
    for (const [key, val] of Object.entries(resources)) {
      const scaled = multiplyQuantity(val, replicas)
      result[key] = result[key] ? addQuantities(result[key], scaled) : scaled
    }
  }
  return result
}
