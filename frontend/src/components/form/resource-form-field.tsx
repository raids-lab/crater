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
import { useQuery } from '@tanstack/react-query'
import { useAtomValue } from 'jotai'
import { ChartNoAxesColumn, CircleHelpIcon, Plus, Trash2 } from 'lucide-react'
import { ChangeEvent, KeyboardEvent, type ReactNode, useEffect, useMemo } from 'react'
import { FieldPath, FieldValues, PathValue, UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Sheet, SheetContent, SheetHeader, SheetTitle, SheetTrigger } from '@/components/ui/sheet'
import { Switch } from '@/components/ui/switch'
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from '@/components/ui/tooltip'

import TipBadge from '@/components/badge/tip-badge'
import { BillingPricePreview } from '@/components/custom/billing-price-preview'
import Combobox, { ComboboxItem } from '@/components/form/combobox'
import FormLabelMust from '@/components/form/form-label-must'
import GrafanaIframe from '@/components/layout/embed/grafana-iframe'

import { Resource, ResourceVGPU } from '@/services/api/resource'
import { queryResourceNetworks, queryResourceVGPU, queryResources } from '@/services/query/resource'

import { gpuDependentDefaults } from '@/utils/form'
import { configGrafanaOverviewAtom } from '@/utils/store/config'

import { Card, CardContent, CardHeader } from '../ui/card'

const blockedNonNegativeIntegerInputKeys = new Set(['-', '+', 'e', 'E', '.'])

interface ResourceFormFieldsProps<T extends FieldValues> {
  form: UseFormReturn<T>
  cpuPath: FieldPath<T>
  memoryPath: FieldPath<T>
  gpuCountPath: FieldPath<T>
  gpuModelPath: FieldPath<T>
  rdmaPath?: {
    rdmaEnabled: FieldPath<T>
    rdmaLabel: FieldPath<T>
  }
  vgpuPath?: {
    vgpuEnabled: FieldPath<T>
    vgpuModels: FieldPath<T>
  }
  children?: ReactNode
  showBilling?: boolean
  quantityFields?: ReactNode
}

