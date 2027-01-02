import { useQuery } from '@tanstack/react-query'
import { useLocation } from '@tanstack/react-router'
import { useAtomValue, useSetAtom } from 'jotai'
import { useEffect, useMemo, useRef } from 'react'
import {
  type FieldPath,
  type FieldPathValue,
  type FieldValues,
  type UseFormReturn,
  get,
} from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import type {
  AgentFormCapability,
  AgentFormFieldDescriptor,
  AgentFormOption,
  AgentFormOptionSet,
  AgentFormPatch,
  AgentFormRuntime,
} from '@/components/agent/agent-context'

import { type Resource, apiResourceList } from '@/services/api/resource'
import { queryBaseImages } from '@/services/query/image'
import { queryJobCreationRestrictions } from '@/services/query/job'

import { gpuDependentDefaults } from '@/utils/form'
import {
  atomAgentFormRevision,
  atomAgentFormRuntime,
  atomUserContext,
  atomUserInfo,
} from '@/utils/store'

import {
  type AgentSubmissionState,
  getAgentFieldErrorCode,
  getAgentSubmissionFeedback,
} from './agent-form-feedback'
import { type AgentFormSubmissionAdapter, bindAgentFormSubmission } from './agent-form-submission'
import {
  matchesValueType,
  mergeAgentEnvironment,
  preservePrivateAgentMounts,
  projectAgentFormValue,
} from './form-patch-values'

interface AgentFormAdapter {
  snapshot?: () => Record<string, unknown>
  options?: () => Record<string, AgentFormOptionSet>
  optionsLoading?: boolean
  optionsError?: boolean
  retryOptions?: () => Promise<unknown>
  preparePatches?: (patches: readonly AgentFormPatch[]) => Promise<readonly AgentFormPatch[]>
}

type AgentFormFieldRegistration = AgentFormFieldDescriptor & { includeCurrentValue?: boolean }

interface UseAgentFormCapabilityOptions<TValues extends FieldValues> {
  capability: AgentFormCapability
  fields: readonly AgentFormFieldRegistration[]
  form: UseFormReturn<TValues>
  adapter?: AgentFormAdapter
  submission?: AgentSubmissionState
  submitAdapter?: AgentFormSubmissionAdapter<TValues>
}

export function defineAgentFormFields<TValues extends FieldValues>() {
  return <TPath extends FieldPath<TValues>>(
    fields: readonly (AgentFormFieldRegistration & { path: TPath })[]
  ) => fields
}

