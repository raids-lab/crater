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
import { t } from 'i18next'
import { useAtomValue } from 'jotai'
import { LayoutGridIcon } from 'lucide-react'
import { useState } from 'react'
import { useFieldArray, useForm } from 'react-hook-form'
import { toast } from 'sonner'
import { z } from 'zod'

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
import { ForwardFormCard } from '@/components/form/forward-form-field'
import { ImageFormField } from '@/components/form/image-form-field'
import { OtherOptionsFormCard } from '@/components/form/other-options-form-field'
import { ResourceFormFields } from '@/components/form/resource-form-field'
import { TemplateInfo } from '@/components/form/template-info'
import { TensorboardLogDirFormField } from '@/components/form/tensorboard-log-dir-form-field'
import { MetadataFormJupyter } from '@/components/form/types'
import { CreateBillingBlockDialog } from '@/components/job/create-billing-block-dialog'
import { JobSubmitButton } from '@/components/job/job-submit-button'
import { PublishConfigForm, publishValidateSearch } from '@/components/job/publish'
import CardTitle from '@/components/label/card-title'
import PageTitle from '@/components/layout/page-title'

import { apiJupyterCreate } from '@/services/api/vcjob'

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
  jobNameSchema,
  nodeSelectorSchema,
  taskSchema,
  volumeMountsSchema,
} from '@/utils/form'
import { atomUserInfo } from '@/utils/store'
import { getDefaultTensorboardLogDir, withTensorboardLogDirEnv } from '@/utils/tensorboard'
import { showErrorToast } from '@/utils/toast'

export const Route = createFileRoute('/portal/jobs/new/jupyter-job')({
  validateSearch: publishValidateSearch,
  component: RouteComponent,
  loader: () => {
    return {
      crumb: t('jobs.new.jupyterJob'),
    }
  },
})

const JupyterMarkdown = `Jupyter 为用户提供交互式的 Web 实验环境，可用于代码调试等场景。

## 排队规则

1. Jupyter 作业排队超过 5 分钟未有资源可用时，作业会被自动取消。这种情况下，用户可以尝试调整资源配置，或者选择 [自定义作业](/portal/job/batch) 进行提交。

## 运行规则

2. 如果申请了 GPU 资源，当过去 2 个小时 GPU 利用率为 0，我们将尝试发送告警信息给用户，建议用户检查作业是否正常运行。若此后半小时 GPU 利用率仍为 0，**系统将释放作业占用的资源**。
3. 当作业运行超过 4 天，我们将尝试发送告警信息给用户，提醒用户作业运行时间过长；若此后一天内用户未联系管理员说明情况并锁定作业，**系统将释放作业占用的资源**。
`

