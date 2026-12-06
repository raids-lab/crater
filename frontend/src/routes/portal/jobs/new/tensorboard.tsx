/**
 * Copyright 2026 The Crater Project Team, RAIDS-Lab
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
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { type TFunction, t as i18nT } from 'i18next'
import { useAtomValue } from 'jotai'
import {
  AlertCircleIcon,
  CheckCircle2Icon,
  CircleHelpIcon,
  FolderOpenIcon,
  HardDriveIcon,
  InfoIcon,
  LayoutGridIcon,
  LoaderCircleIcon,
  PlayIcon,
} from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { useDebounceValue } from 'usehooks-ts'
import { z } from 'zod'

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader } from '@/components/ui/card'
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
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from '@/components/ui/tooltip'

import { agentFormCapabilities } from '@/components/agent/form-capabilities'
import { useAgentFormCapability } from '@/components/agent/use-agent-form-capability'
import SelectBox from '@/components/custom/select-box'
import FormLabelMust from '@/components/form/form-label-must'
import { MarkdownRenderer } from '@/components/form/markdown-renderer'
import CardTitle from '@/components/label/card-title'
import PageTitle from '@/components/layout/page-title'
import PersonalDirectoryPicker from '@/components/tensorboard/personal-directory-picker'

import {
  type CreateTensorboardReq,
  MAX_TENSORBOARD_NAME_LENGTH,
  MAX_TENSORBOARD_SOURCE_JOBS,
  type TensorboardSourceJobReq,
  apiTensorboardCreate,
  apiTensorboardSourceConfig,
} from '@/services/api/tensorboard'
import { type IJobInfo, apiJobSelfList } from '@/services/api/vcjob'

import { atomUserInfo } from '@/utils/store'
import { getTensorboardPersonalStoragePath } from '@/utils/tensorboard'
import { showErrorToast } from '@/utils/toast'

type TensorboardSearch = {
  sourceJob?: string
}

type SourceJobOption = {
  value: string
  label: string
  labelNote?: string
}

const getSourceJobOption = (job: IJobInfo): SourceJobOption => {
  const name = job.name?.trim()
  return {
    value: job.jobName,
    label: name && name !== job.jobName ? `${name} (${job.jobName})` : job.jobName,
    labelNote: job.status,
  }
}

const retainSelectedSourceJobOptions = (
  selectedNames: string[],
  options: SourceJobOption[],
  previous: SourceJobOption[]
): SourceJobOption[] => {
  const optionsByValue = new Map(options.map((option) => [option.value, option]))
  const retained: SourceJobOption[] = selectedNames.map(
    (name) => optionsByValue.get(name) ?? { value: name, label: name }
  )
  const unchanged =
    retained.length === previous.length &&
    retained.every(
      (option, index) =>
        option.value === previous[index].value &&
        option.label === previous[index].label &&
        option.labelNote === previous[index].labelNote
    )
  return unchanged ? previous : retained
}

const sourceJobsPageSize = 50
const sourceJobSearchDebounceMs = 300
const tensorboardJobType = 'tensorboard'

const getTensorboardSourceJobs = async (search: string, signal?: AbortSignal) => {
  const response = await apiJobSelfList(
    {
      page: 1,
      page_size: sourceJobsPageSize,
      ...(search ? { search } : {}),
      filters: {},
    },
    signal
  )
  return {
    items: response.data.items.filter((job) => String(job.jobType) !== tensorboardJobType),
    hasMore: response.data.total > response.data.page * response.data.page_size,
  }
}

const validateTensorboardSearch = (search: Record<string, unknown>): TensorboardSearch => ({
  sourceJob: typeof search.sourceJob === 'string' ? search.sourceJob : undefined,
})

export const Route = createFileRoute('/portal/jobs/new/tensorboard')({
  validateSearch: validateTensorboardSearch,
  component: RouteComponent,
  loader: () => {
    return {
      crumb: i18nT('tensorboard.create.crumb'),
    }
  },
})

const createFormSchema = (t: TFunction) =>
  z
    .object({
      name: z
        .string()
        .trim()
        .min(1, t('tensorboard.validation.nameRequired'))
        .regex(/^[^\p{Cc}]*$/u, t('tensorboard.validation.nameControlCharacters'))
        .refine(
          (name) => Array.from(name).length <= MAX_TENSORBOARD_NAME_LENGTH,
          t('tensorboard.validation.nameTooLong', { count: MAX_TENSORBOARD_NAME_LENGTH })
        ),
      sourceJobNames: z
        .array(z.string())
        .max(
          MAX_TENSORBOARD_SOURCE_JOBS,
          t('tensorboard.validation.maxSourceJobs', { count: MAX_TENSORBOARD_SOURCE_JOBS })
        ),
      logDir: z.string(),
      sourceLogDirs: z.record(z.string()).default({}),
    })
    .superRefine((data, ctx) => {
      if (data.sourceJobNames.length <= 1) {
        const logDir = data.logDir.trim()
        if (logDir === '') {
          ctx.addIssue({
            code: z.ZodIssueCode.custom,
            path: ['logDir'],
            message: t('tensorboard.validation.logDirRequired'),
          })
        } else if (!logDir.startsWith('/')) {
          ctx.addIssue({
            code: z.ZodIssueCode.custom,
            path: ['logDir'],
            message: t('tensorboard.jobForm.absolutePath'),
          })
        }
      }
      if (data.sourceJobNames.length > 1) {
        const missingJobs = data.sourceJobNames.filter(
          (jobName) => (data.sourceLogDirs[jobName] ?? '').trim() === ''
        )
        if (missingJobs.length > 0) {
          ctx.addIssue({
            code: z.ZodIssueCode.custom,
            path: ['sourceLogDirs'],
            message: t('tensorboard.validation.missingLogDirs', { jobs: missingJobs.join(', ') }),
          })
        }
        const invalidJobs = data.sourceJobNames.filter((jobName) => {
          const logDir = (data.sourceLogDirs[jobName] ?? '').trim()
          return logDir !== '' && !logDir.startsWith('/')
        })
        if (invalidJobs.length > 0) {
          ctx.addIssue({
            code: z.ZodIssueCode.custom,
            path: ['sourceLogDirs'],
            message: t('tensorboard.validation.invalidLogDirs', { jobs: invalidJobs.join(', ') }),
          })
        }
      }
    })

type FormSchema = z.infer<ReturnType<typeof createFormSchema>>

const agentFields = [
  {
    path: 'name',
    label: 'tensorboard.create.name',
    valueType: 'string',
    includeCurrentValue: true,
  },
  {
    path: 'sourceJobs',
    label: 'tensorboard.create.sourceJobs',
    valueType: 'tensorboard-source-array',
    description:
      'Each source has a jobName and optional absolute logDir. Use [] for a personal directory.',
    usageGuide: 'tensorboard.create.sourceLogDirsDescription',
  },
  {
    path: 'logDir',
    label: 'tensorboard.create.logDir',
    valueType: 'string',
    description: 'Absolute personal storage directory when sourceJobs is empty.',
    usageGuide: 'tensorboard.create.logDirDescription',
  },
] as const

const FormHelpTooltip = ({ content }: { content: string }) => (
  <TooltipProvider delayDuration={100}>
    <Tooltip>
      <TooltipTrigger asChild>
        <CircleHelpIcon className="text-muted-foreground size-4 cursor-help" />
      </TooltipTrigger>
      <TooltipContent className="max-w-sm">{content}</TooltipContent>
    </Tooltip>
  </TooltipProvider>
)

type SourceConfigState = {
  status: 'loading' | 'loaded' | 'error'
  declaredLogDir: string
}

function RouteComponent() {
  const { t } = useTranslation()
  const navigate = Route.useNavigate()
  const queryClient = useQueryClient()
  const searchParams = Route.useSearch()
  const currentUser = useAtomValue(atomUserInfo)

  const [sourceJobSearch, setSourceJobSearch] = useState('')
  const [debouncedSourceJobSearch] = useDebounceValue(
    sourceJobSearch.trim(),
    sourceJobSearchDebounceMs
  )
  const {
    data: sourceJobsPage,
    isPending: sourceJobsLoading,
    isPlaceholderData: isUsingPreviousSourceJobs,
    isError: sourceJobsError,
    refetch: refetchSourceJobs,
  } = useQuery({
    queryKey: ['job', 'self', 'tensorboard-source', debouncedSourceJobSearch],
    queryFn: ({ signal }) => getTensorboardSourceJobs(debouncedSourceJobSearch, signal),
    placeholderData: keepPreviousData,
  })

  const formSchema = useMemo(() => createFormSchema(t), [t])

  const form = useForm<FormSchema>({
    resolver: zodResolver(formSchema),
    defaultValues: {
      name: '',
      sourceJobNames: [],
      logDir: '',
      sourceLogDirs: {},
    },
  })
  const selectedSourceJobNames = form.watch('sourceJobNames')
  const selectedSourceLogDirs = form.watch('sourceLogDirs')
  const [selectedSourceJobOptions, setSelectedSourceJobOptions] = useState<SourceJobOption[]>([])
  const sourceJobOptions = useMemo(() => {
    const options = (sourceJobsPage?.items ?? []).map(getSourceJobOption)
    const loadedJobNames = new Set(options.map((option) => option.value))
    selectedSourceJobNames.forEach((jobName) => {
      if (!loadedJobNames.has(jobName)) {
        options.push(
          selectedSourceJobOptions.find((option) => option.value === jobName) ?? {
            value: jobName,
            label: jobName,
          }
        )
      }
    })
    return options
  }, [sourceJobsPage, selectedSourceJobNames, selectedSourceJobOptions])
  const sourceJobsPending = sourceJobsLoading || isUsingPreviousSourceJobs

  useAgentFormCapability({
    capability: agentFormCapabilities.tensorboard,
    fields: agentFields,
    form,
    adapter: {
      optionsLoading: sourceJobsPending,
      optionsError: sourceJobsError,
      retryOptions: refetchSourceJobs,
      options: () => ({
        sourceJobs:
          sourceJobsError || sourceJobsPending
            ? { items: [], total: 0, status: sourceJobsError ? 'error' : 'loading' }
            : {
                items: sourceJobOptions.slice(0, 64),
                total: sourceJobOptions.length,
                hasMore: sourceJobsPage?.hasMore,
              },
      }),
      snapshot: () => {
        const current = form.getValues()
        return {
          sourceJobs: current.sourceJobNames.map((jobName) => {
            const logDir =
              current.sourceJobNames.length === 1 ? current.logDir : current.sourceLogDirs[jobName]
            return { jobName, logDir: logDir || undefined }
          }),
          logDir: current.sourceJobNames.length === 0 ? current.logDir : '',
        }
      },
      preparePatches: async (patches) => {
        const selection = patches.find((patch) => patch.path === 'sourceJobs')
        const personal = patches.find((patch) => patch.path === 'logDir')
        const sourceJobs = selection?.value as TensorboardSourceJobReq[] | undefined
        const changingToPersonal = sourceJobs?.length === 0
        if (
          personal &&
          (changingToPersonal || (!sourceJobs && form.getValues('sourceJobNames').length === 0))
        ) {
          if (getTensorboardPersonalStoragePath(String(personal.value), currentUser?.name) === null)
            throw new Error(t('tensorboard.validation.personalLogDirRequired'))
        }
        if (!sourceJobs) {
          if (personal && form.getValues('sourceJobNames').length > 0)
            throw new Error(t('tensorboard.create.sourceLogDirsDescription'))
          return patches
        }
        // Resolve exact selections using the normal ownership-checked API even
        // when a historical source job fell outside the visible search page.
        const directories = await Promise.all(
          sourceJobs.map(async ({ jobName, logDir }) => {
            const { data } = await apiTensorboardSourceConfig(jobName)
            return [jobName, data.logDir.trim() || logDir || ''] as const
          })
        )
        return [
          ...patches.filter((patch) => patch.path !== 'sourceJobs' && patch.path !== 'logDir'),
          {
            ...selection!,
            path: 'sourceJobNames',
            value: sourceJobs.map(({ jobName }) => jobName),
          },
          { ...selection!, path: 'sourceLogDirs', value: Object.fromEntries(directories) },
          {
            ...selection!,
            path: 'logDir',
            value:
              sourceJobs.length === 1
                ? (directories[0]?.[1] ?? '')
                : changingToPersonal
                  ? (personal?.value ?? '')
                  : '',
          },
        ]
      },
    },
  })

  // Retain only selected labels so remote search does not replace them with bare IDs.
  useEffect(() => {
    setSelectedSourceJobOptions((previous) =>
      retainSelectedSourceJobOptions(selectedSourceJobNames, sourceJobOptions, previous)
    )
  }, [selectedSourceJobNames, sourceJobOptions])
  const shouldFilterSourceJobs =
    sourceJobSearch.trim() !== debouncedSourceJobSearch || isUsingPreviousSourceJobs
  const selectedLogDir = form.watch('logDir').trim()
  const isMultiSource = selectedSourceJobNames.length > 1
  const [sourceConfigStates, setSourceConfigStates] = useState<Record<string, SourceConfigState>>(
    {}
  )
  const [pendingCreateRequest, setPendingCreateRequest] = useState<CreateTensorboardReq | null>(
    null
  )
  const isResolvingSourceConfigs = selectedSourceJobNames.some(
    (jobName) => sourceConfigStates[jobName]?.status === 'loading'
  )
  const hasMissingMultiLogDirs =
    isMultiSource &&
    selectedSourceJobNames.some((jobName) => (selectedSourceLogDirs[jobName] ?? '').trim() === '')
  const isPersonalLogDirSelected = selectedSourceJobNames.length === 0 && selectedLogDir !== ''
  const isSourceLogDirLocked = (jobName: string) => {
    const state = sourceConfigStates[jobName]
    return (
      state === undefined ||
      state.status === 'loading' ||
      (state.status === 'loaded' && state.declaredLogDir !== '')
    )
  }
  const isLogDirLocked =
    selectedSourceJobNames.length === 1 && isSourceLogDirLocked(selectedSourceJobNames[0])
  const currentPersonalStoragePath = useMemo(
    () => getTensorboardPersonalStoragePath(selectedLogDir, currentUser?.name),
    [currentUser?.name, selectedLogDir]
  )

  const { mutate: loadSourceConfig } = useMutation({
    mutationFn: apiTensorboardSourceConfig,
    onMutate: (jobName) => {
      setSourceConfigStates((current) => ({
        ...current,
        [jobName]: {
          status: 'loading',
          declaredLogDir: current[jobName]?.declaredLogDir ?? '',
        },
      }))
    },
    onSuccess: (res, jobName) => {
      const configuredLogDir = (res.data.logDir ?? '').trim()
      setSourceConfigStates((current) => ({
        ...current,
        [jobName]: { status: 'loaded', declaredLogDir: configuredLogDir },
      }))
      const sourceLogDirs = form.getValues('sourceLogDirs')
      if ((sourceLogDirs[jobName] ?? '').trim() === '') {
        form.setValue(
          'sourceLogDirs',
          { ...sourceLogDirs, [jobName]: configuredLogDir },
          {
            shouldValidate: true,
          }
        )
      }
      const selectedJobs = form.getValues('sourceJobNames')
      if (
        selectedJobs.length === 1 &&
        selectedJobs[0] === jobName &&
        form.getValues('logDir').trim() === ''
      ) {
        form.setValue('logDir', configuredLogDir, { shouldValidate: true })
      }
    },
    onError: (err, jobName) => {
      setSourceConfigStates((current) => ({
        ...current,
        [jobName]: { status: 'error', declaredLogDir: '' },
      }))
      showErrorToast(err)
    },
  })

  useEffect(() => {
    const sourceJob = searchParams.sourceJob
    if (sourceJob) {
      form.setValue('sourceJobNames', [sourceJob])
      form.setValue('logDir', '')
    }
  }, [form, searchParams.sourceJob])

  useEffect(() => {
    selectedSourceJobNames.forEach((jobName) => {
      if (sourceConfigStates[jobName] === undefined) {
        loadSourceConfig(jobName)
      }
    })
  }, [loadSourceConfig, selectedSourceJobNames, sourceConfigStates])

  const { mutate: createTensorboard, isPending } = useMutation({
    mutationFn: apiTensorboardCreate,
    onSuccess: () => {
      setPendingCreateRequest(null)
      toast.success(t('tensorboard.create.success'))
      queryClient.invalidateQueries({ queryKey: ['tensorboards'] })
      if (currentUser?.name) {
        navigate({
          to: '/portal/users/$name',
          params: { name: currentUser.name },
          search: { tab: 'tensorboard' },
        })
      } else {
        navigate({ to: '/portal/jobs/tensorboard' })
      }
    },
    onError: (err) => {
      showErrorToast(err)
    },
  })

  const onSubmit = (data: FormSchema) => {
    if (isPending) {
      toast.info(t('tensorboard.create.duplicateSubmit'))
      return
    }
    const hasMultipleSources = data.sourceJobNames.length > 1
    if (!hasMultipleSources) {
      const logDir = data.logDir.trim()
      const currentStoragePath = getTensorboardPersonalStoragePath(logDir, currentUser?.name)
      if (data.sourceJobNames.length === 0 && currentStoragePath === null) {
        form.setError('logDir', {
          type: 'manual',
          message: t('tensorboard.validation.personalLogDirRequired'),
        })
        return
      }
    }
    setPendingCreateRequest({
      name: data.name.trim(),
      sourceJobs: data.sourceJobNames.map((jobName) => ({
        jobName,
        logDir: hasMultipleSources
          ? (data.sourceLogDirs[jobName] ?? '').trim()
          : data.logDir.trim(),
      })),
      logDir: hasMultipleSources ? '' : data.logDir.trim(),
    })
  }

  return (
    <>
      <Form {...form}>
        <form
          onSubmit={form.handleSubmit(onSubmit)}
          className="grid items-start gap-4 md:gap-6 lg:grid-cols-3"
        >
          <PageTitle
            title={t('tensorboard.create.title')}
            description={t('tensorboard.create.description')}
            className="lg:col-span-3"
          >
            <Button
              type="submit"
              disabled={isPending || isResolvingSourceConfigs || hasMissingMultiLogDirs}
              className="gap-2"
            >
              <PlayIcon className="h-4 w-4" />
              {isPending ? t('tensorboard.create.creating') : t('tensorboard.create.submit')}
            </Button>
          </PageTitle>

          <div className="flex flex-col gap-4 md:gap-6 lg:col-span-2">
            <Card>
              <CardHeader>
                <CardTitle icon={LayoutGridIcon}>{t('tensorboard.create.basicSettings')}</CardTitle>
              </CardHeader>
              <CardContent className="grid gap-5">
                <FormField
                  control={form.control}
                  name="name"
                  render={({ field }) => (
                    <FormItem>
                      <div className="flex items-center gap-1">
                        <FormLabel>
                          {t('tensorboard.create.name')} <FormLabelMust />
                        </FormLabel>
                        <FormHelpTooltip content={t('tensorboard.create.nameDescription')} />
                      </div>
                      <FormControl>
                        <Input {...field} />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name="sourceJobNames"
                  render={({ field }) => (
                    <FormItem>
                      <div className="flex items-center gap-1">
                        <FormLabel>
                          <HardDriveIcon className="mr-2 inline-block h-4 w-4" />
                          {t('tensorboard.create.sourceJobs')}
                        </FormLabel>
                        <FormHelpTooltip
                          content={t('tensorboard.create.sourceJobsDescription', {
                            count: MAX_TENSORBOARD_SOURCE_JOBS,
                          })}
                        />
                      </div>
                      <FormDescription>
                        {t('tensorboard.create.sourceJobsDescription', {
                          count: MAX_TENSORBOARD_SOURCE_JOBS,
                        })}
                      </FormDescription>
                      <FormControl>
                        <SelectBox
                          disabled={isPersonalLogDirSelected}
                          className="disabled:bg-muted"
                          shouldFilter={shouldFilterSourceJobs}
                          withDialogOverlay={false}
                          options={sourceJobOptions}
                          value={field.value}
                          onInputChange={setSourceJobSearch}
                          onChange={(values) => {
                            if (values.length > MAX_TENSORBOARD_SOURCE_JOBS) {
                              toast.warning(
                                t('tensorboard.validation.maxSourceJobs', {
                                  count: MAX_TENSORBOARD_SOURCE_JOBS,
                                })
                              )
                              return
                            }
                            const sourceLogDirs = { ...form.getValues('sourceLogDirs') }
                            if (field.value.length === 1) {
                              sourceLogDirs[field.value[0]] = form.getValues('logDir')
                              form.setValue('sourceLogDirs', sourceLogDirs)
                            }
                            field.onChange(values)
                            if (values.length === 1) {
                              const jobName = values[0]
                              const knownLogDir =
                                sourceLogDirs[jobName] ??
                                sourceConfigStates[jobName]?.declaredLogDir ??
                                ''
                              form.setValue('logDir', knownLogDir, { shouldValidate: true })
                            } else {
                              form.setValue('logDir', '')
                            }
                          }}
                          inputPlaceholder={t('tensorboard.create.searchJobs')}
                          emptyPlaceholder={t('tensorboard.create.noJobs')}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                {isMultiSource ? (
                  <FormField
                    key="sourceLogDirs"
                    control={form.control}
                    name="sourceLogDirs"
                    render={({ field }) => (
                      <FormItem>
                        <div className="flex items-center gap-1">
                          <FormLabel>
                            <FolderOpenIcon className="mr-2 inline-block h-4 w-4" />
                            {t('tensorboard.create.sourceLogDirs')}
                            <FormLabelMust />
                          </FormLabel>
                          <FormHelpTooltip
                            content={t('tensorboard.create.sourceLogDirsDescription')}
                          />
                        </div>
                        <FormDescription>
                          {t('tensorboard.create.sourceLogDirsDescription')}
                        </FormDescription>
                        <div className="space-y-3">
                          {selectedSourceJobNames.map((jobName) => {
                            const value = field.value[jobName] ?? ''
                            const state = sourceConfigStates[jobName]
                            const hasValue = value.trim() !== ''
                            return (
                              <div key={jobName} className="space-y-2 rounded-md border p-3">
                                <div className="flex min-w-0 items-center justify-between gap-3">
                                  <span
                                    className="min-w-0 truncate font-mono text-sm"
                                    title={jobName}
                                  >
                                    {jobName}
                                  </span>
                                  {state?.status === 'loading' ? (
                                    <span className="text-muted-foreground flex shrink-0 items-center gap-1 text-xs">
                                      <LoaderCircleIcon className="h-3.5 w-3.5 animate-spin" />
                                      {t('tensorboard.create.loadingSourceConfig')}
                                    </span>
                                  ) : hasValue ? (
                                    <span className="flex shrink-0 items-center gap-1 text-xs text-emerald-600 dark:text-emerald-400">
                                      <CheckCircle2Icon className="h-3.5 w-3.5" />
                                      {t('tensorboard.create.logDirReady')}
                                    </span>
                                  ) : (
                                    <span className="flex shrink-0 items-center gap-1 text-xs text-amber-600 dark:text-amber-400">
                                      <AlertCircleIcon className="h-3.5 w-3.5" />
                                      {state?.status === 'error'
                                        ? t('tensorboard.create.sourceConfigFailed')
                                        : t('tensorboard.create.logDirMissing')}
                                    </span>
                                  )}
                                </div>
                                <Input
                                  disabled={isSourceLogDirLocked(jobName)}
                                  className="disabled:bg-muted disabled:text-muted-foreground"
                                  value={value}
                                  onChange={(event) =>
                                    field.onChange({
                                      ...field.value,
                                      [jobName]: event.target.value,
                                    })
                                  }
                                />
                              </div>
                            )
                          })}
                        </div>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                ) : (
                  <FormField
                    key="logDir"
                    control={form.control}
                    name="logDir"
                    render={({ field }) => (
                      <FormItem>
                        <div className="flex items-center gap-1">
                          <FormLabel>
                            <FolderOpenIcon className="mr-2 inline-block h-4 w-4" />
                            {t('tensorboard.create.logDir')} <FormLabelMust />
                          </FormLabel>
                          <FormHelpTooltip content={t('tensorboard.create.logDirDescription')} />
                        </div>
                        <FormDescription>
                          {t('tensorboard.create.logDirDescription')}
                        </FormDescription>
                        <FormControl>
                          <Input
                            {...field}
                            disabled={isLogDirLocked}
                            className="disabled:bg-muted disabled:text-muted-foreground"
                            onChange={(event) => {
                              form.clearErrors('logDir')
                              field.onChange(event)
                            }}
                          />
                        </FormControl>
                        {selectedSourceJobNames.length === 0 && currentUser?.name && (
                          <PersonalDirectoryPicker
                            username={currentUser.name}
                            value={field.value}
                            onSelect={(path) => {
                              field.onChange(path)
                              form.clearErrors('logDir')
                            }}
                          />
                        )}
                        {selectedLogDir !== '' &&
                          currentPersonalStoragePath === null &&
                          selectedSourceJobNames.length === 0 && (
                            <p className="text-destructive flex items-center gap-1 text-xs">
                              <AlertCircleIcon className="h-3.5 w-3.5" />
                              {t('tensorboard.validation.personalLogDirRequired')}
                            </p>
                          )}
                        {selectedSourceJobNames.length === 1 &&
                          sourceConfigStates[selectedSourceJobNames[0]]?.status === 'error' && (
                            <p className="text-xs text-amber-600 dark:text-amber-400">
                              {t('tensorboard.create.sourceConfigFailedDescription')}
                            </p>
                          )}
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                )}
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle icon={InfoIcon}>{t('templateInfo.jobInstructions')}</CardTitle>
              </CardHeader>
              <CardContent>
                <MarkdownRenderer>{t('tensorboard.create.helpMarkdown')}</MarkdownRenderer>
              </CardContent>
            </Card>
          </div>

          <div className="flex flex-col gap-4 md:gap-6" />
        </form>
      </Form>

      <AlertDialog
        open={pendingCreateRequest !== null}
        onOpenChange={(open) => {
          if (!open && !isPending) {
            setPendingCreateRequest(null)
          }
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('tensorboard.create.confirmTitle')}</AlertDialogTitle>
            <AlertDialogDescription>
              {(pendingCreateRequest?.sourceJobs?.length ?? 0) === 0
                ? t('tensorboard.create.confirmDescriptionWithoutSource', {
                    name: pendingCreateRequest?.name ?? '',
                  })
                : t('tensorboard.create.confirmDescription', {
                    name: pendingCreateRequest?.name ?? '',
                    count: pendingCreateRequest?.sourceJobs?.length ?? 0,
                  })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={isPending}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              disabled={isPending || pendingCreateRequest === null}
              onClick={(event) => {
                event.preventDefault()
                if (pendingCreateRequest !== null && !isPending) {
                  createTensorboard(pendingCreateRequest)
                }
              }}
            >
              {isPending ? t('tensorboard.create.creating') : t('tensorboard.create.confirmAction')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}
