import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, createFileRoute } from '@tanstack/react-router'
import { t } from 'i18next'
import { useAtomValue } from 'jotai'
import { BoxIcon, ClipboardListIcon, ServerIcon } from 'lucide-react'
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
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'

import Combobox from '@/components/form/combobox'
import { ResourceFormFields, ResourceFormPricePreview } from '@/components/form/resource-form-field'
import CardTitle from '@/components/label/card-title'
import PageTitle from '@/components/layout/page-title'
import Loading from '@/components/placeholder/loading-spinner'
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

import { useInferenceKeys, useInferenceStatus } from '@/hooks/inference/use-inference-keys'

import { jobNameSchema } from '@/utils/form'
import { atomUserContext } from '@/utils/store'
import { showErrorToast } from '@/utils/toast'

export const Route = createFileRoute('/portal/inference-services/actions/new')({
  component: CreateDeployment,
  loader: () => ({ crumb: t('kthena.form.title') }),
})

const resourceFields = {
  cpuPath: 'cpu',
  memoryPath: 'memoryGiB',
  gpuCountPath: 'gpuCount',
  gpuModelPath: 'gpuModel',
} as const

function CreateDeployment() {
  const { scope } = useInferenceKeys()
  const status = useInferenceStatus()
  const { t } = useTranslation()

  if (status.isPending) return <Loading />
  if (!status.data?.enabled) {
    return (
      <PageTitle
        title={t('kthena.form.title')}
        description={status.error?.message ?? t('kthena.singleNode.creationDisabled')}
      >
        <Button asChild variant="outline">
          <Link to="/portal/inference-services">{t('kthena.actions.back')}</Link>
        </Button>
      </PageTitle>
    )
  }
  return <DeploymentForm key={scope.join(':')} />
}

function DeploymentForm() {
  const { t } = useTranslation()
  const navigate = Route.useNavigate()
  const queryClient = useQueryClient()
  const { scope } = useInferenceKeys()
  const account = useAtomValue(atomUserContext)
  const [confirmation, setConfirmation] = useState<SingleNodeServingRequest | null>(null)
  const schema = z.object({
    name: jobNameSchema,
    platformModelId: z.number().int().positive(t('kthena.singleNode.selectModel')),
    cpu: z.number().int().positive(),
    memoryGiB: z.number().int().positive(),
    gpuCount: z.number().int().positive(),
    gpuModel: z.string().min(1),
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
  const models = useQuery({
    queryKey: [...scope, 'models'],
    queryFn: async () => (await apiGetDataset()).data.filter((item) => item.type === 'model'),
  })
  const platformModelId = useWatch({ control: form.control, name: 'platformModelId' })
  const selectedModel = models.data?.find((model) => model.id === platformModelId)
  const create = useMutation({
    mutationFn: apiCreateKthenaService,
    onSuccess: async ({ data }) => {
      toast.success(t('kthena.form.success'))
      await navigate({ to: '/portal/inference-services/$name', params: { name: data.name } })
      await queryClient.invalidateQueries({ queryKey: scope, exact: true })
    },
    onError: (error) => {
      setConfirmation(null)
      showErrorToast(error)
    },
  })
  return (
    <div className="mx-auto w-full max-w-7xl space-y-4">
      <PageTitle
        title={t('kthena.form.title')}
        description={t('kthena.singleNode.formDescription')}
      />
      <Form {...form}>
        <form
          className="grid gap-4 xl:grid-cols-[minmax(0,1fr)_minmax(18rem,22rem)] xl:items-start"
          onSubmit={form.handleSubmit(setConfirmation)}
        >
          <Card className="min-w-0 xl:col-start-1">
            <CardHeader>
              <CardTitle icon={BoxIcon}>{t('kthena.form.sections.modelSource')}</CardTitle>
            </CardHeader>
            <CardContent className="grid gap-4">
              <FormField
                name="name"
                control={form.control}
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('kthena.table.name')}</FormLabel>
                    <FormControl>
                      <Input {...field} />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
              <FormField
                name="platformModelId"
                control={form.control}
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('kthena.form.fields.platformModel')}</FormLabel>
                    <FormControl>
                      <Combobox
                        items={(models.data ?? []).map((model) => ({
                          value: String(model.id),
                          label: model.name,
                        }))}
                        current={field.value ? String(field.value) : ''}
                        handleSelect={(value) => field.onChange(Number(value))}
                        formTitle={t('kthena.form.fields.platformModel')}
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
              {models.isError ? (
                <div className="flex flex-wrap items-center gap-2">
                  <p role="alert">{models.error.message}</p>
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
          <Card className="min-w-0 xl:col-start-1">
            <CardHeader>
              <CardTitle icon={ServerIcon}>{t('kthena.detail.runtimeResources')}</CardTitle>
            </CardHeader>
            <CardContent className="space-y-4">
              <ResourceFormFields form={form} {...resourceFields} inlinePricePreview={false} />
            </CardContent>
          </Card>
          <aside className="min-w-0 space-y-4 xl:sticky xl:top-4 xl:col-start-2 xl:row-start-1 xl:row-end-3">
            <Card>
              <CardHeader>
                <CardTitle icon={ClipboardListIcon}>{t('kthena.singleNode.summary')}</CardTitle>
              </CardHeader>
              <CardContent>
                <dl className="space-y-3 text-sm">
                  <div className="flex justify-between gap-3">
                    <dt className="text-muted-foreground shrink-0">{t('kthena.table.queue')}</dt>
                    <dd className="text-right font-medium break-all">{account?.queue}</dd>
                  </div>
                  <div className="flex justify-between gap-3">
                    <dt className="text-muted-foreground shrink-0">{t('kthena.table.model')}</dt>
                    <dd className="text-right font-medium break-words">
                      {selectedModel?.name ?? t('kthena.singleNode.selectModel')}
                    </dd>
                  </div>
                </dl>
              </CardContent>
            </Card>
            <ResourceFormPricePreview form={form} {...resourceFields} />
            <Button
              type="submit"
              className="w-full"
              disabled={create.isPending || !models.data?.length}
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
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('kthena.form.confirmTitle')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('kthena.singleNode.confirmCreate', { name: confirmation?.name })}
            </AlertDialogDescription>
          </AlertDialogHeader>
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
              {t('kthena.actions.confirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
