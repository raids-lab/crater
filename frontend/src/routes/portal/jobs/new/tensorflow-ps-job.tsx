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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { useRouter } from '@tanstack/react-router'
import { t } from 'i18next'
import { useAtomValue } from 'jotai'
import { HammerIcon, LayoutGridIcon, PickaxeIcon } from 'lucide-react'
import { CirclePlusIcon, XIcon } from 'lucide-react'
import { useState } from 'react'
import { useFieldArray, useForm } from 'react-hook-form'
import { toast } from 'sonner'
import { z } from 'zod'

import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader } from '@/components/ui/card'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'

import { AgentActionButton } from '@/components/agent/agent-action-button'
import { agentFormCapabilities } from '@/components/agent/form-capabilities'
import { jobFormGuidance, jobTensorboardLogDirField } from '@/components/agent/job-form-guidance'
import {
  defineAgentFormFields,
  useAgentFormCapability,
} from '@/components/agent/use-agent-form-capability'
import { useAgentJobSubmission } from '@/components/agent/use-agent-job-submission'
import { VolumeMountsCard } from '@/components/form/data-mount-form-field'
import { EnvFormCard } from '@/components/form/env-form-field'
import FormExportButton from '@/components/form/form-export-button'
import FormImportButton from '@/components/form/form-import-button'
import FormLabelMust from '@/components/form/form-label-must'
import { ImageFormField } from '@/components/form/image-form-field'
import { OtherOptionsFormCard } from '@/components/form/other-options-form-field'
import { ResourceFormFields } from '@/components/form/resource-form-field'
import { TemplateInfo } from '@/components/form/template-info'
import { TensorboardLogDirFormField } from '@/components/form/tensorboard-log-dir-form-field'
import { MetadataFormTensorflow } from '@/components/form/types'
import { CreateBillingBlockDialog } from '@/components/job/create-billing-block-dialog'
import { JobSubmitButton } from '@/components/job/job-submit-button'
import { publishValidateSearch } from '@/components/job/publish'
import { PublishConfigForm } from '@/components/job/publish'
import CardTitle from '@/components/label/card-title'
import PageTitle from '@/components/layout/page-title'

import { apiTensorflowCreate } from '@/services/api/vcjob'

import { useJobCreateBillingBlockDialog } from '@/hooks/use-job-create-billing-block'

import {
  NodeSelectorMode,
  VolumeMountType,
  buildNodeSelectors,
  convertToResourceList,
  defaultResource,
  ensureImageCompatibility,
  envsSchema,
  exportToJsonString,
  forwardsSchema,
  nodeSelectorSchema,
  taskSchema,
  volumeMountsSchema,
} from '@/utils/form'
import { atomUserInfo } from '@/utils/store'
import { getDefaultTensorboardLogDir, withTensorboardLogDirEnv } from '@/utils/tensorboard'
import { showErrorToast } from '@/utils/toast'

export const Route = createFileRoute('/portal/jobs/new/tensorflow-ps-job')({
  validateSearch: publishValidateSearch,
  component: RouteComponent,
  loader: () => {
    return {
      crumb: t('jobs.new.tensorflowPSJob'),
    }
  },
})

