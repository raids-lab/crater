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
import {
  FieldPath,
  FieldPathByValue,
  FieldValues,
  PathValue,
  UseFormReturn,
  useFormContext,
  useWatch,
} from 'react-hook-form'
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

import {
  Resource,
  ResourceVGPU,
  apiResourceList,
  apiResourceNetworks,
  apiResourceVGPUList,
} from '@/services/api/resource'

import {
  ResourceSchema,
  TaskSchema,
  convertToResourceList,
  gpuDependentDefaults,
  resourceSchema,
} from '@/utils/form'
import { configGrafanaOverviewAtom } from '@/utils/store/config'

import { Card, CardContent, CardHeader } from '../ui/card'

const blockedNonNegativeIntegerInputKeys = new Set(['-', '+', 'e', 'E', '.'])

type ResourceFormEntry = { label?: string; resource: unknown; replicas: number }

export function ResourceFormPricePreview({
  entries,
  serving = false,
}: {
  entries: ResourceFormEntry[]
  serving?: boolean
}) {
  const tasks = entries.map(({ resource, ...entry }) => {
    const { data } = resourceSchema.safeParse(resource)
    const complete =
      data &&
      (!serving || (data.cpu > 0 && data.memory > 0 && data.gpu.count > 0)) &&
      (data.gpu.count === 0 ||
        (data.gpu.model &&
          (!data.network.enabled || data.network.model) &&
          (!data.vgpu.enabled || data.vgpu.models?.length)))
    return { ...entry, resources: complete ? convertToResourceList(data) : undefined }
  })
  return <BillingPricePreview tasks={tasks} serving={serving} />
}

export function DistributedResourcePricePreview({
  psLabel,
}: {
  psLabel: 'billing.preview.master' | 'billing.preview.ps'
}) {
  const { t } = useTranslation()
  const { control } = useFormContext<{ ps: TaskSchema; worker: TaskSchema }>()
  const [ps, worker] = useWatch({ control, name: ['ps', 'worker'] })
  return (
    <ResourceFormPricePreview
      entries={[
        { label: t(psLabel), resource: ps.resource, replicas: ps.replicas },
        {
          label: t('billing.preview.worker'),
          resource: worker.resource,
          replicas: worker.replicas,
        },
      ]}
    />
  )
}

function InlineResourcePrice<T extends FieldValues>({
  form,
  path,
}: {
  form: UseFormReturn<T>
  path: FieldPath<T>
}) {
  const resource = useWatch({ control: form.control, name: path })
  return <ResourceFormPricePreview entries={[{ resource, replicas: 1 }]} />
}