export function useAgentFormCapability<TValues extends FieldValues>({
  capability,
  fields: registeredFields,
  form,
  adapter,
  submission,
  submitAdapter,
}: UseAgentFormCapabilityOptions<TValues>) {
  const setRuntime = useSetAtom(atomAgentFormRuntime)
  const changeRevision = useSetAtom(atomAgentFormRevision)
  const { t } = useTranslation()
  const pathname = useLocation({ select: (location) => location.pathname })
  const account = useAtomValue(atomUserContext)?.queue
  const userId = useAtomValue(atomUserInfo)?.id
  const isJobForm = capability.id.startsWith('job.')
  const hasForwards = isJobForm && registeredFields.some((field) => field.path === 'forwards')
  const { data: restrictions, isLoading } = useQuery({
    ...queryJobCreationRestrictions,
    enabled: hasForwards,
  })
  const fields = useMemo(() => {
    if (!hasForwards) return registeredFields
    if (isLoading) return
    return restrictions?.disableCustomIngress === false
      ? registeredFields
      : registeredFields.filter((field) => field.path !== 'forwards')
  }, [hasForwards, registeredFields, isLoading, restrictions?.disableCustomIngress])
  const adapterRef = useRef(adapter)
  adapterRef.current = adapter
  const submissionRef = useRef(submission)
  submissionRef.current = submission
  const submitAdapterRef = useRef(submitAdapter)
  submitAdapterRef.current = submitAdapter
  const submissionSource = submitAdapter?.sourceJob
  const submissionLoadId = submitAdapter?.loadId
  const {
    data: resourceResponse,
    isError: resourceError,
    refetch: refetchResources,
  } = useQuery({
    queryKey: ['resources', 'list'],
    queryFn: () => apiResourceList(true),
    enabled:
      isJobForm && registeredFields.some((field) => field.path.endsWith('.resource.gpu.model')),
  })
  const {
    data: images,
    isError: imageError,
    refetch: refetchImages,
  } = useQuery({
    ...queryBaseImages(),
    enabled: isJobForm && registeredFields.some((field) => field.path.endsWith('.image.imageLink')),
  })
  const resourcesRef = useRef<Resource[] | undefined>(undefined)
  const imagesRef = useRef<typeof images>(undefined)
  const resourceErrorRef = useRef(false)
  const imageErrorRef = useRef(false)
  resourcesRef.current = resourceResponse?.data
  imagesRef.current = images
  resourceErrorRef.current = resourceError
  imageErrorRef.current = imageError

  useEffect(() => {
    changeRevision((value) => value + 1)
  }, [
    changeRevision,
    adapter?.optionsLoading,
    adapter?.optionsError,
    images,
    imageError,
    resourceResponse?.data,
    resourceError,
    submitAdapter?.status,
  ])

  useEffect(() => {
    if (!fields) return
    const allowedFields = new Map(fields.map((field) => [field.path, field]))
    const gpuFields = fields.filter((field) => field.path.endsWith('.resource.gpu.model'))
    const imageFields = fields.filter((field) => field.path.endsWith('.image.imageLink'))
    const optionsStatus = () => {
      if (
        adapterRef.current?.optionsError ||
        (gpuFields.length > 0 && resourceErrorRef.current) ||
        (imageFields.length > 0 && imageErrorRef.current)
      )
        return 'error'
      if (
        adapterRef.current?.optionsLoading ||
        (gpuFields.length > 0 && resourcesRef.current === undefined) ||
        (imageFields.length > 0 && imagesRef.current === undefined)
      )
        return 'loading'
      return 'ready'
    }
    let active = true
    let appliedPatch: { id: string; paths: FieldPath<TValues>[]; values: string } | undefined
    const readFields = (paths: FieldPath<TValues>[]) => JSON.stringify(form.getValues(paths))
    const runtime: AgentFormRuntime = {
      instanceId: crypto.randomUUID(),
      account,
      capability: { ...capability, route: pathname },
      fields: fields.map((field) => ({
        path: field.path,
        label: t(field.label),
        valueType: field.valueType,
        description: field.description,
        usageGuide: field.usageGuide ? t(field.usageGuide) : undefined,
        examples: field.examples,
        dependencies: field.dependencies ? t(field.dependencies) : undefined,
        constraints: field.constraints
          ? {
              ...field.constraints,
              unit: field.constraints.unit ? t(field.constraints.unit) : undefined,
              format: field.constraints.format ? t(field.constraints.format) : undefined,
            }
          : undefined,
      })),
      submission:
        submissionSource && submissionLoadId
          ? bindAgentFormSubmission(
              form,
              submissionSource,
              submissionLoadId,
              () => submitAdapterRef.current
            )
          : undefined,
      hasAppliedPatch: (id) =>
        active && appliedPatch?.id === id && readFields(appliedPatch.paths) === appliedPatch.values,
      snapshot: () => {
        const values = Object.fromEntries(
          fields
            .filter(
              (field) =>
                field.includeCurrentValue &&
                field.valueType !== 'env-array' &&
                field.valueType !== 'script'
            )
            .map((field) => [
              field.path,
              projectAgentFormValue(
                field.valueType,
                form.getValues(field.path as FieldPath<TValues>)
              ),
            ])
        )
        return boundedCurrentValues({ ...values, ...adapterRef.current?.snapshot?.() })
      },
      defaultValuePaths: (values) =>
        Object.entries(values)
          .filter(
            ([path, value]) =>
              JSON.stringify(value) ===
              JSON.stringify(
                projectAgentFormValue(
                  allowedFields.get(path)?.valueType,
                  get(form.formState.defaultValues, path)
                )
              )
          )
          .map(([path]) => path),
      feedback: () => {
        const fieldErrors = fields
          .flatMap(({ path }) => {
            const code = getAgentFieldErrorCode(
              path,
              form.getFieldState(path as FieldPath<TValues>).error
            )
            return code ? [{ path, code }] : []
          })
          .slice(0, 16)
        const latestSubmission = getAgentSubmissionFeedback(submissionRef.current)
        return fieldErrors.length || latestSubmission
          ? { fieldErrors, submission: latestSubmission }
          : undefined
      },
      optionsReady: () => optionsStatus() === 'ready',
      optionsStatus,
      retryOptions: async () => {
        await Promise.all([
          adapterRef.current?.retryOptions?.(),
          ...(gpuFields.length > 0 ? [refetchResources()] : []),
          ...(imageFields.length > 0 ? [refetchImages()] : []),
        ])
      },
      preview: (patches) =>
        patches.some(
          (patch) =>
            patch.path.endsWith('.resource.gpu.model') &&
            form.getValues(patch.path as FieldPath<TValues>) !== patch.value
        )
          ? [t('craterAgent.gpuDependenciesReset')]
          : [],
      options: () => {
        const options: Record<string, AgentFormOptionSet> = adapterRef.current?.options?.() ?? {}
        const gpuItems = resourcesRef.current
          ?.filter((resource) => resource.amountSingleMax > 0 && resource.name.length <= 512)
          .map((resource) => ({
            value: resource.name,
            label: (resource.label || resource.name).slice(0, 512),
          }))
        const imageItems = imagesRef.current
          ?.filter((image) => image.value.length <= 512)
          .map((image) => ({
            value: image.value,
            label: (image.selectedLabel || image.value).slice(0, 256),
            tags: image.tags?.slice(0, 8).map((tag) => tag.slice(0, 64)),
          }))
          .sort((a, b) => imageOptionScore(b) - imageOptionScore(a))
        const perFieldBudget = Math.floor(
          (200 * 1024) / Math.max(1, gpuFields.length + imageFields.length)
        )
        for (const field of gpuFields) {
          options[field.path] = boundedOptions(gpuItems, resourceErrorRef.current, perFieldBudget)
        }
        for (const field of imageFields) {
          options[field.path] = boundedOptions(imageItems, imageErrorRef.current, perFieldBudget)
        }
        return options
      },
      apply: async (patches, beforeApply, applicationId) => {
        if (
          patches.some((patch) => {
            const field = allowedFields.get(patch.path)
            return !field || !matchesValueType(patch.value, field.valueType)
          })
        )
          return []

        const preparePatches = adapterRef.current?.preparePatches
        const prepared = preparePatches ? await preparePatches(patches) : patches
        const changes: { path: FieldPath<TValues>; value: unknown }[] = []
        for (const patch of prepared) {
          const path = patch.path as FieldPath<TValues>
          if (path.endsWith('.resource.gpu.model')) {
            const options = resourcesRef.current
              ?.filter((resource) => resource.amountSingleMax > 0)
              .map((resource) => ({ value: resource.name, label: resource.label }))
            const selected = resolveUniqueOption(options, patch.value as string, true)
            if (!selected) throw new Error(t('craterAgent.formOptionUnavailable'))
            changes.push({ path, value: selected.value })
          } else if (path.endsWith('.image.imageLink')) {
            const selected = imagesRef.current?.find((image) => image.value === patch.value)
            if (!selected) throw new Error(t('craterAgent.formOptionUnavailable'))
            changes.push({
              path: path.slice(0, -'.imageLink'.length) as FieldPath<TValues>,
              value: {
                imageLink: selected.detail?.imageLink ?? selected.value,
                archs: selected.detail?.archs ?? [],
              },
            })
          } else if (allowedFields.get(path)?.valueType === 'env-array') {
            const updates = patch.value as { name: string; value: string }[]
            changes.push({ path, value: mergeAgentEnvironment(form.getValues(path), updates) })
          } else if (allowedFields.get(path)?.valueType === 'volume-mount-array') {
            changes.push({
              path,
              value: preservePrivateAgentMounts(form.getValues(path), patch.value as unknown[]),
            })
          } else {
            changes.push({ path, value: patch.value })
          }
        }

        const dependencies = changes.flatMap(({ path, value }) => {
          if (!path.endsWith('.resource.gpu.model') || form.getValues(path) === value) return []
          const resourcePath = path.slice(0, -'.gpu.model'.length)
          return Object.entries(gpuDependentDefaults).map(([field, reset]) => ({
            path: `${resourcePath}.${field}` as FieldPath<TValues>,
            value: reset,
          }))
        })
        const updates = new Map(
          [...dependencies, ...changes].map(({ path, value }) => [path, value])
        )
        const changedPaths = [...updates.keys()]
        if (!changedPaths.length) return []
        // Consent must be recorded before changing the current form.
        const before = readFields(changedPaths)
        if (beforeApply) await beforeApply(changedPaths)
        if (
          !active ||
          readFields(changedPaths) !== before ||
          (submissionLoadId && !submitAdapterRef.current?.isReady()) ||
          submissionLoadId !== submitAdapterRef.current?.loadId
        ) {
          throw new Error(t('craterAgent.formChanged'))
        }
        const expected = JSON.stringify([...updates.values()])
        for (const [path, value] of updates) {
          form.setValue(path, value as FieldPathValue<TValues, typeof path>, {
            shouldDirty: true,
            shouldTouch: true,
          })
        }
        const valid = await form.trigger(changedPaths)
        if (applicationId) {
          if (!valid || !active || readFields(changedPaths) !== expected) {
            throw new Error(t('craterAgent.clone.validation'))
          }
          appliedPatch = { id: applicationId, paths: changedPaths, values: expected }
        }
        return changedPaths
      },
    }
    const unsubscribe =
      runtime.submission &&
      form.subscribe({
        formState: { values: true },
        callback: () => {
          runtime.submission?.invalidate()
          if (appliedPatch && readFields(appliedPatch.paths) !== appliedPatch.values) {
            appliedPatch = undefined
          }
          changeRevision((value) => value + 1)
        },
      })
    setRuntime(runtime)
    return () => {
      active = false
      unsubscribe?.()
      setRuntime((current) => (current === runtime ? undefined : current))
    }
  }, [
    capability,
    fields,
    form,
    setRuntime,
    t,
    pathname,
    account,
    userId,
    submissionSource,
    submissionLoadId,
    changeRevision,
    refetchResources,
    refetchImages,
  ])
}

