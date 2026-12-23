import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate } from '@tanstack/react-router'
import { useAtomValue } from 'jotai'
import { ArrowLeftIcon, BoxIcon, ClipboardListIcon, Loader2Icon, ServerIcon } from 'lucide-react'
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

import { PodDetailFields } from '@/components/codeblock/pod-container-dialog'
import Combobox from '@/components/form/combobox'
import FormLabelMust from '@/components/form/form-label-must'
import { ListQueryField } from '@/components/form/list-query-field'
import { ResourceFormFields, ResourceFormPricePreview } from '@/components/form/resource-form-field'
import CardTitle from '@/components/label/card-title'
import PageTitle from '@/components/layout/page-title'
import { AlertDialog, ConfirmationContent } from '@/components/ui-custom/alert-dialog'

import { apiGetDataset } from '@/services/api/dataset'
import { type SingleNodeServingRequest, apiCreateKthenaService } from '@/services/api/inference'
import { apiQueueList } from '@/services/api/queue'
import { apiResourceList } from '@/services/api/resource'

import { useInferenceKeys } from '@/hooks/inference/use-inference-keys'

import { ResourceSchema, defaultResource, resourceSchema } from '@/utils/form'
import { atomUserContext } from '@/utils/store'
import { showErrorToast } from '@/utils/toast'

import { DeploymentCreationNotice, type DeploymentStatusQuery } from './deployment-summary'

function servingResources({ cpu, memory, gpu }: ResourceSchema) {
  return { cpu, memoryGiB: memory, gpuCount: gpu.count, gpuModel: gpu.model ?? '' }
}