export function ResourceFormFields<T extends FieldValues>({
  form,
  name,
  pricePreview = true,
  extendedResources = true,
  gpuOptions,
  minimum = 0,
  children,
}: {
  form: UseFormReturn<T>
  name: FieldPathByValue<T, ResourceSchema>
  pricePreview?: boolean
  extendedResources?: boolean
  gpuOptions?: ComboboxItem<Resource>[]
  minimum?: number
  children?: ReactNode
}) {
  const { t } = useTranslation()
  const path = (field: string) => `${name}.${field}` as FieldPath<T>
  const cpuPath = path('cpu')
  const memoryPath = path('memory')
  const gpuCountPath = path('gpu.count')
  const gpuModelPath = path('gpu.model')
  const rdmaPath = {
    rdmaEnabled: path('network.enabled'),
    rdmaLabel: path('network.model'),
  }
  const vgpuPath = {
    vgpuEnabled: path('vgpu.enabled'),
    vgpuModels: path('vgpu.models'),
  }
  const [gpuCount, gpuModel] = useWatch({
    control: form.control,
    name: [gpuCountPath, gpuModelPath],
  })
  const grafanaOverview = useAtomValue(configGrafanaOverviewAtom)
  const registerNonNegativeIntegerInput = (path: FieldPath<T>) => {
    const registration = form.register(path, { valueAsNumber: true })

    return {
      ...registration,
      min: minimum,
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
        return registration.onChange(event)
      },
    }
  }

  // 获取可用资源列表
  const { data: resources } = useQuery({
    queryKey: ['resources', 'list'],
    queryFn: () => apiResourceList(true),
    enabled: gpuOptions === undefined,
    select: (res) => {
      return res.data
        .sort((a, b) => {
          return b.amountSingleMax - a.amountSingleMax
        })
        .filter((item) => item.amountSingleMax > 0)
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
  const resourceOptions = gpuOptions ?? resources ?? []
  const gpuLimit = gpuOptions?.find((item) => item.value === gpuModel)?.detail?.amountSingleMax

  return (
    <>
      <div className="grid grid-cols-1 items-start gap-3 sm:grid-cols-3">
        {(
          [
            [cpuPath, 'resourceForm.cpuLabel'],
            [memoryPath, 'resourceForm.memoryLabel'],
            [gpuCountPath, 'resourceForm.gpuCountLabel', gpuLimit],
          ] as const
        ).map(([path, label, max]) => (
          <FormField
            key={path}
            control={form.control}
            name={path}
            render={() => (
              <FormItem>
                <FormLabel>
                  {t(label)}
                  <FormLabelMust />
                </FormLabel>
                <FormControl>
                  <Input type="number" max={max} {...registerNonNegativeIntegerInput(path)} />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
        ))}
      </div>
      <FormField
        control={form.control}
        name={gpuModelPath}
        render={({ field }) => (
          <FormItem hidden={minimum === 0 && gpuCount === 0}>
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
                disabled={gpuOptions?.length === 0}
                handleSelect={(value) => {
                  if (field.value === value) return
                  field.onChange(value)
                  if (extendedResources) {
                    for (const [fieldName, value] of Object.entries(gpuDependentDefaults)) {
                      const fieldPath = path(fieldName)
                      form.setValue(fieldPath, value as PathValue<T, typeof fieldPath>, {
                        shouldDirty: true,
                        shouldValidate: true,
                      })
                    }
                  }
                }}
                formTitle={t('resourceForm.gpuComboboxTitle')}
              />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      {extendedResources && (
        <RDMAFormFields
          form={form}
          resources={resourceOptions}
          resourcesLoaded={resources !== undefined}
          gpuModelPath={gpuModelPath}
          rdmaPath={rdmaPath}
        />
      )}
      {extendedResources && (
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
      {pricePreview && <InlineResourcePrice form={form} path={name} />}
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
    queryKey: ['resources', 'networks', 'list', gpuID],
    queryFn: () => apiResourceNetworks(gpuID),
    enabled: gpuID > 0,
    select: (res) =>
      res.data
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
    queryKey: ['resources', 'vgpu', 'list', gpuID],
    queryFn: () => apiResourceVGPUList(gpuID),
    enabled: gpuID > 0,
    select: (res) =>
      res.data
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

  const addVGPUModel = () => {
    const currentModels = (form.getValues(vgpuPath.vgpuModels) || []) as Array<{
      label: string
      value: number
    }>
    // @ts-expect-error - 忽略类型检查错误
    form.setValue(vgpuPath.vgpuModels, [...currentModels, { label: '', value: 0 }])
  }

  const removeVGPUModel = (index: number) => {
    const currentModels = (form.getValues(vgpuPath.vgpuModels) || []) as Array<{
      label: string
      value: number
    }>
    const newModels = currentModels.filter((_, i: number) => i !== index)
    // @ts-expect-error - 忽略类型检查错误
    form.setValue(vgpuPath.vgpuModels, newModels)
  }

  const updateVGPUModel = (index: number, field: 'label' | 'value', newValue: string | number) => {
    const currentModels = (form.getValues(vgpuPath.vgpuModels) || []) as Array<{
      label: string
      value: number
    }>
    const updatedModels = [...currentModels]
    if (field === 'label') {
      updatedModels[index] = { ...updatedModels[index], label: newValue as string }
    } else {
      updatedModels[index] = { ...updatedModels[index], value: newValue as number }
    }
    // @ts-expect-error - 忽略类型检查错误
    form.setValue(vgpuPath.vgpuModels, updatedModels)
  }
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
                    vGPU
                    <TooltipProvider delayDuration={100}>
                      <Tooltip>
                        <TooltipTrigger asChild>
                          <CircleHelpIcon className="text-muted-foreground size-4 hover:cursor-help" />
                        </TooltipTrigger>
                        <TooltipContent>
                          <h2 className="mb-0.5 font-semibold">vGPU 配置</h2>
                          <p>启用 vGPU 支持</p>
                          <p>可以配置多个维度的 vGPU 限制，如显存限制、算力限制等</p>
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
                <FormLabel>vGPU 配置</FormLabel>
                <Button type="button" variant="outline" size="sm" onClick={addVGPUModel}>
                  <Plus className="mr-1 size-4" />
                  添加配置
                </Button>
              </CardHeader>
              {!!vgpuModels?.length && (
                <CardContent className="grid grid-cols-1 gap-3">
                  {vgpuModels.map((model, index: number) => (
                    <div key={index} className="flex w-full flex-row items-end gap-2">
                      <FormField
                        control={form.control}
                        // @ts-expect-error Ignore
                        name={`${vgpuPath.vgpuModels}.${index}.label`}
                        render={() => (
                          <FormItem className="flex-1">
                            <FormLabel hidden={index > 0}>vGPU 类型</FormLabel>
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
                                  updateVGPUModel(index, 'label', value)
                                }}
                                formTitle="虚拟 GPU 类型"
                              />
                            </FormControl>
                            <FormMessage />
                          </FormItem>
                        )}
                      />
                      <FormField
                        control={form.control}
                        // @ts-expect-error Ignore
                        name={`${vgpuPath.vgpuModels}.${index}.value`}
                        render={() => (
                          <FormItem>
                            <FormLabel hidden={index > 0}>数量</FormLabel>
                            <FormControl>
                              <Input
                                type="number"
                                value={model.value}
                                onChange={(e) =>
                                  updateVGPUModel(index, 'value', parseInt(e.target.value) || 0)
                                }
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
