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
import { useForm } from 'react-hook-form'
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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'

import { AgentActionButton } from '@/components/agent/agent-action-button'
import { agentFormCapabilities } from '@/components/agent/form-capabilities'
import {
  jobFormGuidance,
  jobTensorboardLogDirField,
  singleJobShellOptions,
} from '@/components/agent/job-form-guidance'
import {
  defineAgentFormFields,
  useAgentFormCapability,
} from '@/components/agent/use-agent-form-capability'
import { useAgentJobSubmission } from '@/components/agent/use-agent-job-submission'
import TipBadge from '@/components/badge/tip-badge'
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
import { MetadataFormCustom } from '@/components/form/types'
import { CreateBillingBlockDialog } from '@/components/job/create-billing-block-dialog'
import { JobSubmitButton } from '@/components/job/job-submit-button'
import { PublishConfigForm, publishValidateSearch } from '@/components/job/publish'
import CardTitle from '@/components/label/card-title'
import PageTitle from '@/components/layout/page-title'

import { apiTrainingCreate } from '@/services/api/vcjob'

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

export const Route = createFileRoute('/portal/jobs/new/single-job')({
  validateSearch: publishValidateSearch,
  component: RouteComponent,
  loader: () => {
    return {
      crumb: t('jobs.new.singleJob'),
    }
  },
})

const markdown = `## 运行规则

1. 如果申请了 GPU 资源，当过去 2 个小时 GPU 利用率为 0，我们将尝试发送告警信息给用户，建议用户检查作业是否正常运行。若此后半小时 GPU 利用率仍为 0，**系统将释放作业占用的资源**。
2. 当作业运行超过 4 天，我们将尝试发送告警信息给用户，提醒用户作业运行时间过长；若此后一天内用户未联系管理员说明情况并锁定作业，**系统将释放作业占用的资源**。
`