const markdown = `# Env User Guidance

## Background
**Env Plugin** is designed for business that a pod should be aware of its index in the task such as [MPI](https://www.open-mpi.org/) and [TensorFlow](https://tensorflow.google.cn/). The indices will be registered as **environment variables** automatically when the Volcano job is created. For example, a tensorflow job consists of *1* ps and *2* workers. And each worker maps to a slice of raw data. In order to make the workers be aware of its target slice, they get their index in the environment variables.

## Key Points
* The index keys of the environment variables are \`VK_TASK_INDEX\` and \`VC_TASK_INDEX\`, they have the same value.
* The value of the indices is a number which ranges from \`0\` to \`length - 1\`. The \`length\` equals to the number of replicas 
of the task. It is also the index of the pod in the task. 

## Examples
\`\`\`yaml
apiVersion: batch.volcano.sh/v1alpha1
kind: Job
metadata:
  name: tensorflow-dist-mnist
spec:
  minAvailable: 3
  schedulerName: volcano
  plugins:
    env: []   ## Env plugin register, note that no values are needed in the array.
    svc: []
  policies:
    - event: PodEvicted
      action: RestartJob
  queue: default
  tasks:
    - replicas: 1
      name: ps
      template:
        spec:
          containers:
            - command:
                - sh
                - -c
                - |
                  PS_HOST=\`cat /etc/volcano/ps.host | sed 's/$/&:2222/g' | sed 's/^/"/;s/$/"/' | tr "\\n" ","\`;
                  WORKER_HOST=\`cat /etc/volcano/worker.host | sed 's/$/&:2222/g' | sed 's/^/"/;s/$/"/' | tr "\\n" ","\`;
                  export TF_CONFIG={\\"cluster\\":{\\"ps\\":[\\\${PS_HOST}],\\"worker\\":[\\\${WORKER_HOST}]},\\"task\\":{\\"type\\":\\"ps\\",\\"index\\":\\\${VK_TASK_INDEX}},\\"environment\\":\\"cloud\\"};   ## Get the index from the environment variable and configure it in the TF job.
                  python /var/tf_dist_mnist/dist_mnist.py
              image: volcanosh/dist-mnist-tf-example:0.0.1
              name: tensorflow
              ports:
                - containerPort: 2222
                  name: tfjob-port
              resources: {}
          restartPolicy: Never
    - replicas: 2
      name: worker
      policies:
        - event: TaskCompleted
          action: CompleteJob
      template:
        spec:
          containers:
            - command:
                - sh
                - -c
                - |
                  PS_HOST=\`cat /etc/volcano/ps.host | sed 's/$/&:2222/g' | sed 's/^/"/;s/$/"/' | tr "\\n" ","\`;
                  WORKER_HOST=\`cat /etc/volcano/worker.host | sed 's/$/&:2222/g' | sed 's/^/"/;s/$/"/' | tr "\\n" ","\`;
                  export TF_CONFIG={\\"cluster\\":{\\"ps\\":[\\\${PS_HOST}],\\"worker\\":[\\\${WORKER_HOST}]},\\"task\\":{\\"type\\":\\"worker\\",\\"index\\":\\\${VK_TASK_INDEX}},\\"environment\\":\\"cloud\\"};
                  python /var/tf_dist_mnist/dist_mnist.py
              image: volcanosh/dist-mnist-tf-example:0.0.1
              name: tensorflow
              ports:
                - containerPort: 2222
                  name: tfjob-port
              resources: {}
          restartPolicy: Never
\`\`\`
Note:
* When config env plugin in the tensorflow job above, all the pods will have 2 environment variables \`VK_TASK_INDEX\` and 
\`VC_TASK_INDEX\`. The environment variables registered in the \`ps\` pod are as follows.
\`\`\`bash
[root@tensorflow-dist-mnist-ps-0 /] env | grep TASK_INDEX
VK_TASK_INDEX=0
VC_TASK_INDEX=0
\`\`\`
* Considering the 2 workers, you will get that their names are \`tensorflow-dist-mnist-worker-0\` and
\`tensorflow-dist-mnist-worker-1\`. And the corresponding values of the index environment variables are \`0\` and \`1\`.
\`\`\`bash
[root@tensorflow-dist-mnist-worker-0 /] env | grep TASK_INDEX
VK_TASK_INDEX=0
VC_TASK_INDEX=0
\`\`\`
\`\`\`bash
[root@tensorflow-dist-mnist-worker-1 /] env | grep TASK_INDEX
VK_TASK_INDEX=1
VC_TASK_INDEX=1
\`\`\`
## Note
* Because of historical reasons, environment variables \`VK_TASK_INDEX\` and \`VC_TASK_INDEX\` both exist, \`VK_TASK_INDEX\` will
be **deprecated** in the future releases.
* No value are needed when register env plugin in the volcano job.

## TensorBoard

${t('tensorboard.tensorflowPSJob.compatibilityMarkdown')}

## 以普通用户运行

自定义作业默认以 \`root\` 用户运行，这种情况下，由于 Jupyter 交互式作业默认以普通用户运行，可能会导致权限问题。

为了帮助您以普通用户运行自定义作业，我们在容器内注入了 \`/crater-start.sh\` 脚本，您可以通过以下方式使用：

### 方法1：直接执行命令
在批处理命令前加上脚本调用：
\`\`\`bash
/crater-start.sh python your_script.py
\`\`\`

### 方法2：多步骤执行
执行脚本后，指定以普通用户权限运行命令，若直接执行命令，则仍以root权限执行：
\`\`\`bash
/crater-start.sh
su - \${NB_USER} -c 'your_command_1'
su - \${NB_USER} -c 'your_command_2'
...
\`\`\`

## RDMA

如果需要使用 RDMA，请先申请 GPU，之后在作业配置中启用 RDMA 选项。

启用后，CPU 和内存限制将被忽略。请注意，RDMA 资源配置必须在所有角色中保持一致。

相关文档有待补充。
`