export function DeploymentForm({ status }: { status: DeploymentStatusQuery }) {
  const { supportedGpuModels = [], maxRuntimeMinutes = 0 } = status.data ?? {}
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
        .filter((gpu) => supportedGpuModels.includes(gpu.name) && gpu.amountSingleMax > 0)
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
      resource: resourceSchema.extend({
        cpu: positiveInteger,
        memory: positiveInteger,
        gpu: z.object({ count: positiveInteger, model: z.string() }),
      }),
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
      const gpu = gpus.data?.find((item) => item.name === value.resource.gpu.model)
      if (!gpu) {
        ctx.addIssue({
          code: 'custom',
          path: ['resource', 'gpu', 'model'],
          message: t('kthena.form.chooseGpu'),
        })
      } else if (value.resource.gpu.count > gpu.amountSingleMax) {
        ctx.addIssue({
          code: 'custom',
          path: ['resource', 'gpu', 'count'],
          message: t('kthena.form.gpuLimit', { max: gpu.amountSingleMax }),
        })
      }
    })
  const form = useForm<z.infer<typeof schema>>({
    resolver: zodResolver(schema),
    defaultValues: {
      name: '',
      platformModelId: 0,
      resource: { ...defaultResource, cpu: 4, memory: 16, gpu: { count: 1, model: '' } },
    },
  })
  const [name, platformModelId, resource] = useWatch({
    control: form.control,
    name: ['name', 'platformModelId', 'resource'],
  })
  const selectedGPU = gpus.data?.find((gpu) => gpu.name === resource.gpu.model)
  const quoteResource =
    gpus.isSuccess && selectedGPU && resource.gpu.count <= selectedGPU.amountSingleMax
      ? resource
      : undefined
  const modelOptions = (models.data ?? []).map((model) => ({
    value: String(model.id),
    label: [model.name, `#${model.id}`, model.source].filter(Boolean).join(' · '),
  }))
  const modelLabel = (id?: number) => modelOptions.find(({ value }) => value === String(id))?.label
  const summary = (request: Partial<SingleNodeServingRequest>, previewName?: string) => {
    const gpu = gpus.data?.find((item) => item.name === request.gpuModel)
    const rows: React.ComponentProps<typeof PodDetailFields>['fields'] = [
      previewName !== undefined && [t('kthena.table.name'), previewName.trim() || '—'],
      [t('kthena.form.account'), currentQueue?.nickname || account?.queue || '—'],
      [t('kthena.table.model'), modelLabel(request.platformModelId) ?? '—'],
      [
        t('resourceForm.gpuModelLabel'),
        gpu ? `${gpu.label || gpu.name} × ${request.gpuCount}` : '—',
      ],
      [t('resourceForm.cpuLabel'), request.cpu],
      [t('resourceForm.memoryLabel'), request.memoryGiB],
      [
        t('kthena.detail.runtimeLimit'),
        maxRuntimeMinutes > 0
          ? t('kthena.detail.runtimeMinutes', { count: maxRuntimeMinutes })
          : t('kthena.detail.manualStop'),
      ],
    ]
    return <PodDetailFields fields={rows} />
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
        className="flex-row items-center justify-between [&>div:last-child]:w-auto"
      >
        <Button asChild variant="outline" size="sm">
          <Link to="/portal/inference-services">
            <ArrowLeftIcon />
            {t('kthena.actions.back')}
          </Link>
        </Button>
      </PageTitle>
      <Form {...form}>
        <form
          className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_minmax(16rem,21rem)] lg:items-start"
          noValidate
          onSubmit={form.handleSubmit(({ resource, ...request }) => {
            if (!create.isPending && status.isSuccess)
              setConfirmation({ ...request, ...servingResources(resource) })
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
                        items={modelOptions}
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
              <ListQueryField
                query={models}
                errorMessage={t('kthena.form.modelsUnavailable')}
                loadingMessage={t('kthena.form.loadingOptions')}
              >
                {models.data?.length === 0 && (
                  <Button variant="link" className="w-fit p-0" asChild>
                    <Link to="/portal/data/models" search={{ organization: undefined }}>
                      {t('kthena.form.modelEmpty')}
                    </Link>
                  </Button>
                )}
              </ListQueryField>
            </CardContent>
          </Card>
          <Card className="min-w-0 lg:col-start-1">
            <CardHeader>
              <CardTitle icon={ServerIcon}>{t('kthena.detail.runtimeResources')}</CardTitle>
            </CardHeader>
            <CardContent className="space-y-4">
              <ResourceFormFields
                form={form}
                name="resource"
                extendedResources={false}
                pricePreview={false}
                minimum={1}
                gpuOptions={(gpus.isError ? [] : (gpus.data ?? [])).map((gpu) => ({
                  value: gpu.name,
                  label: gpu.label || gpu.name,
                  detail: gpu,
                }))}
              />
              <div className="bg-muted/50 text-muted-foreground space-y-1 rounded-lg p-3 text-xs leading-relaxed">
                <p>{t('kthena.form.tensorParallelHint')}</p>
                <p>{t('kthena.form.quotaHint')}</p>
              </div>
              <ListQueryField
                query={gpus}
                errorMessage={t('kthena.form.gpusUnavailable')}
                loadingMessage={t('kthena.form.loadingOptions')}
              >
                {gpus.data?.length === 0 && (
                  <p className="text-muted-foreground text-sm">{t('kthena.form.noGpu')}</p>
                )}
              </ListQueryField>
            </CardContent>
          </Card>
          <aside className="min-w-0 space-y-4 lg:sticky lg:top-4 lg:col-start-2 lg:row-span-2 lg:row-start-1">
            <Card className="border-primary/20 bg-primary/[0.025] shadow-none">
              <CardHeader>
                <CardTitle icon={ClipboardListIcon}>{t('kthena.singleNode.summary')}</CardTitle>
              </CardHeader>
              <CardContent>
                {summary({ platformModelId, ...servingResources(resource) }, name)}
              </CardContent>
            </Card>
            <ResourceFormPricePreview
              entries={[{ resource: quoteResource, replicas: 1 }]}
              serving
            />
            <DeploymentCreationNotice status={status} />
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
                !status.isSuccess ||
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
        open={Boolean(confirmation) && status.isSuccess}
        onOpenChange={(open) => {
          if (!open && !create.isPending) setConfirmation(null)
        }}
      >
        <ConfirmationContent
          className="max-h-[calc(100dvh-2rem)] overflow-y-auto"
          title={t('kthena.form.confirmTitle')}
          description={t('kthena.singleNode.confirmCreate', { name: confirmation?.name })}
          cancel={t('kthena.actions.cancel')}
          confirm={
            <>
              {create.isPending && <Loader2Icon className="animate-spin" aria-hidden="true" />}
              {t(create.isPending ? 'kthena.form.creating' : 'kthena.actions.confirm')}
            </>
          }
          pending={create.isPending}
          onConfirm={(event) => {
            event.preventDefault()
            if (confirmation && status.isSuccess) create.mutate(confirmation)
          }}
        >
          {confirmation && summary(confirmation)}
        </ConfirmationContent>
      </AlertDialog>
    </div>
  )
}
