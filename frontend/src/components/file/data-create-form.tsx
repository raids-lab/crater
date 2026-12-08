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
import { useEffect } from 'react'
import { useForm } from 'react-hook-form'
import { toast } from 'sonner'
import { z } from 'zod'

import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Switch } from '@/components/ui/switch'

import { AgentActionButton } from '@/components/agent/agent-action-button'
import { agentFormCapabilities } from '@/components/agent/form-capabilities'
import {
  defineAgentFormFields,
  useAgentFormCapability,
} from '@/components/agent/use-agent-form-capability'
import { DatasetFormFields } from '@/components/file/dataset-form-fields'
import { datasetFieldsSchema } from '@/components/file/dataset-form-schema'
import { SandwichLayout } from '@/components/sheet/sandwich-sheet'

import { apiDatasetCreate } from '@/services/api/dataset'
import { invalidateDatasetLists } from '@/services/query/pagination-cache'

const dataFormSchema = datasetFieldsSchema.extend({
  type: z.enum(['dataset', 'model', 'sharefile']),
  ispublic: z.boolean().default(true),
  readOnly: z.boolean().default(true),
})

export type DataFormSchema = z.infer<typeof dataFormSchema>

const sharedFileAgentFields = defineAgentFormFields<DataFormSchema>()([
  {
    path: 'datasetName',
    label: 'craterAgent.formFields.resourceName',
    valueType: 'string',
    includeCurrentValue: true,
  },
  {
    path: 'describe',
    label: 'craterAgent.formFields.resourceDescription',
    valueType: 'string',
    includeCurrentValue: true,
  },
  {
    path: 'url',
    label: 'craterAgent.formFields.filePath',
    valueType: 'string',
    includeCurrentValue: true,
  },
])

const agentFields = defineAgentFormFields<DataFormSchema>()([
  ...sharedFileAgentFields,
  {
    path: 'weburl',
    label: 'craterAgent.formFields.sourceURL',
    valueType: 'string',
    includeCurrentValue: true,
  },
  { path: 'tags', label: 'craterAgent.formFields.tags', valueType: 'option-array' },
  {
    path: 'ispublic',
    label: 'craterAgent.formFields.publicResource',
    valueType: 'boolean',
    includeCurrentValue: true,
  },
  {
    path: 'readOnly',
    label: 'craterAgent.formFields.readOnly',
    valueType: 'boolean',
    includeCurrentValue: true,
  },
])

export interface DataCreateFormProps extends React.HTMLAttributes<HTMLDivElement> {
  closeSheet: () => void
  type?: 'dataset' | 'model' | 'sharefile'
}

export function DataCreateForm({ closeSheet, type }: DataCreateFormProps) {
  const queryClient = useQueryClient()
  const dataTypeLabel = (() => {
    switch (type) {
      case 'dataset':
        return '数据集'
      case 'model':
        return '模型'
      case 'sharefile':
        return '共享文件'
      default:
        return '数据集'
    }
  })()
  const { mutate: createImagePack } = useMutation({
    mutationFn: (values: DataFormSchema) =>
      apiDatasetCreate({
        describe: values.describe,
        name: values.datasetName,
        url: values.url,
        type: type ?? 'dataset',
        tags: values.tags?.map((item) => item.value) ?? [],
        weburl: values.weburl,
        ispublic: type === 'sharefile' ? false : values.ispublic,
        editable: type === 'sharefile' ? true : !values.readOnly,
      }),
    onSuccess: async (_, { datasetName }) => {
      await invalidateDatasetLists(queryClient, type ?? 'dataset')
      toast.success(`${dataTypeLabel} ${datasetName} 创建成功`)
      closeSheet()
    },
  })

  // 1. Define your form.
  const form = useForm<DataFormSchema>({
    resolver: zodResolver(dataFormSchema),
    defaultValues: {
      datasetName: '',
      url: '',
      describe: '',
      type: type ?? 'dataset',
      tags: [],
      weburl: '',
      ispublic: true,
      readOnly: true,
    },
  })
  const capability =
    type === 'model'
      ? agentFormCapabilities.modelCreate
      : type === 'sharefile'
        ? agentFormCapabilities.sharedFileCreate
        : agentFormCapabilities.datasetCreate
  useAgentFormCapability({
    capability,
    fields: type === 'sharefile' ? sharedFileAgentFields : agentFields,
    form,
  })
  useEffect(() => {
    if (type === 'sharefile') {
      form.setValue('ispublic', false)
      form.setValue('readOnly', false)
    }
  }, [type, form])

  // 2. Define a submit handler.
  const onSubmit = (values: DataFormSchema) => {
    // Do something with the form values.
    // ✅ This will be type-safe and validated.
    createImagePack(values)
  }

  return (
    <Form {...form}>
      <form onSubmit={form.handleSubmit(onSubmit)}>
        <SandwichLayout
          footer={
            <div className="flex gap-2">
              <AgentActionButton
                context={{
                  action: 'assist-form',
                  title: `${dataTypeLabel}辅助填写`,
                  prompt: `说明${dataTypeLabel}的位置、用途和共享要求，Agent 将生成可确认的表单建议。`,
                  route: capability.route,
                  capabilityId: capability.id,
                }}
              />
              <Button type="submit">提交{dataTypeLabel}</Button>
            </div>
          }
        >
          <DatasetFormFields typeLabel={dataTypeLabel} showMetadata={type !== 'sharefile'} />
          {type !== 'sharefile' && (
            <FormField
              control={form.control}
              name="ispublic"
              render={({ field }) => (
                <FormItem className="flex flex-row items-center justify-between space-y-0 space-x-0">
                  <FormLabel className="font-normal">所有用户可见</FormLabel>
                  <FormControl>
                    <Switch checked={field.value} onCheckedChange={field.onChange} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            ></FormField>
          )}
        </SandwichLayout>
      </form>
    </Form>
  )
}