const formSchema = z.object({
  sysAdminEnabled: z.boolean().default(false),
  jobName: z
    .string()
    .min(1, {
      message: '作业名称不能为空',
    })
    .max(40, {
      message: '作业名称最多包含 40 个字符',
    }),
  ps: taskSchema,
  worker: taskSchema,
  tensorboardLogDir: z
    .string()
    .refine((value) => value === '' || value.startsWith('/'), t('tensorboard.jobForm.absolutePath'))
    .optional(),
  envs: envsSchema,
  volumeMounts: volumeMountsSchema,
  alertEnabled: z.boolean().default(false),
  nodeSelector: nodeSelectorSchema,
  forwards: forwardsSchema,
})

type FormSchema = z.infer<typeof formSchema>

const agentFields = defineAgentFormFields<FormSchema>()([
  {
    path: 'jobName',
    label: 'craterAgent.formFields.jobName',
    valueType: 'string',
    includeCurrentValue: true,
  },
  {
    path: 'ps.replicas',
    ...jobFormGuidance.replicas,
    label: 'craterAgent.formFields.psReplicas',
    valueType: 'number',
    includeCurrentValue: true,
  },
  {
    path: 'ps.image.imageLink',
    ...jobFormGuidance.image,
    label: 'craterAgent.formFields.psImage',
    valueType: 'string',
    includeCurrentValue: true,
  },
  {
    path: 'ps.resource.cpu',
    ...jobFormGuidance.cpu,
    label: 'craterAgent.formFields.psCpu',
    valueType: 'number',
    includeCurrentValue: true,
  },
  {
    path: 'ps.resource.memory',
    ...jobFormGuidance.memory,
    label: 'craterAgent.formFields.psMemory',
    valueType: 'number',
    includeCurrentValue: true,
  },
  {
    path: 'ps.command',
    ...jobFormGuidance.parallelCommand,
    label: 'craterAgent.formFields.psCommand',
    valueType: 'script',
  },
  {
    path: 'ps.workingDir',
    ...jobFormGuidance.workingDir,
    label: 'craterAgent.formFields.workingDirectory',
    valueType: 'string',
    includeCurrentValue: true,
  },
  {
    path: 'worker.replicas',
    ...jobFormGuidance.replicas,
    label: 'craterAgent.formFields.workerReplicas',
    valueType: 'number',
    includeCurrentValue: true,
  },
  {
    path: 'worker.image.imageLink',
    ...jobFormGuidance.image,
    label: 'craterAgent.formFields.workerImage',
    valueType: 'string',
    includeCurrentValue: true,
  },
  {
    path: 'worker.resource.cpu',
    ...jobFormGuidance.cpu,
    label: 'craterAgent.formFields.workerCpu',
    valueType: 'number',
    includeCurrentValue: true,
  },
  {
    path: 'worker.resource.memory',
    ...jobFormGuidance.memory,
    label: 'craterAgent.formFields.workerMemory',
    valueType: 'number',
    includeCurrentValue: true,
  },
  {
    path: 'worker.resource.gpu.count',
    ...jobFormGuidance.gpuCount,
    label: 'craterAgent.formFields.workerAcceleratorCount',
    valueType: 'number',
    includeCurrentValue: true,
  },
  {
    path: 'worker.resource.gpu.model',
    ...jobFormGuidance.gpuModel,
    label: 'craterAgent.formFields.workerAcceleratorModel',
    valueType: 'string',
    includeCurrentValue: true,
  },
  {
    path: 'worker.command',
    ...jobFormGuidance.parallelCommand,
    label: 'craterAgent.formFields.workerCommand',
    valueType: 'script',
  },
  {
    path: 'worker.workingDir',
    ...jobFormGuidance.workingDir,
    label: 'craterAgent.formFields.workingDirectory',
    valueType: 'string',
    includeCurrentValue: true,
  },
  {
    path: 'volumeMounts',
    ...jobFormGuidance.mounts,
    label: 'craterAgent.formFields.volumeMounts',
    valueType: 'volume-mount-array',
    includeCurrentValue: true,
  },
  { path: 'forwards', label: 'craterAgent.formFields.portForwarding', valueType: 'forward-array' },
  {
    path: 'alertEnabled',
    label: 'craterAgent.formFields.alerts',
    valueType: 'boolean',
    includeCurrentValue: true,
  },
  {
    path: 'nodeSelector.enable',
    label: 'craterAgent.formFields.restrictNodes',
    valueType: 'boolean',
    includeCurrentValue: true,
  },
  {
    path: 'nodeSelector.mode',
    label: 'craterAgent.formFields.nodeMode',
    valueType: 'string',
    includeCurrentValue: true,
  },
  {
    path: 'nodeSelector.nodes',
    ...jobFormGuidance.nodes,
    label: 'craterAgent.formFields.nodes',
    valueType: 'string-array',
    includeCurrentValue: true,
  },
  {
    path: 'envs',
    ...jobFormGuidance.environment,
    label: 'craterAgent.formFields.environmentVariables',
    valueType: 'env-array',
    description: 'Adds or updates ordinary variables by name; existing variables are preserved.',
  },
  jobTensorboardLogDirField,
])