export function ResourceFormFields<T extends FieldValues>({
  form,
  cpuPath,
  memoryPath,
  gpuCountPath,
  gpuModelPath,
  rdmaPath,
  vgpuPath,
  children,
  showBilling = true,
  quantityFields,
}: ResourceFormFieldsProps<T>) {
  const { t } = useTranslation()
  const gpuCount = form.watch(gpuCountPath)
  const cpu = form.watch(cpuPath)
  const memory = form.watch(memoryPath)
  const gpuModel = form.watch(gpuModelPath)
  const rdmaEnabled = rdmaPath ? form.watch(rdmaPath.rdmaEnabled) : false
  const rdmaLabel = rdmaPath ? form.watch(rdmaPath.rdmaLabel) : undefined
  const vgpuEnabled = vgpuPath ? form.watch(vgpuPath.vgpuEnabled) : false
  const vgpuModels = (vgpuPath ? form.watch(vgpuPath.vgpuModels) : undefined) as
    | Array<{ label?: string; value?: number }>
    | undefined
  const grafanaOverview = useAtomValue(configGrafanaOverviewAtom)
  const clearDeviceOptions = () => {
    const paths = {
      'network.enabled': rdmaPath?.rdmaEnabled,
      'network.model': rdmaPath?.rdmaLabel,
      'vgpu.enabled': vgpuPath?.vgpuEnabled,
      'vgpu.models': vgpuPath?.vgpuModels,
    }
    for (const key of Object.keys(gpuDependentDefaults) as (keyof typeof paths)[]) {
      const path = paths[key]
      if (path) {
        form.setValue(path, gpuDependentDefaults[key] as PathValue<T, typeof path>, {
          shouldDirty: true,
          shouldValidate: true,
        })
      }
    }
  }
  const registerNonNegativeIntegerInput = (path: FieldPath<T>) => {
    const registration = form.register(path, { valueAsNumber: true })

    return {
      ...registration,
      min: 0,
      step: 1,
      onKeyDown: (event: KeyboardEvent<HTMLInputElement>) => {
        if (blockedNonNegativeIntegerInputKeys.has(event.key)) {
          event.preventDefault()
        }
      },
      onChange: (event: ChangeEvent<HTMLInputElement>) => {
        const value = event.target.value
        if (value !== '' && Number(value) < 0) {
          event.target.value = '0'
        }
        const result = registration.onChange(event)
        if (path === gpuCountPath && !(Number(value) > 0)) clearDeviceOptions()
        return result
      },
    }
  }

  // 获取可用资源列表
  const { data: resources } = useQuery({
    ...queryResources(true),
    retry: false,
    select: (res) => {
      return [...res.data]
        .sort((a, b) => {
          return b.amountSingleMax - a.amountSingleMax
        })
        .filter((item) => item.amountSingleMax > 0 && (!item.type || item.type === 'gpu'))
        .map(
          (item) =>
            ({
              value: item.name,
              label: item.label,
              detail: item,
            }) as ComboboxItem<Resource>
        )
    },
  })
  const resourceOptions = resources ?? []

  const billingEntry = useMemo(() => {
    const resourceList: Record<string, string> = {}
    if (typeof cpu === 'number' && cpu > 0) {
      resourceList.cpu = `${cpu}`
    }
    if (typeof memory === 'number' && memory > 0) {
      resourceList.memory = `${memory}Gi`
    }
    if (typeof gpuCount === 'number' && gpuCount > 0 && typeof gpuModel === 'string' && gpuModel) {
      resourceList[gpuModel] = `${gpuCount}`
    }
    if (gpuCount > 0 && rdmaEnabled && typeof rdmaLabel === 'string' && rdmaLabel) {
      resourceList[rdmaLabel] = '1'
    }
    if (gpuCount > 0 && vgpuEnabled && Array.isArray(vgpuModels)) {
      vgpuModels.forEach((model: { label?: string; value?: number }) => {
        const label = model?.label
        const value = model?.value
        if (typeof label === 'string' && label && typeof value === 'number' && value > 0) {
          resourceList[label] = `${value}`
        }
      })
    }
    return [
      {
        resourceList,
      },
    ]
  }, [cpu, memory, gpuCount, gpuModel, rdmaEnabled, rdmaLabel, vgpuEnabled, vgpuModels])

  return (
    <>
      <div className="grid grid-cols-1 items-start gap-3 sm:grid-cols-3">
        {quantityFields ?? (
          <>
            <FormField
              control={form.control}
              name={cpuPath}
              render={() => (
                <FormItem>
                  <FormLabel>
                    {t('resourceForm.cpuLabel')}
                    <FormLabelMust />
                  </FormLabel>
                  <FormControl>
                    <Input type="number" {...registerNonNegativeIntegerInput(cpuPath)} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name={memoryPath}
              render={() => (
                <FormItem>
                  <FormLabel>
                    {t('resourceForm.memoryLabel')}
                    <FormLabelMust />
                  </FormLabel>
                  <FormControl>
                    <Input type="number" {...registerNonNegativeIntegerInput(memoryPath)} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          </>
        )}
        <FormField
          control={form.control}
          name={gpuCountPath}
          render={() => (
            <FormItem>
              <FormLabel>
                {t('resourceForm.gpuCountLabel')}
                <FormLabelMust />
              </FormLabel>
              <FormControl>
                <Input type="number" {...registerNonNegativeIntegerInput(gpuCountPath)} />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
      </div>
      <FormField
        control={form.control}
        name={gpuModelPath}
        render={({ field }) => (
          <FormItem hidden={gpuCount === 0}>
            <FormLabel>
              {t('resourceForm.gpuModelLabel')}
              <FormLabelMust />
            </FormLabel>
            <FormControl>
              <Combobox
                items={resourceOptions}
                renderLabel={(item) => (
                  <div className="flex w-full flex-row items-center justify-between gap-3">
                    <p>{item.label}</p>
                    <TipBadge
                      title={t('resourceForm.gpuTip', {
                        max: item.detail?.amountSingleMax,
                      })}
                      className="bg-highlight-purple/15 text-highlight-purple"
                    />
                  </div>
                )}
                current={field.value ?? ''}
                handleSelect={(value) => {
                  if (field.value === value) return
                  field.onChange(value)
                  clearDeviceOptions()
                }}
                formTitle={t('resourceForm.gpuComboboxTitle')}
              />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      {gpuCount > 0 && rdmaPath && (
        <RDMAFormFields
          form={form}
          resources={resourceOptions}
          resourcesLoaded={resources !== undefined}
          gpuModelPath={gpuModelPath}
          rdmaPath={rdmaPath}
        />
      )}
      {gpuCount > 0 && vgpuPath && (
        <VGPUFormFields
          form={form}
          resources={resourceOptions}
          gpuModelPath={gpuModelPath}
          vgpuPath={vgpuPath}
        />
      )}
      {children}
      <div>
        <Sheet>
          <SheetTrigger asChild>
            <Button type="button" variant="secondary" className="cursor-pointer">
              <ChartNoAxesColumn className="size-4" />
              {t('resourceForm.freeResourceButton')}
            </Button>
          </SheetTrigger>
          <SheetContent className="sm:max-w-4xl">
            <SheetHeader>
              <SheetTitle>{t('resourceForm.freeResourceSheetTitle')}</SheetTitle>
            </SheetHeader>
            <div className="h-[calc(100vh-6rem)] w-full px-4">
              <GrafanaIframe baseSrc={grafanaOverview.schedule} />
            </div>
          </SheetContent>
        </Sheet>
      </div>
      {showBilling && <BillingPricePreview entries={billingEntry} />}
    </>
  )
}

function RDMAFormFields<T extends FieldValues>({
  form,
  resources,
  resourcesLoaded,
  gpuModelPath,
  rdmaPath,
}: {
  form: UseFormReturn<T>
  resources: ComboboxItem<Resource>[]
  resourcesLoaded: boolean
  gpuModelPath: FieldPath<T>
  rdmaPath: {
    rdmaEnabled: FieldPath<T>
    rdmaLabel: FieldPath<T>
  }
}) {
  const { t } = useTranslation()
  const gpuModel = form.watch(gpuModelPath)
  const rdmaEnabled = form.watch(rdmaPath.rdmaEnabled)
  const rdmaLabel = form.watch(rdmaPath.rdmaLabel)
  const gpuID = useMemo(() => {
    if (typeof gpuModel === 'string' && gpuModel) {
      const gpu = resources?.find((item) => item.value === gpuModel)
      return gpu?.detail?.ID ?? 0
    }
    return 0
  }, [gpuModel, resources])

  // 获取给定的 GPU 型号对应的网络资源列表
  const { data: networks } = useQuery({
    ...queryResourceNetworks(gpuID),
    enabled: gpuID > 0,
    select: (res) =>
      (res.data ?? [])
        .filter((item) => item.amountSingleMax > 0)
        .map(
          (item) =>
            ({
              value: item.name,
              label: item.label,
              detail: item,
            }) as ComboboxItem<Resource>
        ),
  })

  useEffect(() => {
    const selectedNetwork = typeof rdmaLabel === 'string' ? rdmaLabel : ''
    const clearRDMA = () => {
      if (rdmaEnabled) {
        form.setValue(rdmaPath.rdmaEnabled, false as PathValue<T, FieldPath<T>>, {
          shouldDirty: true,
          shouldValidate: true,
        })
      }
      if (selectedNetwork) {
        form.setValue(rdmaPath.rdmaLabel, undefined as PathValue<T, FieldPath<T>>, {
          shouldDirty: true,
          shouldValidate: true,
        })
      }
    }

    if (!gpuModel || (resourcesLoaded && gpuID === 0)) {
      clearRDMA()
      return
    }
    if (!networks) {
      return
    }

    const selectedNetworkExists =
      selectedNetwork !== '' && networks.some((item) => item.value === selectedNetwork)
    if (networks.length === 0 || (selectedNetwork && !selectedNetworkExists)) {
      clearRDMA()
    }
  }, [
    form,
    gpuID,
    gpuModel,
    networks,
    rdmaEnabled,
    rdmaLabel,
    rdmaPath.rdmaEnabled,
    rdmaPath.rdmaLabel,
    resourcesLoaded,
  ])

  return (
    <>
      {networks && networks.length > 0 && (
        <div className="flex flex-col gap-1.5">
          <FormField
            control={form.control}
            name={rdmaPath.rdmaEnabled}
            render={({ field }) => (
              <FormItem>
                <div className="flex flex-row items-center justify-between space-y-0 space-x-0">
                  <FormLabel>
                    {t('resourceForm.rdmaLabel')}
                    <TooltipProvider delayDuration={100}>
                      <Tooltip>
                        <TooltipTrigger asChild>
                          <CircleHelpIcon className="text-muted-foreground size-4 hover:cursor-help" />
                        </TooltipTrigger>
                        <TooltipContent>
                          <h2 className="mb-0.5 font-semibold">
                            {t('resourceForm.tooltip.title')}
                          </h2>
                          <p>{t('resourceForm.tooltip.line1')}</p>
                          <p>{t('resourceForm.tooltip.line2')}</p>
                          <p>{t('resourceForm.tooltip.line3')}</p>
                          <p>{t('resourceForm.tooltip.line4')}</p>
                          <p>{t('resourceForm.tooltip.line5')}</p>
                        </TooltipContent>
                      </Tooltip>
                    </TooltipProvider>
                  </FormLabel>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={(value) => field.onChange(value)}
                    />
                  </FormControl>
                </div>
                <FormMessage />
              </FormItem>
            )}
          />
          {rdmaEnabled && (
            <FormField
              control={form.control}
              name={rdmaPath.rdmaLabel}
              render={({ field }) => (
                <FormItem>
                  <FormControl>
                    <Combobox
                      items={networks}
                      renderLabel={(item) => (
                        <div className="flex w-full flex-row items-center justify-between gap-3">
                          <p>{item.label}</p>
                        </div>
                      )}
                      current={field.value ?? ''}
                      handleSelect={(value) => {
                        field.onChange(value)
                      }}
                      formTitle={t('resourceForm.rdmaNetworkTitle')}
                    />
                  </FormControl>
                  <FormDescription>
                    {t('resourceForm.rdmaDescription', {
                      field: 'RDMA',
                    })}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
          )}
        </div>
      )}
    </>
  )
}

function VGPUFormFields<T extends FieldValues>({
  form,
  resources,
  gpuModelPath,
  vgpuPath,
}: {
  form: UseFormReturn<T>
  resources: ComboboxItem<Resource>[]
  gpuModelPath: FieldPath<T>
  vgpuPath: {
    vgpuEnabled: FieldPath<T>
    vgpuModels: FieldPath<T>
  }
}) {
  const { t } = useTranslation()
  const gpuModel = form.watch(gpuModelPath)
  const vgpuEnabled = form.watch(vgpuPath.vgpuEnabled)
  const vgpuModels = form.watch(vgpuPath.vgpuModels) as
    | Array<{ label: string; value: number }>
    | undefined

  const gpuID = useMemo(() => {
    if (gpuModel) {
      const gpu = resources?.find((item) => item.value === gpuModel)
      return gpu?.detail?.ID ?? 0
    }
    return 0
  }, [gpuModel, resources])

  // 获取给定的 GPU 型号对应的 VGPU 资源列表
  const { data: vgpuResources } = useQuery({
    ...queryResourceVGPU(gpuID),
    enabled: gpuID > 0,
    select: (res) =>
      (res.data ?? [])
        .filter((item) => item.vgpuResource)
        .map(
          (item) =>
            ({
              value: item.vgpuResource!.name,
              label: item.vgpuResource!.label,
              detail: item,
            }) as ComboboxItem<ResourceVGPU>
        ),
  })

  useEffect(() => {
    if (!vgpuResources) return

    const selectedModels = vgpuModels ?? []
    const validModels = vgpuResources.length
      ? selectedModels.filter(
          ({ label }) => !label || vgpuResources.some((item) => item.value === label)
        )
      : []
    if (validModels.length !== selectedModels.length) {
      form.setValue(vgpuPath.vgpuModels, validModels as PathValue<T, FieldPath<T>>, {
        shouldDirty: true,
        shouldValidate: true,
      })
    }
    if (vgpuEnabled && !vgpuResources.length) {
      form.setValue(vgpuPath.vgpuEnabled, false as PathValue<T, FieldPath<T>>, {
        shouldDirty: true,
        shouldValidate: true,
      })
    }
  }, [form, vgpuEnabled, vgpuModels, vgpuPath.vgpuEnabled, vgpuPath.vgpuModels, vgpuResources])

  const setModels = (models: typeof vgpuModels) =>
    form.setValue(vgpuPath.vgpuModels, models as PathValue<T, FieldPath<T>>, {
      shouldDirty: true,
      shouldValidate: form.formState.isSubmitted,
    })
  const addVGPUModel = () => {
    form.clearErrors(vgpuPath.vgpuEnabled)
    setModels([...(vgpuModels ?? []), { label: '', value: 1 }])
  }
  const removeVGPUModel = (index: number) =>
    setModels((vgpuModels ?? []).filter((_, i) => i !== index))
  return (
    <>
      {vgpuResources && vgpuResources.length > 0 && (
        <div className="flex flex-col gap-1.5">
          <FormField
            control={form.control}
            name={vgpuPath.vgpuEnabled}
            render={({ field }) => (
              <FormItem>
                <div className="flex flex-row items-center justify-between space-y-0 space-x-0">
                  <FormLabel>
                    {t('resourceForm.vgpuLabel')}
                    <TooltipProvider delayDuration={100}>
                      <Tooltip>
                        <TooltipTrigger asChild>
                          <CircleHelpIcon className="text-muted-foreground size-4 hover:cursor-help" />
                        </TooltipTrigger>
                        <TooltipContent>
                          <h2 className="mb-0.5 font-semibold">{t('resourceForm.vgpuTitle')}</h2>
                          <p>{t('resourceForm.vgpuEnable')}</p>
                          <p>{t('resourceForm.vgpuHint')}</p>
                        </TooltipContent>
                      </Tooltip>
                    </TooltipProvider>
                  </FormLabel>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={(value) => field.onChange(value)}
                    />
                  </FormControl>
                </div>
                <FormMessage />
              </FormItem>
            )}
          />
          {vgpuEnabled && (
            <Card>
              <CardHeader className="flex items-center justify-between">
                <FormLabel>{t('resourceForm.vgpuTitle')}</FormLabel>
                <Button type="button" variant="outline" size="sm" onClick={addVGPUModel}>
                  <Plus className="mr-1 size-4" />
                  {t('resourceForm.vgpuAdd')}
                </Button>
              </CardHeader>
              {!!vgpuModels?.length && (
                <CardContent className="grid grid-cols-1 gap-3">
                  {vgpuModels.map((model, index: number) => (
                    <div key={index} className="flex w-full flex-row items-end gap-2">
                      <FormField
                        control={form.control}
                        name={`${vgpuPath.vgpuModels}.${index}.label` as FieldPath<T>}
                        render={({ field }) => (
                          <FormItem className="min-w-0 flex-1">
                            <FormLabel hidden={index > 0}>{t('resourceForm.vgpuType')}</FormLabel>
                            <FormControl>
                              <Combobox
                                items={vgpuResources}
                                renderLabel={(item) => (
                                  <div className="flex w-full flex-row items-center justify-between gap-3">
                                    <p>{item.label}</p>
                                  </div>
                                )}
                                current={model.label ?? ''}
                                handleSelect={(value) => {
                                  field.onChange(value)
                                  void form.trigger(vgpuPath.vgpuModels)
                                }}
                                formTitle={t('resourceForm.vgpuType')}
                              />
                            </FormControl>
                            <FormMessage />
                          </FormItem>
                        )}
                      />
                      <FormField
                        control={form.control}
                        name={`${vgpuPath.vgpuModels}.${index}.value` as FieldPath<T>}
                        render={({ field }) => (
                          <FormItem className="w-24 sm:w-36">
                            <FormLabel hidden={index > 0}>
                              {t('resourceForm.vgpuQuantity')}
                            </FormLabel>
                            <FormControl>
                              <Input
                                type="number"
                                min={1}
                                step={1}
                                name={field.name}
                                ref={field.ref}
                                onBlur={field.onBlur}
                                value={Number.isNaN(model.value) ? '' : model.value}
                                onChange={(e) => {
                                  field.onChange(e.target.valueAsNumber)
                                  void form.trigger(field.name)
                                }}
                              />
                            </FormControl>
                            <FormMessage />
                          </FormItem>
                        )}
                      />
                      <Button
                        type="button"
                        variant="outline"
                        size="icon"
                        aria-label={t('resourceForm.vgpuRemove')}
                        onClick={() => removeVGPUModel(index)}
                      >
                        <Trash2 className="size-4" />
                      </Button>
                    </div>
                  ))}
                </CardContent>
              )}
            </Card>
          )}
        </div>
      )}
    </>
  )
}
