import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate } from '@tanstack/react-router'
import { useAtomValue } from 'jotai'
import { BoxIcon, ClipboardListIcon, Loader2Icon, ServerIcon } from 'lucide-react'
import { useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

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

import Combobox from '@/components/form/combobox'
import FormLabelMust from '@/components/form/form-label-must'
import { ResourceFormFields, ResourceFormPricePreview } from '@/components/form/resource-form-field'
import CardTitle from '@/components/label/card-title'
import PageTitle from '@/components/layout/page-title'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui-custom/alert-dialog'

import { apiGetDataset } from '@/services/api/dataset'
import { type SingleNodeServingRequest, apiCreateKthenaService } from '@/services/api/inference'
import { apiQueueList } from '@/services/api/queue'
import { apiResourceList } from '@/services/api/resource'

import { useInferenceKeys } from '@/hooks/inference/use-inference-keys'

import { atomUserContext } from '@/utils/store'
import { showErrorToast } from '@/utils/toast'

const resourceFields = {
  cpuPath: 'cpu',
  memoryPath: 'memoryGiB',
  gpuCountPath: 'gpuCount',
  gpuModelPath: 'gpuModel',
} as const

export function DeploymentForm({
  supportedGPUModels,
  maxRuntimeMinutes,
}: {
  supportedGPUModels: string[]
  maxRuntimeMinutes: number
}) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const { scope, list } = useInferenceKeys()
  const account = useAtomValue(atomUserContext)
  const { data: queues } = useQuery({
    queryKey: ['queues'],
    queryFn: apiQueueList,
    select: (response) => response.data,
  })
  const currentQueue = queues?.find((queue) => queue.name === account?.queue)
  const gpus = useQuery({
    queryKey: ['resources', 'list'],
    queryFn: () => apiResourceList(true),
    select: (response) =>
      response.data
        .filter((gpu) => supportedGPUModels.includes(gpu.name) && gpu.amountSingleMax > 0)
        .sort((a, b) => b.amountSingleMax - a.amountSingleMax),
  })
  const models = useQuery({
    queryKey: [...scope, 'models'],
    queryFn: async () => (await apiGetDataset()).data.filter((item) => item.type === 'model'),
  })
  const [confirmation, setConfirmation] = useState<SingleNodeServingRequest | null>(null)
  const nameHint = t('kthena.form.nameHint')
  const positiveInteger = z
    .number({ invalid_type_error: t('kthena.form.positiveInteger') })
    .int(t('kthena.form.positiveInteger'))
    .min(1, t('kthena.form.positiveInteger'))
  const schema = z
    .object({
      name: z.string().trim().min(1, t('kthena.form.nameRequired')),
      platformModelId: z.number().int().positive(t('kthena.singleNode.selectModel')),
      cpu: positiveInteger,
      memoryGiB: positiveInteger,
      gpuCount: positiveInteger,
      gpuModel: z.string(),
    })
    .superRefine((value, ctx) => {
      if (
        value.platformModelId > 0 &&
        !models.data?.some((model) => model.id === value.platformModelId)
      ) {
        ctx.addIssue({
          code: 'custom',
          path: ['platformModelId'],
          message: t('kthena.form.modelNoLongerAvailable'),
        })
      }
      const gpu = gpus.data?.find((item) => item.name === value.gpuModel)
      if (!gpu) {
        ctx.addIssue({ code: 'custom', path: ['gpuModel'], message: t('kthena.form.chooseGpu') })
      } else if (value.gpuCount > gpu.amountSingleMax) {
        ctx.addIssue({
          code: 'custom',
          path: ['gpuCount'],
          message: t('kthena.form.gpuLimit', { max: gpu.amountSingleMax }),
        })
      }
    })
  const form = useForm<SingleNodeServingRequest>({
    resolver: zodResolver(schema),
    defaultValues: {
      name: '',
      platformModelId: 0,
      cpu: 4,
      memoryGiB: 16,
      gpuCount: 1,
      gpuModel: '',
    },
  })
  const values = useWatch({ control: form.control })
  const modelLabel = (id?: number) => {
    const model = models.data?.find((item) => item.id === id)
    return model
      ? [model.name, `#${model.id}`, model.source].filter(Boolean).join(' · ')
      : undefined
  }
  const summary = (request: Partial<SingleNodeServingRequest>) => {
    const gpu = gpus.data?.find((item) => item.name === request.gpuModel)
    const rows = [
      [t('kthena.form.account'), currentQueue?.nickname || account?.queue],
      [t('kthena.table.model'), modelLabel(request.platformModelId)],
      [t('resourceForm.gpuModelLabel'), gpu && `${gpu.label || gpu.name} × ${request.gpuCount}`],
      [t('resourceForm.cpuLabel'), request.cpu],
      [t('resourceForm.memoryLabel'), request.memoryGiB],
      [
        t('kthena.detail.runtimeLimit'),
        maxRuntimeMinutes > 0
          ? t('kthena.detail.runtimeMinutes', { count: maxRuntimeMinutes })
          : t('kthena.detail.manualStop'),
      ],
    ]
    return (
      <dl className="grid grid-cols-[minmax(0,2fr)_minmax(0,3fr)] gap-x-4 gap-y-2 text-sm">
        {rows.map(([label, value]) => (
          <div key={label} className="contents">
            <dt className="text-muted-foreground wrap-anywhere">{label}</dt>
            <dd className="font-medium wrap-anywhere">{value || '—'}</dd>
          </div>
        ))}
      </dl>
    )
  }
  const create = useMutation({
    mutationFn: apiCreateKthenaService,
    onSuccess: async ({ data }) => {
      toast.success(t('kthena.form.success'))
      await navigate({ to: '/portal/inference-services/$id', params: { id: data.id } })
      await queryClient.invalidateQueries({ queryKey: list(), exact: true })
    },
    onError: (error) => {
      setConfirmation(null)
      showErrorToast(error)
    },
  })
  return (
    <div className="mx-auto w-full max-w-7xl min-w-0 space-y-4">
      <PageTitle
        title={t('kthena.form.title')}
        description={t('kthena.singleNode.formDescription')}
      />
      <Form {...form}>
        <form
          className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_minmax(16rem,21rem)] lg:items-start"
          noValidate
          onSubmit={form.handleSubmit((request) => {
            if (!create.isPending) setConfirmation(request)
          })}
        >
          <Card className="min-w-0 lg:col-start-1">
            <CardHeader>
              <CardTitle icon={BoxIcon}>{t('kthena.form.sections.basicInfo')}</CardTitle>
            </CardHeader>
            <CardContent className="grid grid-cols-1 gap-4">
              <FormField
                name="name"
                control={form.control}
                render={({ field, fieldState }) => (
                  <FormItem className="grid-cols-1">
                    <FormLabel>
                      {t('kthena.table.name')}
                      <FormLabelMust />
                    </FormLabel>
                    <FormControl>
                      <Input {...field} />
                    </FormControl>
                    {!fieldState.error && <FormDescription>{nameHint}</FormDescription>}
                    <FormMessage />
                  </FormItem>
                )}
              />
              <FormField
                name="platformModelId"
                control={form.control}
                render={({ field }) => (
                  <FormItem className="grid-cols-1">
                    <FormLabel>
                      {t('kthena.form.fields.platformModel')}
                      <FormLabelMust />
                    </FormLabel>
                    <FormControl>
                      <Combobox
                        items={(models.data ?? []).map((model) => ({
                          value: String(model.id),
                          label: [model.name, `#${model.id}`, model.source]
                            .filter(Boolean)
                            .join(' · '),
                        }))}
                        disabled={models.isPending || models.isError || !models.data?.length}
                        current={modelLabel(field.value) ? String(field.value) : ''}
                        handleSelect={(value) => field.onChange(Number(value))}
                        formTitle={t('kthena.form.fields.platformModel')}
                      />
                    </FormControl>
                    <FormMessage />
                    {models.isSuccess &&
                      !!field.value &&
                      !modelLabel(field.value) &&
                      !form.formState.errors.platformModelId && (
                        <p role="alert" className="text-destructive text-sm">
                          {t('kthena.form.modelNoLongerAvailable')}
                        </p>
                      )}
                  </FormItem>
                )}
              />
              {models.isPending ? (
                <p role="status" className="text-muted-foreground text-sm">
                  {t('kthena.form.loadingOptions')}
                </p>
              ) : models.isError ? (
                <div className="flex flex-wrap items-center gap-2">
                  <p role="alert" className="text-destructive text-sm">
                    {t('kthena.form.modelsUnavailable')}
                  </p>
                  <Button type="button" variant="outline" onClick={() => void models.refetch()}>
                    {t('common.refresh')}
                  </Button>
                </div>
              ) : models.data?.length === 0 ? (
                <Button variant="link" className="w-fit p-0" asChild>
                  <Link to="/portal/data/models" search={{ organization: undefined }}>
                    {t('kthena.form.modelEmpty')}
                  </Link>
                </Button>
              ) : null}
            </CardContent>
          </Card>
          <Card className="min-w-0 lg:col-start-1">
            <CardHeader>
              <CardTitle icon={ServerIcon}>{t('kthena.detail.runtimeResources')}</CardTitle>
            </CardHeader>
            <CardContent className="space-y-4">
              <ResourceFormFields
                form={form}
                {...resourceFields}
                inlinePricePreview={false}
                minimum={1}
                gpuOptions={(gpus.isError ? [] : (gpus.data ?? [])).map((gpu) => ({
                  value: gpu.name,
                  label: gpu.label || gpu.name,
                  detail: gpu,
                }))}
              />
              <p className="text-muted-foreground text-xs">{t('kthena.form.tensorParallelHint')}</p>
              <p className="text-muted-foreground text-xs">{t('kthena.form.quotaHint')}</p>
              {gpus.isError && (
                <div className="flex flex-wrap items-center gap-2">
                  <p role="alert" className="text-destructive text-sm">
                    {t('kthena.form.gpusUnavailable')}
                  </p>
                  <Button type="button" variant="outline" onClick={() => void gpus.refetch()}>
                    {t('common.refresh')}
                  </Button>
                </div>
              )}
              {gpus.isPending && (
                <p role="status" className="text-muted-foreground text-sm">
                  {t('kthena.form.loadingOptions')}
                </p>
              )}
              {gpus.isSuccess && !gpus.data.length && (
                <p className="text-muted-foreground text-sm">{t('kthena.form.noGpu')}</p>
              )}
            </CardContent>
          </Card>
          <aside className="min-w-0 space-y-4 lg:col-start-2 lg:row-span-2 lg:row-start-1">
            <Card>
              <CardHeader>
                <CardTitle icon={ClipboardListIcon}>{t('kthena.singleNode.summary')}</CardTitle>
              </CardHeader>
              <CardContent>{summary(values)}</CardContent>
            </Card>
            <ResourceFormPricePreview form={form} {...resourceFields} serving />
            {create.isError && (
              <p role="alert" className="text-destructive text-sm wrap-anywhere">
                {create.error.message}
              </p>
            )}
            <Button
              type="submit"
              className="w-full"
              disabled={
                create.isPending ||
                !models.isSuccess ||
                !models.data.length ||
                !gpus.isSuccess ||
                !gpus.data.length
              }
            >
              {t('kthena.form.submit')}
            </Button>
          </aside>
        </form>
      </Form>
      <AlertDialog
        open={Boolean(confirmation)}
        onOpenChange={(open) => {
          if (!open && !create.isPending) setConfirmation(null)
        }}
      >
        <AlertDialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('kthena.form.confirmTitle')}</AlertDialogTitle>
            <AlertDialogDescription className="wrap-anywhere">
              {t('kthena.singleNode.confirmCreate', { name: confirmation?.name })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          {confirmation && summary(confirmation)}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={create.isPending}>
              {t('kthena.actions.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              disabled={create.isPending}
              onClick={(event) => {
                event.preventDefault()
                if (confirmation) create.mutate(confirmation)
              }}
            >
              {create.isPending && <Loader2Icon className="animate-spin" aria-hidden="true" />}
              {t(create.isPending ? 'kthena.form.creating' : 'kthena.actions.confirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
