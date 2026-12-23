// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { useQuery } from '@tanstack/react-query'
import { Plus, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { type FieldPath, useFieldArray, useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { FormField, FormItem } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'

import Combobox from '@/components/form/combobox'
import { useImageFilters } from '@/components/form/image-form-field'
import ImageItem from '@/components/form/image-item'
import { ResourceFormFields } from '@/components/form/resource-form-field'

import { apiGetNodes } from '@/services/api/cluster'
import { JobType } from '@/services/api/vcjob'
import { queryBaseImages } from '@/services/query/image'

import { Hint } from './common'
import {
  type FormValues,
  type NodePortRange,
  exposures,
  imageArchitectures,
  probeDefaults,
  probes,
  rolloutDefaults,
  timings,
} from './model'

const grid = 'grid items-start gap-4 sm:grid-cols-2'
function Field({
  name,
  label,
  numeric,
  optionalNumber,
  help,
  readOnly,
}: {
  name: FieldPath<FormValues>
  label: string
  numeric?: boolean
  optionalNumber?: NodePortRange
  help?: string
  readOnly?: boolean
}) {
  const form = useFormContext<FormValues>()
  const { error } = form.getFieldState(name, form.formState)
  return (
    <div className="min-w-0 space-y-2 text-sm">
      <div className="flex items-center gap-1.5">
        <label className="font-medium" htmlFor={name}>
          {label}
        </label>
        <Hint text={help} />
      </div>
      <Input
        id={name}
        type={numeric || optionalNumber ? 'number' : 'text'}
        min={optionalNumber?.min}
        max={optionalNumber?.max}
        readOnly={readOnly}
        className={readOnly ? 'bg-muted text-muted-foreground' : undefined}
        aria-invalid={!!error}
        {...form.register(
          name,
          optionalNumber
            ? { setValueAs: (v) => (v == null || v === '' ? undefined : Number(v)) }
            : { valueAsNumber: !!numeric }
        )}
      />
      {error && (
        <p role="alert" className="text-destructive text-sm">
          {error.message}
        </p>
      )}
    </div>
  )
}
function Choice<T extends string>({
  label,
  help,
  options,
  value,
  change,
}: {
  label: string
  help?: string
  options: readonly T[]
  value: T
  change: (value: T) => void
}) {
  const { t } = useTranslation()
  return (
    <div className="min-w-0 space-y-2 text-sm">
      <div className="flex items-center gap-1.5 font-medium">
        {label}
        <Hint text={help} />
      </div>
      <Select value={value} onValueChange={(v) => change(v as T)}>
        <SelectTrigger className="w-full" aria-label={label}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {options.map((v) => (
            <SelectItem value={v} key={v}>
              {t(v === 'image' ? 'deployments.imageMode' : 'deployments.' + v)}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}
function Toggle({
  label,
  help,
  checked,
  change,
}: {
  label: string
  help: string
  checked: boolean
  change: (v: boolean) => void
}) {
  return (
    <div className="flex items-center gap-2 text-sm font-medium">
      <Switch checked={checked} onCheckedChange={change} aria-label={label} />
      {label}
      <Hint text={help} />
    </div>
  )
}
function Remove({ onClick }: { onClick: () => void }) {
  const { t } = useTranslation()
  return (
    <Button
      type="button"
      className="mt-7"
      variant="ghost"
      size="icon"
      aria-label={t('deployments.remove')}
      onClick={onClick}
    >
      <Trash2 />
    </Button>
  )
}
function Add({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <Button type="button" variant="outline" size="sm" onClick={onClick}>
      <Plus />
      {label}
    </Button>
  )
}
export function Pairs({ name }: { name: 'env' | 'nodeSelector' | 'extra' }) {
  const { t } = useTranslation()
  const { control } = useFormContext<FormValues>()
  const { fields, append, remove } = useFieldArray({ control, name })
  return (
    <div className="space-y-3">
      {fields.map((f, i) => (
        <div key={f.id} className="grid grid-cols-[1fr_1fr_auto] gap-2">
          <Field name={`${name}.${i}.name`} label={t('deployments.key')} />
          <Field name={`${name}.${i}.value`} label={t('deployments.value')} />
          <Remove onClick={() => remove(i)} />
        </div>
      ))}
      <Add label={t('deployments.add.' + name)} onClick={() => append({ name: '', value: '' })} />
    </div>
  )
}
const hostname = 'kubernetes.io/hostname'
export function NodeFields() {
  const { t } = useTranslation()
  const { watch, setValue } = useFormContext<FormValues>()
  const nodes = useQuery({
    queryKey: ['cluster', 'nodes', 'brief'],
    queryFn: () => apiGetNodes(),
    retry: false,
    select: (res) => res.data.map(({ name }) => ({ value: name, label: name })),
  })
  const pairs = watch('nodeSelector')
  const current = pairs.find((pair) => pair.name === hostname)?.value ?? ''
  const change = (value: string) => {
    const next = pairs.filter((pair) => pair.name !== hostname)
    if (value) next.push({ name: hostname, value })
    setValue('nodeSelector', next, { shouldDirty: true, shouldValidate: true })
  }
  return (
    <div className="grid grid-cols-1 gap-4">
      <div className="flex min-w-0 items-center gap-2">
        <FormItem className="min-w-0 flex-1">
          <Combobox
            items={nodes.data ?? []}
            current={current}
            formTitle={t('deployments.node')}
            handleSelect={change}
          />
        </FormItem>
        {current && (
          <Button type="button" variant="outline" onClick={() => change('')}>
            {t('deployments.anyNode')}
          </Button>
        )}
      </div>
      <p className="text-muted-foreground text-xs">{t('deployments.nodeHint')}</p>
      <Pairs name="nodeSelector" />
    </div>
  )
}
export function BasicFields({ editing }: { editing: boolean }) {
  const { t } = useTranslation()
  const form = useFormContext<FormValues>()
  const { data: images = [] } = useQuery(queryBaseImages(JobType.Custom))
  const filters = useImageFilters()
  const {
    setValue,
    watch,
    formState: { errors },
  } = form
  const raw = watch('raw')
  const image = watch('image.imageLink')
  const selectImage = (imageLink: string) => {
    if (imageLink === image) return
    const selected = images.find((item) => item.value === imageLink)
    const archs = imageArchitectures(selected?.detail?.archs ?? [])
    setValue('image', { imageLink, archs }, { shouldDirty: true, shouldValidate: true })
    const selectors = form.getValues('nodeSelector')
    const compatible = selectors.filter(
      ({ name, value }) => name !== 'kubernetes.io/arch' || archs.includes(value)
    )
    if (compatible.length !== selectors.length)
      setValue('nodeSelector', compatible, { shouldDirty: true, shouldValidate: true })
  }
  return (
    <>
      <Field
        label={t('deployments.name')}
        name="name"
        readOnly={editing}
        help={t('deployments.nameHint')}
      />
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-1.5 text-sm font-medium">
          {t('deployments.resources')} <Hint text={t('deployments.resourcesHint')} />
        </div>
        <Toggle
          label={t('deployments.raw')}
          help={t('deployments.rawHint')}
          checked={raw}
          change={(next) => {
            if (next) {
              setValue('cpuQuantity', String(watch('cpu')))
              setValue('memoryQuantity', watch('memory') + 'Gi')
            } else {
              const cpu = watch('cpuQuantity'),
                memory = watch('memoryQuantity')
              if (!/^\d+$/.test(cpu) || !/^\d+Gi$/.test(memory)) {
                form.setError('cpuQuantity', { message: t('deployments.rawHint') })
                return
              }
              setValue('cpu', Number(cpu))
              setValue('memory', parseInt(memory))
            }
            form.clearErrors(['cpu', 'memory', 'cpuQuantity', 'memoryQuantity'])
            setValue('raw', next)
          }}
        />
      </div>
      <div className="space-y-4">
        <ResourceFormFields
          quantityFields={
            raw ? (
              <>
                <Field name="cpuQuantity" label={t('deployments.cpu')} />
                <Field name="memoryQuantity" label={t('deployments.memory')} />
              </>
            ) : undefined
          }
          form={form}
          cpuPath="cpu"
          memoryPath="memory"
          gpuCountPath="gpuCount"
          gpuModelPath="gpuModel"
          rdmaPath={{ rdmaEnabled: 'network.enabled', rdmaLabel: 'network.model' }}
          vgpuPath={{ vgpuEnabled: 'vgpu.enabled', vgpuModels: 'vgpu.models' }}
          showBilling={false}
        />
      </div>
      <Pairs name="extra" />
      <Field name="shmSize" label={t('deployments.shmSize')} help={t('deployments.shmHint')} />
      <div className="min-w-0 space-y-2 border-t pt-4 text-sm">
        <label htmlFor="imageLink" className="font-medium">
          {t('deployments.containerImage')}
        </label>
        <div className="grid grid-cols-1 gap-2 xl:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
          <FormField
            control={form.control}
            name="image.imageLink"
            render={({ field }) => (
              <FormItem className="min-w-0">
                <Combobox
                  items={images}
                  current={images.some((item) => item.value === field.value) ? field.value : ''}
                  handleSelect={selectImage}
                  filters={filters}
                  renderLabel={(item) => <ImageItem item={item} />}
                  formTitle={t('imageFormField.comboboxFormTitle')}
                  popoverClassName="w-[min(36rem,calc(100vw-2rem))]"
                />
              </FormItem>
            )}
          />
          <Input
            id="imageLink"
            value={image}
            aria-invalid={!!errors.image?.imageLink}
            placeholder={t('deployments.imageHint')}
            onChange={(event) => selectImage(event.target.value)}
          />
        </div>
        {errors.image?.imageLink && (
          <p role="alert" className="text-destructive">
            {errors.image.imageLink.message}
          </p>
        )}
      </div>
    </>
  )
}
export function RolloutFields({ editing }: { editing: boolean }) {
  const { t } = useTranslation()
  const { watch, setValue } = useFormContext<FormValues>()
  const ha = watch('haMode')
  const strategy = watch('strategy.type')
  return (
    <>
      <div className={grid}>
        {!editing && (
          <Field
            name="replicas"
            label={t('deployments.replicas')}
            numeric
            help={t('deployments.zeroHint')}
          />
        )}
        <Choice
          label={t('deployments.haMode')}
          help={t('deployments.haHint')}
          options={['preferred', 'required'] as const}
          value={ha}
          change={(v) => {
            setValue('haMode', v)
            if (v === 'required' && strategy === 'RollingUpdate')
              setValue(
                'strategy',
                { type: strategy, ...rolloutDefaults(v) },
                { shouldValidate: true }
              )
          }}
        />
      </div>
      {ha === 'required' && strategy === 'RollingUpdate' && (
        <p className="text-muted-foreground text-sm">{t('deployments.requiredHint')}</p>
      )}
      <div className="flex items-center gap-1.5 border-t pt-4 text-sm font-medium">
        {t('deployments.strategy')} <Hint text={t('deployments.strategyHint')} />
      </div>
      <div className="grid items-start gap-4 sm:grid-cols-3">
        <Choice
          label={t('deployments.method')}
          value={strategy}
          options={['RollingUpdate', 'Recreate'] as const}
          change={(type) =>
            setValue(
              'strategy',
              type === 'Recreate' ? { type } : { type, ...rolloutDefaults(ha) },
              { shouldValidate: true }
            )
          }
        />
        {strategy === 'RollingUpdate' && (
          <>
            <Field
              name="strategy.maxSurge"
              label={t('deployments.surge')}
              help={t('deployments.surgeHint')}
            />
            <Field
              name="strategy.maxUnavailable"
              label={t('deployments.unavailable')}
              help={t('deployments.unavailableHint')}
            />
          </>
        )}
      </div>
    </>
  )
}
export function RuleFields({
  index: i,
  locked,
  range,
  onExposure,
}: {
  index: number
  locked: boolean
  range: NodePortRange
  onExposure?: (value: FormValues['ports'][number]['exposure']) => void
}) {
  const { t } = useTranslation()
  const { watch, setValue, clearErrors } = useFormContext<Pick<FormValues, 'ports'>>()
  const exposure = watch(`ports.${i}.exposure`)
  return (
    <div className="grid min-w-0 grid-cols-2 gap-3">
      <Field
        name={`ports.${i}.name`}
        label={t('deployments.portName')}
        readOnly={locked}
        help={t(locked ? 'deployments.lockedRule' : 'deployments.portHint')}
      />
      <Field name={`ports.${i}.port`} label={t('deployments.port')} numeric />
      <div className="col-span-2">
        <Choice
          label={t('deployments.exposure')}
          value={exposure}
          options={exposures}
          change={(next) => {
            if (next === exposure) return
            setValue(`ports.${i}.host`, undefined)
            setValue(`ports.${i}.nodePort`, undefined)
            clearErrors([`ports.${i}.host`, `ports.${i}.nodePort`])
            setValue(`ports.${i}.exposure`, next, { shouldDirty: true })
            onExposure?.(next)
          }}
        />
      </div>
      {exposure !== 'ClusterIP' && (
        <div className="col-span-2 space-y-1">
          {exposure === 'Ingress' ? (
            <Field name={`ports.${i}.host`} label={t('deployments.host')} />
          ) : (
            <Field
              name={`ports.${i}.nodePort`}
              label={t('deployments.nodePort')}
              optionalNumber={range}
            />
          )}
          <p className="text-muted-foreground text-xs">
            {exposure === 'Ingress'
              ? t('deployments.hostHint')
              : t('deployments.nodePortHint', range)}
          </p>
        </div>
      )}
    </div>
  )
}
export function NetworkFields({ range, editing }: { range: NodePortRange; editing: boolean }) {
  const { t } = useTranslation()
  const { watch, control, setValue } = useFormContext<FormValues>()
  const { fields, append, remove } = useFieldArray({ control, name: 'ports' })
  const [existing] = useState(() => new Set(fields.map((row) => row.id)))
  return (
    <>
      <p className="text-muted-foreground text-xs">{t('deployments.networkHint')}</p>
      {fields.map((row, i) => (
        <div
          className="grid grid-cols-[minmax(0,1fr)_auto] items-start gap-2 border-b pb-4"
          key={row.id}
        >
          <RuleFields index={i} locked={editing && existing.has(row.id)} range={range} />
          <Remove onClick={() => remove(i)} />
        </div>
      ))}
      <Add
        label={t('deployments.add.port')}
        onClick={() => append({ name: '', port: 8080, exposure: 'ClusterIP' })}
      />
      <Toggle
        label={t('deployments.pdb')}
        help={t('deployments.pdbHint')}
        checked={watch('pdb')}
        change={(v) => setValue('pdb', v)}
      />
    </>
  )
}
function Arguments({ name }: { name: 'command' | 'args' }) {
  const { t } = useTranslation()
  const {
    watch,
    register,
    setValue,
    formState: { errors },
  } = useFormContext<FormValues>()
  const items = watch(name)
  return (
    <div className="space-y-2">
      <div className="text-sm font-medium">{t('deployments.' + name)}</div>
      {items.map((_, i) => (
        <div className="flex items-start gap-2" key={i}>
          <Textarea
            aria-label={t('deployments.' + name)}
            className="min-h-10 font-mono"
            rows={1}
            {...register(`${name}.${i}`)}
          />
          <Remove
            onClick={() =>
              setValue(
                name,
                items.filter((_, j) => j !== i)
              )
            }
          />
        </div>
      ))}
      <Add label={t('deployments.add.' + name)} onClick={() => setValue(name, [...items, ''])} />
      {errors[name] && <p className="text-destructive text-sm">{errors[name]?.message}</p>}
    </div>
  )
}
export function CommandFields() {
  const { t } = useTranslation()
  const { watch, setValue } = useFormContext<FormValues>()
  const custom = watch('commandMode') === 'custom'
  return (
    <div className="grid gap-4 border-t pt-5">
      <h3 className="text-sm font-semibold">{t('deployments.start')}</h3>
      <div className={grid}>
        <Choice
          label={t('deployments.commandMode')}
          options={['image', 'custom'] as const}
          value={watch('commandMode')}
          change={(v) => {
            setValue('commandMode', v)
            if (v === 'custom' && !watch('command').length) setValue('command', [''])
          }}
        />
        <Field
          numeric
          name="terminationGracePeriodSeconds"
          label={t('deployments.grace')}
          help={t('deployments.graceHint')}
        />
      </div>
      {custom && (
        <>
          <p className="text-muted-foreground text-sm">{t('deployments.commandHint')}</p>
          <div className={grid}>
            <Arguments name="command" />
            <Arguments name="args" />
          </div>
        </>
      )}
      <Toggle
        label={t('deployments.script')}
        help={t('deployments.scriptHint')}
        checked={watch('useCraterStartScript')}
        change={(v) => setValue('useCraterStartScript', v)}
      />
      {probes.map((k) => {
        const probe = watch(k)
        return (
          <div key={k} className="space-y-4 border-t pt-4">
            <Toggle
              label={t('deployments.' + k)}
              help={t('deployments.' + k + 'Hint')}
              checked={!!probe}
              change={(v) => setValue(k, v ? probeDefaults() : undefined, { shouldValidate: true })}
            />
            {probe && (
              <div className="grid items-start gap-3 sm:grid-cols-3 lg:grid-cols-4">
                <Choice
                  label={t('deployments.method')}
                  options={['HTTPGet', 'TCPSocket'] as const}
                  value={probe.type}
                  change={(v) => setValue(`${k}.type`, v)}
                />
                <Field name={`${k}.port`} label={t('deployments.port')} numeric />
                {probe.type === 'HTTPGet' && (
                  <Field name={`${k}.path`} label={t('deployments.path')} />
                )}
                {timings
                  .filter((field) => field !== 'successThreshold' || k === 'readinessProbe')
                  .map((field) => (
                    <Field
                      key={field}
                      numeric
                      name={`${k}.${field}`}
                      label={t('deployments.' + field)}
                    />
                  ))}
              </div>
            )}
          </div>
        )
      })}
    </div>
  )
}