const formSchema = z.object({
  jobName: jobNameSchema,
  sysAdminEnabled: z.boolean().default(false),
  task: taskSchema,
  tensorboardLogDir: z
    .string()
    .refine((value) => value === '' || value.startsWith('/'), t('tensorboard.jobForm.absolutePath'))
    .optional(),
  envs: envsSchema,
  volumeMounts: volumeMountsSchema,
  nodeSelector: nodeSelectorSchema,
  alertEnabled: z.boolean().default(false),
  cpuPinningEnabled: z.boolean().default(false),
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
    path: 'task.image.imageLink',
    ...jobFormGuidance.image,
    label: 'craterAgent.formFields.image',
    valueType: 'string',
    includeCurrentValue: true,
  },
  {
    path: 'task.resource.cpu',
    ...jobFormGuidance.cpu,
    label: 'craterAgent.formFields.cpu',
    valueType: 'number',
    includeCurrentValue: true,
  },
  {
    path: 'task.resource.memory',
    ...jobFormGuidance.memory,
    label: 'craterAgent.formFields.memory',
    valueType: 'number',
    includeCurrentValue: true,
  },
  {
    path: 'task.resource.gpu.count',
    ...jobFormGuidance.gpuCount,
    label: 'craterAgent.formFields.acceleratorCount',
    valueType: 'number',
    includeCurrentValue: true,
  },
  {
    path: 'task.resource.gpu.model',
    ...jobFormGuidance.gpuModel,
    label: 'craterAgent.formFields.acceleratorModel',
    valueType: 'string',
    includeCurrentValue: true,
  },
  {
    path: 'task.resource.network.enabled',
    label: 'craterAgent.formFields.enableRDMA',
    valueType: 'boolean',
    includeCurrentValue: true,
  },
  {
    path: 'task.resource.network.model',
    label: 'craterAgent.formFields.rdmaModel',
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
    path: 'cpuPinningEnabled',
    label: 'craterAgent.formFields.cpuPinning',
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
  data.task.image = ensureImageCompatibility(data.task.image) as {
    imageLink: string
    archs: string[]
  }

  // 如果需要在不改变 MetadataFormJupyter 版本号的情况下，保持兼容性
  // 可以在这里进行数据转换

  // Ensure network and vgpu fields exist
  if (!data.task.resource.network) {
    data.task.resource.network = {
      enabled: false,
      model: undefined,
    }
  }
  if (!data.task.resource.vgpu) {
    data.task.resource.vgpu = {
      enabled: false,
    }
  }
  return data
}

function RouteComponent() {
  const searchParams = Route.useSearch()
  const [envOpen, setEnvOpen] = useState(false)
  const [otherOpen, setOtherOpen] = useState(true)
  const queryClient = useQueryClient()
  const user = useAtomValue(atomUserInfo)
  const navigate = Route.useNavigate()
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

      return apiJupyterCreate({
        name: values.jobName,
        sysAdminEnabled: values.sysAdminEnabled,
        resource: convertToResourceList(values.task.resource),
        image: values.task.image,
        volumeMounts: values.volumeMounts,
        envs: withTensorboardLogDirEnv(values.envs, tensorboardLogDir),
        alertEnabled: values.alertEnabled,
        cpuPinningEnabled: values.cpuPinningEnabled,
        selectors: buildNodeSelectors(values.nodeSelector),
        template: exportToJsonString(MetadataFormJupyter, values),
        forwards: values.forwards,
      })
    },
    onSuccess: async (response, { jobName }, submissionScope) => {
      attachCreatedJob(response, submissionScope)
      await new Promise((resolve) => setTimeout(resolve, 500)).then(() =>
        queryClient.invalidateQueries({ queryKey: ['job'] })
      )
      toast.success(`作业 ${jobName} 创建成功`)
      navigate({
        to: '/portal/jobs/inter',
      })
    },
    onError: (error) => {
      if (handleJobCreateError(error)) {
        return
      }
      showErrorToast(error)
    },
  })

  const form = useForm<FormSchema>({
    resolver: zodResolver(formSchema),
    defaultValues: {
      jobName: '',
      sysAdminEnabled: false,
      task: {
        taskName: 'training',
        replicas: 1,
        resource: defaultResource,
        image: {
          imageLink: '',
          archs: [],
        },
        shell: '',
        command: '',
        workingDir: `/home/${user?.name}`,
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
      forwards: [],
      envs: [],
      alertEnabled: false,
      cpuPinningEnabled: false,
      nodeSelector: {
        enable: false,
        mode: NodeSelectorMode.Include,
        nodes: [],
      },
    },
  })

  useFieldArray<FormSchema>({
    name: 'forwards',
    control: form.control,
  })

  useAgentFormCapability({
    capability: agentFormCapabilities.jupyterJob,
    fields: agentFields,
    form,
    submission: { status, error },
  })

  const onSubmit = (values: FormSchema) => {
    // Do something with the form values.
    // ✅ This will be type-safe and validated.
    if (isPending) {
      toast.info('请勿重复提交')
      return
    }
    if (
      values.task.resource.gpu.count > 0 &&
      values.task.resource.cpu <= 2 &&
      values.task.resource.memory <= 4
    ) {
      form.setError('task.resource.gpu.model', {
        type: 'manual',
        message: '建议结合节点资源分配情况，妥善调整 CPU 和内存资源申请，避免作业被 OOM Kill',
      })
      form.setError('task.resource.cpu', {
        type: 'manual',
        message: '请增加 CPU 核数',
      })
      form.setError('task.resource.memory', {
        type: 'manual',
        message: '请增加内存大小',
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
          className="grid items-start gap-4 md:gap-6 lg:grid-cols-3"
        >
          <PageTitle
            title="新建 Jupyter Lab"
            description="提供交互式的 Web 实验环境，可用于代码调试"
            className="lg:col-span-3"
            tipContent={`版本 ${MetadataFormJupyter.version}`}
          >
            <div className="items-centor flex w-full flex-wrap justify-start gap-2 sm:w-fit sm:flex-nowrap sm:justify-end sm:gap-3">
              <AgentActionButton
                context={{
                  action: 'assist-form',
                  title: 'Jupyter 作业辅助填写',
                  prompt: '说明用途、镜像和资源需求，Agent 将生成可确认的表单修改建议。',
                  route: agentFormCapabilities.jupyterJob.route,
                  capabilityId: agentFormCapabilities.jupyterJob.id,
                }}
              />
              <FormImportButton
                metadata={MetadataFormJupyter}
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
              <FormExportButton metadata={MetadataFormJupyter} form={form} />
              <PublishConfigForm
                config={MetadataFormJupyter}
                configform={form}
                fromTemplate={searchParams.fromTemplate}
              />
              <JobSubmitButton isLoading={isPending} />
            </div>
          </PageTitle>
          <div className="flex flex-col gap-4 md:gap-6 lg:col-span-2">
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
                        <Input {...field} autoFocus={true} />
                      </FormControl>
                      <FormDescription>名称可重复，最多包含 40 个字符</FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <ResourceFormFields
                  form={form}
                  cpuPath="task.resource.cpu"
                  memoryPath="task.resource.memory"
                  gpuCountPath="task.resource.gpu.count"
                  gpuModelPath="task.resource.gpu.model"
                  rdmaPath={{
                    rdmaEnabled: 'task.resource.network.enabled',
                    rdmaLabel: 'task.resource.network.model',
                  }}
                  vgpuPath={{
                    vgpuEnabled: 'task.resource.vgpu.enabled',
                    vgpuModels: 'task.resource.vgpu.models',
                  }}
                />
                <ImageFormField form={form} name="task.image" />
                <FormField
                  control={form.control}
                  name="tensorboardLogDir"
                  render={({ field }) => {
                    const defaultPath = getDefaultTensorboardLogDir(
                      `/home/${user?.name ?? '<user>'}`,
                      '<unique-job-name>'
                    )

                    return (
                      <TensorboardLogDirFormField
                        defaultPath={defaultPath}
                        inputProps={{ ...field, value: field.value ?? '' }}
                      />
                    )
                  }}
                />
              </CardContent>
            </Card>
            <TemplateInfo
              form={form}
              metadata={MetadataFormJupyter}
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
              defaultMarkdown={JupyterMarkdown}
            />
          </div>
          <div className="flex flex-col gap-4 md:gap-6">
            <VolumeMountsCard form={form} />
            <ForwardFormCard form={form} />
            <EnvFormCard form={form} open={envOpen} setOpen={setEnvOpen} />
            <OtherOptionsFormCard
              sysAdminEnabledPath="sysAdminEnabled"
              form={form}
              alertEnabledPath="alertEnabled"
              cpuPinningEnabledPath="cpuPinningEnabled"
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
