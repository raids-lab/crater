/**
 * Copyright 2026 The Crater Project Team, RAIDS-Lab
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
import type { ZodNumber } from 'zod'

import { resourceSchema, taskSchema } from '@/utils/form'

import type { AgentFormFieldDescriptor } from './agent-context'

export function numberFieldConstraints(
  schema: ZodNumber,
  unit: string
): NonNullable<AgentFormFieldDescriptor['constraints']> {
  return {
    minimum: schema.minValue ?? undefined,
    maximum: schema.maxValue ?? undefined,
    integer: schema.isInt,
    unit,
  }
}

// The page and Agent use the same help keys and numeric form schemas.
export const jobFormGuidance = {
  replicas: {
    usageGuide: 'craterAgent.fieldGuide.replicas',
    constraints: numberFieldConstraints(taskSchema.shape.replicas, 'craterAgent.fieldGuide.pods'),
  },
  cpu: {
    usageGuide: 'craterAgent.fieldGuide.perPod',
    constraints: numberFieldConstraints(resourceSchema.shape.cpu, 'craterAgent.fieldGuide.cores'),
  },
  memory: {
    usageGuide: 'craterAgent.fieldGuide.perPod',
    constraints: numberFieldConstraints(resourceSchema.shape.memory, 'GiB'),
  },
  gpuCount: {
    usageGuide: 'craterAgent.fieldGuide.perPod',
    constraints: numberFieldConstraints(
      resourceSchema.shape.gpu.innerType().shape.count,
      'craterAgent.fieldGuide.cards'
    ),
    dependencies: 'craterAgent.fieldGuide.gpuCountDependency',
  },
  gpuModel: {
    usageGuide: 'craterAgent.fieldGuide.gpuModel',
    dependencies: 'craterAgent.gpuDependenciesReset',
  },
  image: {
    usageGuide: 'craterAgent.fieldGuide.image',
  },
  shell: {
    usageGuide: 'craterAgent.fieldGuide.shell',
  },
  command: {
    usageGuide: 'craterAgent.fieldGuide.command',
    examples: ['python train.py'],
  },
  parallelCommand: {
    usageGuide: 'craterAgent.fieldGuide.parallelCommand',
    examples: ['python train.py'],
  },
  workingDir: {
    usageGuide: 'craterAgent.fieldGuide.workingDir',
  },
  mounts: {
    usageGuide: 'craterAgent.fieldGuide.mounts',
    examples: ['user/projects → /workspace', 'account/shared → /shared'],
    constraints: { format: 'craterAgent.fieldGuide.mountPath' },
  },
  nodes: {
    usageGuide: 'craterAgent.fieldGuide.nodes',
    dependencies: 'craterAgent.fieldGuide.nodeDependency',
  },
  environment: {
    usageGuide: 'craterAgent.fieldGuide.environment',
    examples: ['PYTHONUNBUFFERED=1', 'NCCL_DEBUG=WARN'],
  },
} as const

export const singleJobShellOptions = [
  { value: '/crater-start.sh', shell: 'bash', identity: 'taskUser' },
  { value: 'bash', shell: 'bash', identity: 'root' },
  { value: 'sh', shell: 'sh', identity: 'root' },
] as const

export const jobTensorboardLogDirField = {
  path: 'tensorboardLogDir',
  label: 'tensorboard.jobForm.logDirLabel',
  valueType: 'string',
  includeCurrentValue: true,
  usageGuide: 'craterAgent.fieldGuide.tensorboardLogDir',
  constraints: { format: 'tensorboard.jobForm.absolutePath' },
} as const