function boundedCurrentValues(values: Record<string, unknown>): Record<string, unknown> {
  // Match the Go page context's per-value and aggregate JSON limits.
  const encoder = new TextEncoder()
  let totalBytes = 0
  return Object.fromEntries(
    Object.entries(values).filter(([, value]) => {
      if (value === undefined) return false
      const bytes = encoder.encode(JSON.stringify(value)).length
      if (bytes > 8 * 1024 || totalBytes + bytes > 32 * 1024) return false
      totalBytes += bytes
      return true
    })
  )
}

function imageOptionScore(option: AgentFormOption): number {
  const text = [option.value, option.label, ...(option.tags ?? [])].join(' ').toLowerCase()
  return (
    (/(python|jupyter)/.test(text) ? 4 : 0) +
    (/(basic|base|基础|通用)/.test(text) ? 2 : 0) +
    (/(cuda|pytorch|torch)/.test(text) ? 1 : 0)
  )
}

function boundedOptions(
  items: AgentFormOption[] | undefined,
  error: boolean,
  byteBudget: number
): AgentFormOptionSet {
  if (error) return { items: [], total: 0, status: 'error' }
  if (!items) return { items: [], total: 0, status: 'loading' }
  const selected: AgentFormOption[] = []
  const encoder = new TextEncoder()
  let usedBytes = 0
  for (const item of items) {
    if (selected.length >= 512) break
    const itemBytes = encoder.encode(JSON.stringify(item)).length
    if (usedBytes + itemBytes > byteBudget) break
    selected.push(item)
    usedBytes += itemBytes
  }
  return { items: selected, total: items.length }
}

