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
import { PackagePlusIcon } from 'lucide-react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

import { Checkbox } from '@/components/ui/checkbox'
import {
  Form,
  FormControl,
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

import { AgentActionButton } from '@/components/agent/agent-action-button'
import { agentFormCapabilities } from '@/components/agent/form-capabilities'
import {
  defineAgentFormFields,
  useAgentFormCapability,
} from '@/components/agent/use-agent-form-capability'
import LoadableButton from '@/components/button/loadable-button'
import FormLabelMust from '@/components/form/form-label-must'
import { ImageArchitectureBadges } from '@/components/image/image-architecture-badges'
import { handleImageUploadSubmitError } from '@/components/image/image-conflict-error'
import { imageImportLinkSchema } from '@/components/image/image-link'
import { ImageTagsInput } from '@/components/image/image-tags-input'
import SandwichSheet, {
  SandwichLayout,
  SandwichSheetProps,
} from '@/components/sheet/sandwich-sheet'

import {
  ImageDefaultArchs,
  type ImageUpload,
  apiUserUpdateImageMetadata,
  apiUserUploadImage,
} from '@/services/api/imagepack'
import { JobType } from '@/services/api/vcjob'
import { getApiErrorData, markApiErrorHandled } from '@/services/client'
import { ERROR_RESOURCE_ALREADY_EXISTS, ERROR_RESOURCE_STATUS_ERROR } from '@/services/error_code'
import { harborImagesKey, invalidateImageLists } from '@/services/query/pagination-cache'

const formSchema = z.object({
  imageLink: imageImportLinkSchema,
  description: z
    .string()
    .min(1, { message: '镜像描述不能为空' })
    .max(512, { message: '镜像描述不能超过 512 个字符' }),
  tags: z
    .array(
      z.object({
        value: z.string(),
      })
    )
    .optional(),
  taskType: z.nativeEnum(JobType).optional(),
  archs: z.array(z.string()).optional(),
})

type FormSchema = z.infer<typeof formSchema>
const editSchema = formSchema.extend({ description: z.string().max(512) })

const harborImportJobTypes = [
  [JobType.Custom, 'jobs.new.singleJob'],
  [JobType.Jupyter, 'jobs.new.jupyterJob'],
  [JobType.WebIDE, 'jobs.new.webIDEJob'],
  [JobType.Pytorch, 'jobs.new.pytorchDDPJob'],
  [JobType.Tensorflow, 'jobs.new.tensorflowPSJob'],
] as const

const agentFields = defineAgentFormFields<FormSchema>()([
  {
    path: 'imageLink',
    label: 'craterAgent.formFields.imageURL',
    valueType: 'string',
    includeCurrentValue: true,
  },
  {
    path: 'description',
    label: 'craterAgent.formFields.imageDescription',
    valueType: 'string',
    includeCurrentValue: true,
  },
  { path: 'tags', label: 'craterAgent.formFields.tags', valueType: 'option-array' },
])
const agentMetadataFields = agentFields.filter(({ path }) => path !== 'imageLink')

interface ImageUploadSheetContentProps {
  closeSheet: () => void
  initialImage?: Pick<FormSchema, 'imageLink' | 'description' | 'tags'> & {
    referenceOptions?: { label: string; value: string }[]
    harborVersion?: ImageUpload['harborVersion']
    harborArchitectures?: string[]
    recordId?: number
  }
}

function ImageUploadSheetContent({ closeSheet, initialImage }: ImageUploadSheetContentProps) {
  const queryClient = useQueryClient()
  const { t } = useTranslation()
  const referenceOptions = initialImage?.referenceOptions ?? []
  const recordId = initialImage?.recordId
  const harborVersion = initialImage?.harborVersion
  const harborArchitectures = initialImage?.harborArchitectures
  const isEditing = recordId !== undefined

  const {
    mutate: saveImage,
    isPending,
    error,
  } = useMutation({
    mutationFn: async (values: FormSchema) => {
      const metadata = {
        description: values.description,
        tags: values.tags?.map((item) => item.value) ?? [],
      }
      if (recordId !== undefined) {
        await apiUserUpdateImageMetadata(recordId, metadata)
      } else {
        await apiUserUploadImage({
          imageLink: values.imageLink,
          ...(harborVersion && { harborVersion, taskType: values.taskType, archs: values.archs }),
          ...metadata,
        })
      }
    },
    onSuccess: async () => {
      await invalidateImageLists(queryClient)
      toast.success(isEditing ? t('imageBuild.harbor.recordUpdated') : '镜像已导入')
      closeSheet()
    },
    onError: (failure) => {
      if (!harborVersion && !isEditing) {
        handleImageUploadSubmitError(failure, form, 'imageLink')
        return
      }
      markApiErrorHandled(failure)
      if (harborVersion) void queryClient.invalidateQueries({ queryKey: harborImagesKey })
    },
  })
  const errorData = getApiErrorData(error)

  // 1. Define your form.
  const form = useForm<FormSchema>({
    resolver: zodResolver(isEditing ? editSchema : formSchema),
    defaultValues: {
      imageLink: initialImage?.imageLink ?? '',
      description: initialImage?.description ?? '',
      tags: initialImage?.tags ?? [],
      taskType: harborVersion ? JobType.Custom : undefined,
      archs: [],
    },
  })

  useAgentFormCapability({
    capability: agentFormCapabilities.imageImport,
    fields: harborVersion || isEditing ? agentMetadataFields : agentFields,
    form,
  })

  return (
    <Form {...form}>
      <form
        onSubmit={form.handleSubmit((values) => {
          if (harborVersion && !harborArchitectures?.length && !values.archs?.length) {
            form.setError('archs', { message: t('common.selectAtLeastOne') })
            return
          }
          saveImage(values)
        })}
        className="space-y-4 px-6"
      >
        <SandwichLayout
          footer={
            <div className="flex gap-2">
              {!isEditing && (
                <AgentActionButton
                  context={{
                    action: 'assist-form',
                    title: '镜像导入辅助填写',
                    prompt: '说明要导入的镜像及用途，Agent 将生成可确认的表单建议。',
                    route: agentFormCapabilities.imageImport.route,
                    capabilityId: agentFormCapabilities.imageImport.id,
                  }}
                />
              )}
              <LoadableButton
                isLoading={isPending}
                isLoadingText={isEditing ? t('common.saving') : '正在提交'}
                type="submit"
              >
                {isEditing ? (
                  t('common.save')
                ) : (
                  <>
                    <PackagePlusIcon />
                    确认提交
                  </>
                )}
              </LoadableButton>
            </div>
          }
        >
          {isEditing && (
            <p className="text-muted-foreground text-sm">
              {t('imageBuild.harbor.editRecordScope')}
            </p>
          )}
          {error && (harborVersion || isEditing) && (
            <p role="alert" className="text-destructive text-sm">
              {errorData?.code === ERROR_RESOURCE_ALREADY_EXISTS
                ? t('imageBuild.harbor.alreadyRegistered')
                : errorData?.code === ERROR_RESOURCE_STATUS_ERROR && harborVersion
                  ? t('imageBuild.harbor.referenceMoved')
                  : errorData?.msg || t('common.error')}
            </p>
          )}
          <FormField
            control={form.control}
            name="imageLink"
            render={({ field }) => (
              <FormItem>
                <FormLabel>
                  镜像链接
                  <FormLabelMust />
                </FormLabel>
                {referenceOptions.length > 1 ? (
                  <>
                    <Select value={field.value} onValueChange={field.onChange}>
                      <FormControl>
                        <SelectTrigger className="w-full min-w-0 font-mono" onBlur={field.onBlur}>
                          <SelectValue />
                        </SelectTrigger>
                      </FormControl>
                      <SelectContent>
                        {referenceOptions.map(({ label, value }) => (
                          <SelectItem key={value} value={value} className="font-mono">
                            {label}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                    <p className="text-muted-foreground font-mono text-xs wrap-anywhere">
                      {field.value}
                    </p>
                  </>
                ) : (
                  <FormControl>
                    <Input
                      {...field}
                      className="font-mono"
                      readOnly={isEditing || Boolean(harborVersion)}
                    />
                  </FormControl>
                )}
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name="description"
            render={({ field }) => (
              <FormItem>
                <FormLabel>
                  镜像描述
                  {!isEditing && <FormLabelMust />}
                </FormLabel>
                <FormControl>
                  <Input {...field} className="font-mono" />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />

          {harborVersion && (
            <>
              <FormField
                control={form.control}
                name="taskType"
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('jobs.new.type')}</FormLabel>
                    <Select value={field.value} onValueChange={field.onChange}>
                      <FormControl>
                        <SelectTrigger className="w-full">
                          <SelectValue />
                        </SelectTrigger>
                      </FormControl>
                      <SelectContent>
                        {harborImportJobTypes.map(([type, label]) => (
                          <SelectItem key={type} value={type}>
                            {t(label).trim()}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </FormItem>
                )}
              />
              {harborArchitectures?.length ? (
                <div className="space-y-2">
                  <p className="text-sm leading-none font-medium">
                    {t('imageBuild.harbor.architecture')}
                  </p>
                  <ImageArchitectureBadges architectures={harborArchitectures} />
                </div>
              ) : (
                <FormField
                  control={form.control}
                  name="archs"
                  render={({ field }) => (
                    <FormItem>
                      <fieldset className="space-y-2">
                        <legend className="text-sm font-medium">
                          {t('imageBuild.harbor.architecture')}
                        </legend>
                        <p className="text-muted-foreground text-sm">
                          {t('imageBuild.harbor.importArchitectureHelp')}
                        </p>
                        <div className="flex flex-wrap gap-x-4 gap-y-2">
                          {ImageDefaultArchs.map(({ value }) => (
                            <label key={value} className="flex items-center gap-2 text-sm">
                              <Checkbox
                                checked={field.value?.includes(value)}
                                onCheckedChange={(checked) => {
                                  const selected = field.value ?? []
                                  field.onChange(
                                    checked
                                      ? [...selected, value]
                                      : selected.filter((architecture) => architecture !== value)
                                  )
                                }}
                              />
                              {value}
                            </label>
                          ))}
                        </div>
                      </fieldset>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              )}
            </>
          )}
          <ImageTagsInput form={form} tagsPath="tags" />
        </SandwichLayout>
      </form>
    </Form>
  )
}
interface ImageUploadFormProps extends SandwichSheetProps, ImageUploadSheetContentProps {}

export function ImageUploadForm({ closeSheet, initialImage, ...props }: ImageUploadFormProps) {
  return (
    <SandwichSheet {...props}>
      <ImageUploadSheetContent closeSheet={closeSheet} initialImage={initialImage} />
    </SandwichSheet>
  )
}
