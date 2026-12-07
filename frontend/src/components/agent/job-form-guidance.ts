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

const jobTensorboardLogDirField = {
  path: 'tensorboardLogDir',
  label: 'tensorboard.jobForm.logDirLabel',
  valueType: 'string',
  includeCurrentValue: true,
  usageGuide: 'craterAgent.fieldGuide.tensorboardLogDir',
  constraints: { format: 'tensorboard.jobForm.absolutePath' },
} as const

type JobFieldHelp = Pick<
  AgentFormFieldDescriptor,
  'description' | 'usageGuide' | 'examples' | 'constraints' | 'dependencies'
>

function jobField<const T extends string>(
  path: T,
  label: string,
  valueType: AgentFormFieldDescriptor['valueType'],
  help?: JobFieldHelp
) {
  const includeCurrentValue = !['script', 'env-array', 'forward-array'].includes(valueType)
  return {
    path,
    label: `craterAgent.formFields.${label}`,
    valueType,
    ...(includeCurrentValue ? { includeCurrentValue } : {}),
    ...help,
  }
}

const jobNameField = jobField('jobName', 'jobName', 'string')

const storageAndAlertFields = [
  jobField('volumeMounts', 'volumeMounts', 'volume-mount-array', jobFormGuidance.mounts),
  jobField('forwards', 'portForwarding', 'forward-array'),
  jobField('alertEnabled', 'alerts', 'boolean'),
] as const
const cpuPinningField = jobField('cpuPinningEnabled', 'cpuPinning', 'boolean')

const nodeAndEnvironmentFields = [
  jobField('nodeSelector.enable', 'restrictNodes', 'boolean'),
  jobField('nodeSelector.mode', 'nodeMode', 'string'),
  jobField('nodeSelector.nodes', 'nodes', 'string-array', jobFormGuidance.nodes),
  jobField('envs', 'environmentVariables', 'env-array', {
    ...jobFormGuidance.environment,
    description: 'Adds or updates ordinary variables by name; existing variables are preserved.',
  }),
  jobTensorboardLogDirField,
] as const

function taskResources<const T extends 'task' | 'ps' | 'worker'>(
  task: T,
  role?: 'ps' | 'master' | 'worker'
) {
  return [
    jobField(
      `${task}.image.imageLink`,
      role ? `${role}Image` : 'image',
      'string',
      jobFormGuidance.image
    ),
    jobField(`${task}.resource.cpu`, role ? `${role}Cpu` : 'cpu', 'number', jobFormGuidance.cpu),
    jobField(
      `${task}.resource.memory`,
      role ? `${role}Memory` : 'memory',
      'number',
      jobFormGuidance.memory
    ),
  ] as const
}

function taskAccelerator<const T extends 'task' | 'ps' | 'worker'>(task: T) {
  return [
    jobField(
      `${task}.resource.gpu.count`,
      task === 'worker' ? 'workerAcceleratorCount' : 'acceleratorCount',
      'number',
      jobFormGuidance.gpuCount
    ),
    jobField(
      `${task}.resource.gpu.model`,
      task === 'worker' ? 'workerAcceleratorModel' : 'acceleratorModel',
      'string',
      jobFormGuidance.gpuModel
    ),
  ] as const
}

const singleTaskFields = [jobNameField, ...taskResources('task'), ...taskAccelerator('task')]
const interactiveTaskFields = [
  ...singleTaskFields,
  jobField('task.resource.network.enabled', 'enableRDMA', 'boolean'),
  jobField('task.resource.network.model', 'rdmaModel', 'string'),
  ...storageAndAlertFields,
] as const

export const jupyterJobFormFields = [
  ...interactiveTaskFields,
  cpuPinningField,
  ...nodeAndEnvironmentFields,
] as const

export const webideJobFormFields = [...interactiveTaskFields, ...nodeAndEnvironmentFields] as const

export const singleJobFormFields = [
  ...singleTaskFields,
  jobField('task.shell', 'shell', 'string', jobFormGuidance.shell),
  jobField('task.command', 'command', 'script', jobFormGuidance.command),
  jobField('task.workingDir', 'workingDirectory', 'string', jobFormGuidance.workingDir),
  ...storageAndAlertFields,
  cpuPinningField,
  ...nodeAndEnvironmentFields,
] as const

function distributedTaskFields<const T extends 'ps' | 'worker'>(
  task: T,
  role: 'ps' | 'master' | 'worker',
  accelerator: boolean
) {
  return [
    jobField(`${task}.replicas`, `${role}Replicas`, 'number', jobFormGuidance.replicas),
    ...taskResources(task, role),
    ...(accelerator ? taskAccelerator(task) : []),
    jobField(`${task}.command`, `${role}Command`, 'script', jobFormGuidance.parallelCommand),
    jobField(`${task}.workingDir`, 'workingDirectory', 'string', jobFormGuidance.workingDir),
  ] as const
}

const workerFields = distributedTaskFields('worker', 'worker', true)

export const pytorchJobFormFields = [
  jobNameField,
  ...distributedTaskFields('ps', 'master', true),
  ...workerFields,
  ...storageAndAlertFields,
  ...nodeAndEnvironmentFields,
] as const

export const tensorflowJobFormFields = [
  jobNameField,
  ...distributedTaskFields('ps', 'ps', false),
  ...workerFields,
  ...storageAndAlertFields,
  ...nodeAndEnvironmentFields,
] as const