const formSchema = z.object({
  jobName: jobNameSchema,
  sysAdminEnabled: z.boolean().default(false),
  task: taskSchema,
  // Keep this additive field optional so existing custom-job templates remain valid.
  tensorboardLogDir: z
    .string()
    .refine(
      (value) => value === '' || value.startsWith('/'),
      t('tensorboard.singleJob.absolutePath')
    )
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
    path: 'task.shell',
    ...jobFormGuidance.shell,
    label: 'craterAgent.formFields.shell',
    valueType: 'string',
    includeCurrentValue: true,
  },
  {
    path: 'task.command',
    ...jobFormGuidance.command,
    label: 'craterAgent.formFields.command',
    valueType: 'script',
  },
  {
    path: 'task.workingDir',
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

  // Convert forwards to a format suitable for the API
  if (data.forwards === undefined || data.forwards === null) {
    data.forwards = []
  }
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

export const EnvCard = '环境变量'

function RouteComponent() {
  const searchParams = Route.useSearch()
  const [envOpen, setEnvOpen] = useState<boolean>(false)
  const [otherOpen, setOtherOpen] = useState<boolean>(true)
  const navigate = Route.useNavigate()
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
      const tensorboardLogDir =
        values.tensorboardLogDir?.trim() || getDefaultTensorboardLogDir(`/home/${user?.name ?? ''}`)

      return apiTrainingCreate({
        name: values.jobName,
        sysAdminEnabled: values.sysAdminEnabled,
        resource: convertToResourceList(values.task.resource),
        image: values.task.image,
        shell: values.task.shell,
        command: values.task.command,
        workingDir: values.task.workingDir,
        volumeMounts: values.volumeMounts,
        envs: withTensorboardLogDirEnv(values.envs, tensorboardLogDir),
        forwards: values.forwards,
        alertEnabled: values.alertEnabled,
        cpuPinningEnabled: values.cpuPinningEnabled,
        selectors: buildNodeSelectors(values.nodeSelector),
        template: exportToJsonString(MetadataFormCustom, values),
      })
    },
    onSuccess: async (response, { jobName }, submissionScope) => {
      attachCreatedJob(response, submissionScope)
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['job'] }),
        queryClient.invalidateQueries({ queryKey: ['aitask', 'stats'] }),
      ])
      toast.success(`作业 ${jobName} 创建成功`)
      navigate({
        to: '/portal/jobs/custom',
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
        shell: singleJobShellOptions[0].value,
        command: '',
        workingDir: '/home/' + user?.name,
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
      cpuPinningEnabled: false,
      nodeSelector: {
        enable: false,
        mode: NodeSelectorMode.Include,
        nodes: [],
      },
      forwards: [],
    },
  })

  useAgentFormCapability({
    capability: agentFormCapabilities.singleJob,
    fields: agentFields,
    form,
    submission: { status, error },
    adapter: {
      options: () => ({
        'task.shell': {
          items: singleJobShellOptions.map(({ value, shell, identity }) => ({
            value,
            label: `${shell} (${t(`craterAgent.shellIdentity.${identity}`)})`,
          })),
          total: singleJobShellOptions.length,
        },
      }),
    },
  })

  const onSubmit = (values: FormSchema) => {
    // Do something with the form values.
    // ✅ This will be type-safe and validated.
    if (isPending) {
      toast.info('请勿重复提交')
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
          className="grid flex-1 items-start gap-4 md:gap-x-6 lg:grid-cols-3"
        >
          <PageTitle
            title="新建自定义作业"
            description="使用自定义作业进行训练、推理等任务"
            className="lg:col-span-3"
            tipContent={`版本 ${MetadataFormCustom.version}`}
          >
            <div className="items-centor flex w-full flex-wrap justify-start gap-2 sm:w-fit sm:flex-nowrap sm:justify-end sm:gap-3">
              <AgentActionButton
                context={{
                  action: 'assist-form',
                  title: '单机作业辅助填写',
                  prompt: '说明脚本、镜像、挂载和资源需求，Agent 将生成可确认的表单修改建议。',
                  route: agentFormCapabilities.singleJob.route,
                  capabilityId: agentFormCapabilities.singleJob.id,
                }}
              />
              <FormImportButton
                metadata={MetadataFormCustom}
                form={form}
                dataProcessor={dataProcessor}
                afterImport={(data) => {
                  if (data.envs.length > 0) {
                    setEnvOpen(true)
                  }
                  if (data.nodeSelector.enable) {
                    setOtherOpen(true)
                  }
                }}
              />
              <FormExportButton metadata={MetadataFormCustom} form={form} />
              <PublishConfigForm
                config={MetadataFormCustom}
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
                        <Input {...field} />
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
                  name="task.shell"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>
                        Shell
                        <FormLabelMust />
                      </FormLabel>
                      <FormControl>
                        <Select onValueChange={field.onChange} value={field.value}>
                          <SelectTrigger>
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            {singleJobShellOptions.map(({ value, shell, identity }) => (
                              <SelectItem
                                key={value}
                                value={value}
                                className="flex items-center justify-between"
                              >
                                <span className="font-mono">{shell}</span>
                                <TipBadge
                                  className={
                                    identity === 'root'
                                      ? 'text-highlight-purple bg-highlight-purple/15'
                                      : undefined
                                  }
                                  title={t(`craterAgent.shellIdentity.${identity}`)}
                                />
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </FormControl>
                      <FormDescription>{t(jobFormGuidance.shell.usageGuide)}</FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name="task.command"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>启动命令</FormLabel>
                      <FormControl>
                        <Textarea
                          {...field}
                          className="h-30 font-mono"
                          placeholder={`# Example
source conda.sh;
conda activate base;
./start.sh;`}
                        />
                      </FormControl>
                      <FormDescription>{t(jobFormGuidance.command.usageGuide)}</FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name="task.workingDir"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>
                        工作目录
                        <FormLabelMust />
                      </FormLabel>
                      <FormControl>
                        <Input {...field} className="font-mono" />
                      </FormControl>
                      <FormDescription>{t(jobFormGuidance.workingDir.usageGuide)}</FormDescription>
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
                      descriptionKey="tensorboard.singleJob.logDirDescription"
                      inputProps={{ ...field, value: field.value ?? '' }}
                    />
                  )}
                />
              </CardContent>
            </Card>
            <TemplateInfo
              form={form}
              metadata={MetadataFormCustom}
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
              searchParams={searchParams}
              dataProcessor={dataProcessor}
              defaultMarkdown={markdown}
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
