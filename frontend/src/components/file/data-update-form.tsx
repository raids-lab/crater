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
// i18n-processed-v1.1.0
// Modified code
import { zodResolver } from '@hookform/resolvers/zod'
import { type MutationKey, useMutation, useQueryClient } from '@tanstack/react-query'
import { Loader2, Pencil } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'

import { dataFormSchema as createDataFormSchema } from '@/components/file/data-create-form'
import { FileSelectDialog } from '@/components/file/file-select-dialog'
// 假设有更新接口
import FormLabelMust from '@/components/form/form-label-must'
import { TagsInput } from '@/components/form/tags-input'

import { apiDatasetUpdate } from '@/services/api/dataset'
import { invalidateDatasetLists } from '@/services/query/pagination-cache'

import { showErrorToast } from '@/utils/toast'

// 复用创建表单的Schema
const dataFormSchema = createDataFormSchema.extend({ selectedUrl: z.string().optional() })
type DataFormSchema = z.infer<typeof dataFormSchema>

interface UpdateFormProps {
  type?: 'dataset' | 'model' | 'sharefile'
  datasetId: number
  mutationKey: MutationKey
  isSaving: boolean
  loadValues: () => Promise<DataFormSchema | undefined>
  onSuccess?: () => void // 添加回调函数
}

