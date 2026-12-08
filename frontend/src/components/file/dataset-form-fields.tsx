import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'

import FormLabelMust from '@/components/form/form-label-must'
import { TagsInput } from '@/components/form/tags-input'

import type { DatasetFieldsValues } from './dataset-form-schema'
import { FileSelectDialog } from './file-select-dialog'

const createTags = [
  '大语言模型',
  '数据科学',
  '自然语言处理',
  '计算机视觉',
  '强化学习',
  'Llama',
  'Qwen',
  'DeepSeek',
].map((value) => ({ value }))

const editTags = [
  'VLM',
  'LLAMA',
  'LLM',
  'QWEN',
  'DeepSeek',
  '机器学习',
  '深度学习',
  '数据科学',
  '自然语言处理',
  '计算机视觉',
  '强化学习',
].map((value) => ({ value }))

interface DatasetFormFieldsProps {
  typeLabel: string
  editing?: boolean
  showMetadata?: boolean
  onSelectPath?: (id: string) => void
}

export function DatasetFormFields({
  typeLabel,
  editing = false,
  showMetadata = true,
  onSelectPath,
}: DatasetFormFieldsProps) {
  const form = useFormContext<DatasetFieldsValues>()
  const { t } = useTranslation()
  const type = { type: typeLabel }
  const textFields = [
    ['datasetName', editing ? t('dataset.form.nameLabel', type) : `${typeLabel}名称`],
    ['describe', editing ? t('dataset.form.describeLabel', type) : `${typeLabel}描述`],
  ] as const

  return (
    <>
      {textFields.map(([name, label]) => (
        <FormField
          key={name}
          control={form.control}
          name={name}
          render={({ field }) => (
            <FormItem>
              <FormLabel>
                {label}
                <FormLabelMust />
              </FormLabel>
              <FormControl>
                <Input {...field} value={field.value ?? ''} />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
      ))}
      <FormField
        control={form.control}
        name="url"
        render={({ field }) => (
          <FormItem>
            <FormLabel>
              {editing ? t('dataset.form.urlLabel', type) : `${typeLabel}地址`}
              <FormLabelMust />
            </FormLabel>
            <FormControl>
              <FileSelectDialog
                resourcePath
                value={field.value?.split('/').pop()}
                title={editing ? t('dataset.fileSelect.title') : `选择${typeLabel}地址`}
                handleSubmit={(item) => {
                  field.onChange(item.id)
                  onSelectPath?.(item.id)
                }}
              />
            </FormControl>
            {!editing && <FormDescription>请选择文件或文件夹</FormDescription>}
            <FormMessage />
          </FormItem>
        )}
      />
      {showMetadata && (
        <>
          <TagsInput
            form={form}
            tagsPath="tags"
            label={editing ? t('dataset.tags.label', type) : `${typeLabel}标签`}
            description={
              editing
                ? t('dataset.tags.description', type)
                : `为${typeLabel}添加标签，以便分类和搜索`
            }
            customTags={editing ? editTags : createTags}
          />
          <FormField
            control={form.control}
            name="weburl"
            render={({ field }) => (
              <FormItem>
                <FormLabel>
                  {editing ? t('dataset.form.weburlLabel') : `${typeLabel}仓库地址`}
                </FormLabel>
                <FormControl>
                  <Input {...field} value={field.value ?? ''} />
                </FormControl>
                {!editing && <FormDescription>可提供{typeLabel}开源仓库地址</FormDescription>}
                <FormMessage />
              </FormItem>
            )}
          />
        </>
      )}
    </>
  )
}
