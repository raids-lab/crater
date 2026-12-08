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
import { ChevronDown, CircleArrowDown, CircleArrowUp } from 'lucide-react'
import { type RefObject, useRef } from 'react'
import { type FieldValues, type UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'

import { exportToJsonFile, importFromJsonFile } from '@/utils/form'
import { showErrorToast } from '@/utils/toast'

import TooltipButton from '../button/tooltip-button'
import { type MetadataFormType } from './types'

interface FormConfigProps<T extends FieldValues> {
  metadata: MetadataFormType
  form?: UseFormReturn<T>
}

interface FormImportProps<T extends FieldValues> extends FormConfigProps<T> {
  beforeImport?: (data: T) => void
  dataProcessor?: (data: T) => T
  afterImport?: (data: T) => void
}

interface ButtonAppearance {
  buttonText?: string
  className?: string
}

function FormConfigFileInput<T extends FieldValues>({
  inputRef,
  metadata,
  form,
  beforeImport,
  dataProcessor,
  afterImport,
}: FormImportProps<T> & { inputRef: RefObject<HTMLInputElement | null> }) {
  const { t } = useTranslation()

  return (
    <input
      hidden
      ref={inputRef}
      type="file"
      onChange={async (event) => {
        const file = event.currentTarget.files?.[0]
        event.currentTarget.value = ''
        if (!file) return
        try {
          let data = await importFromJsonFile<T>(metadata, file)
          beforeImport?.(data)
          data = dataProcessor?.(data) ?? data
          form?.reset(data)
          afterImport?.(data)
          toast.info(t('formImportButton.successToast'))
        } catch (error) {
          showErrorToast(error)
        }
      }}
    />
  )
}

async function exportConfig<T extends FieldValues>(
  { form, metadata }: FormConfigProps<T>,
  getExportFilename?: (data: T) => string
) {
  try {
    if (!form || !(await form.trigger())) return
    const data = form.getValues()
    const date = new Date().toLocaleDateString('en-US', { month: '2-digit', day: '2-digit' })
    exportToJsonFile(
      { version: metadata.version, type: metadata.type, data },
      getExportFilename?.(data) ?? `${metadata.type.toLowerCase()}_${date}.json`
    )
  } catch (error) {
    showErrorToast(error)
  }
}

export function FormConfigMenu<T extends FieldValues>({
  getExportFilename,
  ...props
}: FormImportProps<T> & { getExportFilename?: (data: T) => string }) {
  const { t } = useTranslation()
  const inputRef = useRef<HTMLInputElement>(null)

  return (
    <>
      <FormConfigFileInput {...props} inputRef={inputRef} />
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button type="button" variant="outline">
            {t('formConfigMenu.label')}
            <ChevronDown className="text-muted-foreground size-4" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem onSelect={() => inputRef.current?.click()}>
            <CircleArrowDown />
            {t('formImportButton.buttonText')}
          </DropdownMenuItem>
          <DropdownMenuItem onSelect={() => void exportConfig(props, getExportFilename)}>
            <CircleArrowUp />
            {t('formExportButton.buttonText')}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </>
  )
}

export function FormImportButton<T extends FieldValues>({
  buttonText,
  className,
  ...props
}: FormImportProps<T> & ButtonAppearance) {
  const { t } = useTranslation()
  const inputRef = useRef<HTMLInputElement>(null)

  return (
    <>
      <FormConfigFileInput {...props} inputRef={inputRef} />
      <TooltipButton
        type="button"
        variant="outline"
        className={className}
        tooltipContent={t('formImportButton.tooltip')}
        onClick={() => inputRef.current?.click()}
      >
        <CircleArrowDown className="size-4" />
        {buttonText || t('formImportButton.buttonText')}
      </TooltipButton>
    </>
  )
}

export function FormExportButton<T extends FieldValues>({
  buttonText,
  className,
  ...props
}: FormConfigProps<T> & ButtonAppearance) {
  const { t } = useTranslation()

  return (
    <TooltipButton
      type="button"
      variant="outline"
      className={className}
      tooltipContent={t('formExportButton.tooltipContent')}
      onClick={() => void exportConfig(props)}
    >
      <CircleArrowUp className="size-4" />
      {buttonText || t('formExportButton.buttonText')}
    </TooltipButton>
  )
}