const dataProcessor = (data: FormSchema) => {
  // 处理镜像字段兼容性
  data.ps.image = ensureImageCompatibility(data.ps.image) as {
    imageLink: string
    archs: string[]
  }
  data.worker.image = ensureImageCompatibility(data.worker.image) as {
    imageLink: string
    archs: string[]
  }

  // Convert forwards to a format suitable for the API
  if (data.forwards === undefined || data.forwards === null) {
    data.forwards = []
  }
  if (!data.ps.resource.network) {
    data.ps.resource.network = {
      enabled: false,
      model: undefined,
    }
  }
  if (!data.worker.resource.network) {
    data.worker.resource.network = {
      enabled: false,
      model: undefined,
    }
  }
  if (!data.ps.resource.vgpu) {
    data.ps.resource.vgpu = {
      enabled: false,
    }
  }
  if (!data.worker.resource.vgpu) {
    data.worker.resource.vgpu = {
      enabled: false,
    }
  }
  return data
}

function RouteComponent() {
  const searchParams = Route.useSearch()
  const [envOpen, setEnvOpen] = useState<boolean>(false)
  const [otherOpen, setOtherOpen] = useState<boolean>(false)
  const router = useRouter()
  const queryClient = useQueryClient()
  const user = useAtomValue(atomUserInfo)
  const { billingBlockDialogOpen, setBillingBlockDialogOpen, handleJobCreateError } =
    useJobCreateBillingBlockDialog()

  const { captureJobSubmissionScope, attachCreatedJob } = useAgentJobSubmission()
  const {
    mutate: createTask,
    isPending,
    status,
    error,
  } = useMutation({
    onMutate: captureJobSubmissionScope,
    mutationFn: (values: FormSchema) => {
      const defaultLogDir = getDefaultTensorboardLogDir(`/home/${user?.name ?? ''}`)
      const tensorboardLogDir = values.tensorboardLogDir?.trim() || defaultLogDir

      return apiTensorflowCreate({
        name: values.jobName,
        sysAdminEnabled: values.sysAdminEnabled,
        tasks: [
          {
            name: values.ps.taskName,
            replicas: values.ps.replicas,
            resource: convertToResourceList(values.ps.resource),
            image: values.ps.image,
            command: values.ps.command,
            workingDir: values.ps.workingDir,
            ports: values.ps.ports,
          },
          {
            name: values.worker.taskName,
            replicas: values.worker.replicas,
            resource: convertToResourceList(values.worker.resource),
            image: values.worker.image,
            command: values.worker.command,
            workingDir: values.worker.workingDir,
            ports: values.worker.ports,
          },
        ],
        volumeMounts: values.volumeMounts,
        envs: withTensorboardLogDirEnv(values.envs, tensorboardLogDir),
        alertEnabled: values.alertEnabled,
        selectors: buildNodeSelectors(values.nodeSelector),
        template: exportToJsonString(MetadataFormTensorflow, values),
        forwards: values.forwards,
      })
    },
    onSuccess: async (response, { jobName: taskname }, submissionScope) => {
      attachCreatedJob(response, submissionScope)
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['job'] }),
        queryClient.invalidateQueries({ queryKey: ['aitask', 'stats'] }),
      ])
      toast.success(`作业 ${taskname} 创建成功`)
      router.history.back()
    },
    onError: (error) => {
      if (handleJobCreateError(error)) {
        return
      }
      showErrorToast(error)
    },
  })

  // 1. Define your form.
  const form = useForm<FormSchema>({
    resolver: zodResolver(formSchema),
    defaultValues: {
      jobName: '',
      sysAdminEnabled: false,
      ps: {
        taskName: 'ps',
        replicas: 1,
        resource: defaultResource,
        image: {
          imageLink: '',
          archs: [],
        },
        ports: [],
      },
      worker: {
        taskName: 'worker',
        replicas: 1,
        resource: defaultResource,
        image: {
          imageLink: '',
          archs: [],
        },
        ports: [],
      },
      volumeMounts: [
        {
          type: VolumeMountType.FileType,
          subPath: 'user',
          mountPath: `/home/${user?.name}`,
        },
      ],
      tensorboardLogDir: '',
      envs: [],
      alertEnabled: false,
      nodeSelector: {
        enable: false,
        mode: NodeSelectorMode.Include,
        nodes: [],
      },
      forwards: [],
    },
  })

  const {
    fields: psPortFields,
    append: psPortAppend,
    remove: psPortRemove,
  } = useFieldArray<FormSchema>({
    name: 'ps.ports',
    control: form.control,
  })

  const {
    fields: workerPortFields,
    append: workerPortAppend,
    remove: workerPortRemove,
  } = useFieldArray<FormSchema>({
    name: 'worker.ports',
    control: form.control,
  })

  useAgentFormCapability({
    capability: agentFormCapabilities.tensorflowJob,
    fields: agentFields,
    form,
    submission: { status, error },
  })

  // 2. Define a submit handler.
  const onSubmit = (values: FormSchema) => {
    // Do something with the form values.
    // ✅ This will be type-safe and validated.
    if (isPending) {
      toast.info('请勿重复提交')
      return
    }
    if (
      values.ps.resource.network.enabled !== values.worker.resource.network.enabled ||
      (values.ps.resource.network.enabled &&
        values.ps.resource.network.model !== values.worker.resource.network.model)
    ) {
      form.setError('ps.resource.network.model', {
        type: 'manual',
        message: 'RDMA 资源配置必须在所有角色中保持一致',
      })
      form.setError('worker.resource.network.model', {
        type: 'manual',
        message: 'RDMA 资源配置必须在所有角色中保持一致',
      })
      return
    }
    createTask(values)
  }

  return (
    <>
      <CreateBillingBlockDialog
        open={billingBlockDialogOpen}
        onOpenChange={setBillingBlockDialogOpen}
      />
      <Form {...form}>
        <form
          onSubmit={form.handleSubmit(onSubmit)}
          className="grid flex-1 items-start gap-4 md:gap-x-6 lg:col-span-3 lg:grid-cols-3"
        >
          <PageTitle
            title="TensorFlow PS 作业"
            description="创建基于 Tensorflow 框架的分布式训练任务"
            className="lg:col-span-3"
            tipContent={`版本 ${MetadataFormTensorflow.version}`}
          >
            <div className="items-centor flex w-full flex-wrap justify-start gap-2 sm:w-fit sm:flex-nowrap sm:justify-end sm:gap-3">
              <AgentActionButton
                context={{
                  action: 'assist-form',
                  title: 'TensorFlow PS 作业辅助填写',
                  prompt:
                    '说明参数服务器与 Worker 规模、镜像和命令，Agent 将生成可确认的表单修改建议。',
                  route: agentFormCapabilities.tensorflowJob.route,
                  capabilityId: agentFormCapabilities.tensorflowJob.id,
                }}
              />
              <FormImportButton
                metadata={MetadataFormTensorflow}
                dataProcessor={dataProcessor}
                form={form}
                afterImport={(data) => {
                  if (data.envs.length > 0) {
                    setEnvOpen(true)
                  }
                  if (data.nodeSelector.enable) {
                    setOtherOpen(true)
                  }
                }}
              />
              <FormExportButton metadata={MetadataFormTensorflow} form={form} />
              <PublishConfigForm
                config={MetadataFormTensorflow}
                configform={form}
                fromTemplate={searchParams.fromTemplate}
              />
              <JobSubmitButton isLoading={isPending} />
            </div>
          </PageTitle>

          <div className="flex flex-col gap-6 lg:col-span-2">
            <Card>
              <CardHeader>
                <CardTitle icon={LayoutGridIcon}>基本设置</CardTitle>
              </CardHeader>
              <CardContent className="grid gap-5">
                <FormField
                  control={form.control}
                  name="jobName"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>
                        作业名称
                        <FormLabelMust />
                      </FormLabel>
                      <FormControl>
                        <Input {...field} />
                      </FormControl>
                      <FormDescription>名称可重复，最多包含 40 个字符</FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name="tensorboardLogDir"
                  render={({ field }) => (
                    <TensorboardLogDirFormField
                      defaultPath={getDefaultTensorboardLogDir(
                        `/home/${user?.name ?? '<user>'}`,
                        '<unique-job-name>'
                      )}
                      descriptionKey="tensorboard.tensorflowPSJob.logDirDescription"
                      inputProps={{ ...field, value: field.value ?? '' }}
                    />
                  )}
                />
              </CardContent>
            </Card>
            <Card>
              <CardHeader>
                <CardTitle icon={HammerIcon}>Parameter Server</CardTitle>
              </CardHeader>
              <CardContent className="grid gap-5">
                <FormField
                  control={form.control}
                  name="ps.replicas"
                  render={() => (
                    <FormItem>
                      <FormLabel>
                        副本数
                        <FormLabelMust />
                      </FormLabel>
                      <FormControl>
                        <Input
                          type="number"
                          {...form.register('ps.replicas', {
                            valueAsNumber: true,
                          })}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <ResourceFormFields
                  form={form}
                  cpuPath="ps.resource.cpu"
                  memoryPath="ps.resource.memory"
                  gpuCountPath="ps.resource.gpu.count"
                  gpuModelPath="ps.resource.gpu.model"
                  rdmaPath={{
                    rdmaEnabled: 'ps.resource.network.enabled',
                    rdmaLabel: 'ps.resource.network.model',
                  }}
                  vgpuPath={{
                    vgpuEnabled: 'ps.resource.vgpu.enabled',
                    vgpuModels: 'ps.resource.vgpu.models',
                  }}
                />
                <ImageFormField form={form} name="ps.image" />
                <FormField
                  control={form.control}
                  name="ps.command"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>启动命令</FormLabel>
                      <FormControl>
                        <Textarea {...field} className="h-24 font-mono" />
                      </FormControl>
                      <FormDescription>
                        将覆盖镜像的启动命令，可通过 <span className="font-mono">;</span>{' '}
                        拆分多行命令
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name="ps.workingDir"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>工作目录</FormLabel>
                      <FormControl>
                        <Input {...field} className="font-mono" />
                      </FormControl>
                      <FormDescription>
                        用户文件夹位于 <span className="font-mono">/home/{user?.name}</span>
                        ，重启后数据不会丢失
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <div className="space-y-2">
                  {psPortFields.length > 0 && (
                    <div>
                      <FormLabel>端口</FormLabel>
                    </div>
                  )}
                  {psPortFields.map((field, index) => (
                    <div key={field.id} className="flex items-start gap-2">
                      <FormField
                        control={form.control}
                        name={`ps.ports.${index}.name`}
                        render={({ field }) => (
                          <FormItem className="flex-1">
                            <FormControl>
                              <Input {...field} placeholder="端口名称" />
                            </FormControl>
                            <FormMessage />
                          </FormItem>
                        )}
                      />
                      <FormField
                        control={form.control}
                        name={`ps.ports.${index}.port`}
                        render={() => (
                          <FormItem>
                            <FormControl>
                              <Input
                                type="number"
                                placeholder="端口号"
                                {...form.register(`ps.ports.${index}.port`, {
                                  valueAsNumber: true,
                                })}
                              />
                            </FormControl>
                            <FormMessage />
                          </FormItem>
                        )}
                      />
                      <Button
                        size="icon"
                        variant="outline"
                        type="button"
                        onClick={() => psPortRemove(index)}
                      >
                        <XIcon className="size-4" />
                      </Button>
                    </div>
                  ))}
                  <Button
                    type="button"
                    variant="secondary"
                    onClick={() => psPortAppend({ name: '', port: 0 })}
                  >
                    <CirclePlusIcon className="size-4" />
                    添加端口
                  </Button>
                </div>
              </CardContent>
            </Card>
            <Card>
              <CardHeader>
                <CardTitle icon={PickaxeIcon}>Worker</CardTitle>
              </CardHeader>
              <CardContent className="grid gap-5">
                <FormField
                  control={form.control}
                  name="worker.replicas"
                  render={() => (
                    <FormItem>
                      <FormLabel>
                        副本数
                        <FormLabelMust />
                      </FormLabel>
                      <FormControl>
                        <Input
                          type="number"
                          {...form.register('worker.replicas', {
                            valueAsNumber: true,
                          })}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <ResourceFormFields
                  form={form}
                  cpuPath="worker.resource.cpu"
                  memoryPath="worker.resource.memory"
                  gpuCountPath="worker.resource.gpu.count"
                  gpuModelPath="worker.resource.gpu.model"
                  rdmaPath={{
                    rdmaEnabled: 'worker.resource.network.enabled',
                    rdmaLabel: 'worker.resource.network.model',
                  }}
                  vgpuPath={{
                    vgpuEnabled: 'worker.resource.vgpu.enabled',
                    vgpuModels: 'worker.resource.vgpu.models',
                  }}
                />
                <ImageFormField form={form} name="worker.image" />
                <FormField
                  control={form.control}
                  name="worker.command"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>启动命令</FormLabel>
                      <FormControl>
                        <Textarea {...field} className="h-24 font-mono" />
                      </FormControl>
                      <FormDescription>
                        将覆盖镜像的启动命令，可通过 <span className="font-mono">;</span>{' '}
                        拆分多行命令
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name="worker.workingDir"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>工作目录</FormLabel>
                      <FormControl>
                        <Input {...field} className="font-mono" />
                      </FormControl>
                      <FormDescription>
                        用户文件夹位于 <span className="font-mono">/home/{user?.name}</span>
                        ，重启后数据不会丢失
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <div className="space-y-2">
                  {workerPortFields.length > 0 && (
                    <div>
                      <FormLabel>端口</FormLabel>
                    </div>
                  )}
                  {workerPortFields.map(({ id }, index) => (
                    <div key={id} className="flex items-start gap-2">
                      <FormField
                        control={form.control}
                        name={`worker.ports.${index}.name`}
                        render={({ field }) => (
                          <FormItem className="flex-1">
                            <FormControl>
                              <Input {...field} placeholder="端口名称" />
                            </FormControl>
                            <FormMessage />
                          </FormItem>
                        )}
                      />
                      <FormField
                        control={form.control}
                        name={`worker.ports.${index}.port`}
                        render={() => (
                          <FormItem>
                            <FormControl>
                              <Input
                                type="number"
                                placeholder="端口号"
                                {...form.register(`worker.ports.${index}.port`, {
                                  valueAsNumber: true,
                                })}
                              />
                            </FormControl>
                            <FormMessage />
                          </FormItem>
                        )}
                      />
                      <Button size="icon" variant="outline" onClick={() => workerPortRemove(index)}>
                        <XIcon className="size-4" />
                      </Button>
                    </div>
                  ))}
                  <Button
                    type="button"
                    variant="secondary"
                    onClick={() => workerPortAppend({ name: '', port: 0 })}
                  >
                    <CirclePlusIcon className="size-4" />
                    添加端口
                  </Button>
                </div>
              </CardContent>
            </Card>
            <TemplateInfo
              form={form}
              metadata={MetadataFormTensorflow}
              searchParams={searchParams}
              uiStateUpdaters={[
                {
                  condition: (data) => data.envs.length > 0,
                  setter: setEnvOpen,
                  value: true,
                },
                {
                  condition: (data) => data.nodeSelector.enable || data.alertEnabled,
                  setter: setOtherOpen,
                  value: true,
                },
              ]}
              dataProcessor={dataProcessor}
              defaultMarkdown={markdown}
            />
          </div>
          <div className="flex flex-col gap-6">
            <VolumeMountsCard form={form} />
            <EnvFormCard form={form} open={envOpen} setOpen={setEnvOpen} />
            <OtherOptionsFormCard
              sysAdminEnabledPath="sysAdminEnabled"
              form={form}
              alertEnabledPath="alertEnabled"
              nodeSelectorEnablePath="nodeSelector.enable"
              nodeSelectorModePath="nodeSelector.mode"
              nodeSelectorNodesPath="nodeSelector.nodes"
              open={otherOpen}
              setOpen={setOtherOpen}
            />
          </div>
        </form>
      </Form>
    </>
  )
}