function resolveUniqueOption<T extends { value: string; label: string; selectedLabel?: string }>(
  options: readonly T[] | undefined,
  requested: string,
  allowQualifiedSuffix = false
): T | undefined {
  const normalized = requested.trim().toLowerCase()
  if (!normalized) return undefined
  const matches = options?.filter((option) =>
    [
      option.value,
      option.label,
      option.selectedLabel,
      allowQualifiedSuffix && option.value.split('/').at(-1),
    ]
      .filter((candidate): candidate is string => typeof candidate === 'string')
      .some((candidate) => candidate.toLowerCase() === normalized)
  )
  if (matches?.length === 1) return matches[0]
  if (!allowQualifiedSuffix || matches?.length) return undefined
  const normalizedGpu = normalizeGpuName(requested)
  if (!normalizedGpu) return undefined
  const aliases = options?.filter((option) =>
    [option.value.split('/').at(-1), option.label]
      .filter((candidate): candidate is string => typeof candidate === 'string')
      .some((candidate) => normalizeGpuName(candidate) === normalizedGpu)
  )
  return aliases?.length === 1 ? aliases[0] : undefined
}

function normalizeGpuName(value: string): string {
  return value
    .toLowerCase()
    .replace(/nvidia|tesla|gpu|gib|gb/g, '')
    .replace(/[^a-z0-9]/g, '')
}
