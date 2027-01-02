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
import {
  defineAgentFormFields,
  useAgentFormCapability,
} from '@/components/agent/use-agent-form-capability'
import LoadableButton from '@/components/button/loadable-button'
import FormLabelMust from '@/components/form/form-label-must'
import { handleImageUploadSubmitError } from '@/components/image/image-conflict-error'
import { imageImportSchema } from '@/components/image/image-link'
import { ImageTagsInput } from '@/components/image/image-tags-input'
import SandwichSheet, {
  SandwichLayout,
  SandwichSheetProps,
} from '@/components/sheet/sandwich-sheet'

import { apiUserUploadImage } from '@/services/api/imagepack'
import { invalidateImageLists } from '@/services/query/pagination-cache'

const formSchema = z.object({
  imageLink: imageImportSchema,
  description: z.string().min(1, { message: '镜像描述不能为空' }),
  tags: z
    .array(
      z.object({
        value: z.string(),
      })
    )
    .optional(),
})

type FormSchema = z.infer<typeof formSchema>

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

interface ImageUploadSheetContentProps {
  closeSheet: () => void
}

function ImageUploadSheetContent({ closeSheet }: ImageUploadSheetContentProps) {
  const queryClient = useQueryClient()
  const { t } = useTranslation()

  const { mutate: uploadImagePack, isPending } = useMutation({
    mutationFn: (values: FormSchema) =>
      apiUserUploadImage({
        imageLink: values.imageLink,
        description: values.description,
        tags: values.tags?.map((item) => item.value) ?? [],
      }),
    onSuccess: async (_, { imageLink }) => {
      await invalidateImageLists(queryClient)
      toast.success(t('imageImport.success', { imageLink }))
      closeSheet()
    },
    onError: (error) => {
      handleImageUploadSubmitError(error, form, 'imageLink')
    },
  })

  // 1. Define your form.
  const form = useForm<FormSchema>({
    resolver: zodResolver(formSchema),
    defaultValues: {
      imageLink: '',
      description: '',
      tags: [],
    },
  })

  useAgentFormCapability({
    capability: agentFormCapabilities.imageImport,
    fields: agentFields,
    form,
  })

  // 2. Define a submit handler.
  const onSubmit = (values: FormSchema) => {
    // Do something with the form values.
    // ✅ This will be type-safe and validated.
    uploadImagePack(values)
  }

  return (
    <Form {...form}>
      <form onSubmit={form.handleSubmit(onSubmit)} className="space-y-4 px-6">
        <SandwichLayout
          footer={
            <div className="flex gap-2">
              <AgentActionButton
                context={{
                  action: 'assist-form',
                  title: '镜像导入辅助填写',
                  prompt: '说明要导入的镜像及用途，Agent 将生成可确认的表单建议。',
                  route: agentFormCapabilities.imageImport.route,
                  capabilityId: agentFormCapabilities.imageImport.id,
                }}
              />
              <LoadableButton isLoading={isPending} isLoadingText="正在提交" type="submit">
                <PackagePlusIcon />
                确认提交
              </LoadableButton>
            </div>
          }
        >
          <FormField
            control={form.control}
            name="imageLink"
            render={({ field }) => (
              <FormItem>
                <FormLabel>
                  镜像链接
                  <FormLabelMust />
                </FormLabel>
                <FormControl>
                  <Input
                    {...field}
                    className="font-mono"
                    placeholder="registry.example.org/team/image:tag"
                  />
                </FormControl>
                <FormDescription>{t('imageImport.architectureHelp')}</FormDescription>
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
                  <FormLabelMust />
                </FormLabel>
                <FormControl>
                  <Input {...field} className="font-mono" />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />

          <ImageTagsInput form={form} tagsPath="tags" />
        </SandwichLayout>
      </form>
    </Form>
  )
}
interface ImageUploadFormProps extends SandwichSheetProps {
  closeSheet: () => void
}

export function ImageUploadForm({ closeSheet, ...props }: ImageUploadFormProps) {
  return (
    <SandwichSheet {...props}>
      <ImageUploadSheetContent closeSheet={closeSheet} />
    </SandwichSheet>
  )
}