export function DatasetUpdateForm({
  type,
  datasetId,
  mutationKey,
  isSaving,
  loadValues,
  onSuccess,
}: UpdateFormProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [dialogState, setDialogState] = useState<'closed' | 'loading' | 'ready'>('closed')
  const dialogContentRef = useRef<HTMLDivElement>(null)
  const loadAttempt = useRef(0)
  useEffect(() => {
    return () => {
      loadAttempt.current += 1
    }
  }, [])
  const typestring = (() => {
    switch (type) {
      case 'dataset':
        return t('dataset.type.dataset')
      case 'model':
        return t('dataset.type.model')
      case 'sharefile':
        return t('dataset.type.sharefile')
      default:
        return t('dataset.type.dataset')
    }
  })()
  const form = useForm<DataFormSchema>({
    resolver: zodResolver(dataFormSchema),
    defaultValues: { url: '' },
  })
  const { setFocus } = form
  useEffect(() => {
    const dialog = dialogContentRef.current
    if (dialogState !== 'ready' || !dialog) return

    // Removing the focused loading button leaves focus on the body or the Radix dialog.
    const { activeElement, body } = dialog.ownerDocument
    if (activeElement === dialog || activeElement === body) {
      setFocus('datasetName', { shouldSelect: true })
    }
  }, [dialogState, setFocus])

  const closeDialog = () => {
    loadAttempt.current += 1
    setDialogState('closed')
  }

  const handleOpenChange = async (open: boolean) => {
    if (!open) {
      closeDialog()
      return
    }
    // The trigger stays focusable so closing a pending save can return focus to it.
    if (isSaving) return

    const attempt = ++loadAttempt.current
    setDialogState('loading')
    try {
      const values = await loadValues()
      if (attempt !== loadAttempt.current) return
      if (!values) {
        closeDialog()
        toast.error(t('dataset.toast.detailUnavailable'))
        return
      }
      form.reset(values)
      setDialogState('ready')
    } catch (error) {
      if (attempt !== loadAttempt.current) return
      closeDialog()
      showErrorToast(error)
    }
  }

  const { mutate: updateDataset } = useMutation({
    mutationKey,
    mutationFn: (values: DataFormSchema) =>
      apiDatasetUpdate({
        datasetId,
        describe: values.describe,
        name: values.datasetName,
        selectedUrl: values.selectedUrl,
        type: type ?? 'dataset',
        tags: values.tags?.map((item) => item.value) ?? [],
        weburl: values.weburl,
        ispublic: values.ispublic,
        editable: !values.readOnly,
      }),
    onSuccess: (_, variables) => {
      void invalidateDatasetLists(queryClient, type ?? 'dataset')
      toast.success(t('dataset.toast.success', { name: variables.datasetName }))
      closeDialog()
      onSuccess?.()
    },
    onError: () => {
      toast.error(t('dataset.toast.failure'))
    },
  })

  const onSubmit = async (values: DataFormSchema) => {
    if (dialogState !== 'ready' || isSaving) return
    try {
      await updateDataset(values)
    } catch {
      toast.error(t('dataset.toast.failure'))
    }
  }

  return (
    <Dialog open={dialogState !== 'closed'} onOpenChange={handleOpenChange}>
      <DialogTrigger asChild>
        <Button
          variant="outline"
          className="h-8 w-8 aria-disabled:cursor-not-allowed aria-disabled:opacity-50"
          size="icon"
          title={t('dataset.form.editTitle')}
          aria-disabled={isSaving}
        >
          <Pencil size={16} strokeWidth={2} />
        </Button>
      </DialogTrigger>

      <DialogContent ref={dialogContentRef} className="sm:max-w-[600px]">
        <DialogHeader>
          <DialogTitle>{t('dataset.updateDialog.title', { type: typestring })}</DialogTitle>
        </DialogHeader>

        {dialogState === 'loading' && (
          <div className="space-y-4">
            <div className="flex items-center gap-2 text-sm" role="status">
              <Loader2 aria-hidden="true" className="size-4 animate-spin" />
              {t('common.loading')}
            </div>
            <div className="flex justify-end">
              <Button type="button" variant="outline" onClick={closeDialog}>
                {t('common.cancel')}
              </Button>
            </div>
          </div>
        )}

        <Form {...form}>
          <form
            hidden={dialogState !== 'ready'}
            onSubmit={form.handleSubmit(onSubmit)}
            className="space-y-4"
          >
            <FormField
              control={form.control}
              name="datasetName"
              render={({ field }) => (
                <FormItem>
                  <FormLabel>
                    {t('dataset.form.nameLabel', { type: typestring })}
                    <FormLabelMust />
                  </FormLabel>
                  <FormControl>
                    <Input
                      {...field}
                      value={field.value || ''}
                      onChange={(e) => field.onChange(e.target.value)}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name="describe"
              render={({ field }) => (
                <FormItem>
                  <FormLabel>
                    {t('dataset.form.describeLabel', { type: typestring })}
                    <FormLabelMust />
                  </FormLabel>
                  <FormControl>
                    <Input
                      {...field}
                      value={field.value || ''}
                      onChange={(e) => field.onChange(e.target.value)}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />

            <div>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <FormField
                  control={form.control}
                  name="url"
                  render={({ field }) => (
                    <FormItem className="sm:col-span-2">
                      <FormLabel>
                        {t('dataset.form.urlLabel', { type: typestring })}
                        <FormLabelMust />
                      </FormLabel>
                      <FormControl>
                        <FileSelectDialog
                          resourcePath
                          value={field.value.split('/').pop()}
                          handleSubmit={(item) => {
                            field.onChange(item.id)
                            // Only a picker confirmation sets this field; the next form reset clears it.
                            form.setValue('selectedUrl', item.id)
                          }}
                          title={t('dataset.fileSelect.title')}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </div>
            </div>

            <TagsInput
              form={form}
              tagsPath="tags"
              label={t('dataset.tags.label', { type: typestring })}
              description={t('dataset.tags.description', { type: typestring })}
              customTags={[
                { value: 'VLM' },
                { value: 'LLAMA' },
                { value: 'LLM' },
                { value: 'QWEN' },
                { value: 'DeepSeek' },
                { value: '机器学习' },
                { value: '深度学习' },
                { value: '数据科学' },
                { value: '自然语言处理' },
                { value: '计算机视觉' },
                { value: '强化学习' },
              ]}
            />

            <FormField
              control={form.control}
              name="weburl"
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('dataset.form.weburlLabel', { type: typestring })}</FormLabel>
                  <FormControl>
                    <Input
                      {...field}
                      value={field.value || ''}
                      onChange={(e) => field.onChange(e.target.value)}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />

            <div className="flex justify-end gap-4">
              <Button type="button" variant="outline" onClick={closeDialog}>
                {t('common.cancel')}
              </Button>
              <Button type="submit" disabled={isSaving}>
                {isSaving
                  ? t('common.updating')
                  : t('dataset.form.updateButton', { type: typestring })}
              </Button>
            </div>
          </form>
        </Form>
      </DialogContent>
    </Dialog>
  )
}
