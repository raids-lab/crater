// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQuery } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { BoxesIcon, LayoutGridIcon, NetworkIcon, ServerIcon, VariableIcon } from 'lucide-react'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader } from '@/components/ui/card'
import { Form } from '@/components/ui/form'

import AccordionCard from '@/components/form/accordion-card'
import { VolumeMountsCard } from '@/components/form/data-mount-form-field'
import CardTitle from '@/components/label/card-title'
import PageTitle from '@/components/layout/page-title'

import {
  type DeploymentDetail,
  apiCreateDeployment,
  apiUpdateDeployment,
} from '@/services/api/deployment'
import { assertAccountListScope } from '@/services/query/account-list-scope'
import { queryResourceNetworks, queryResourceVGPU, queryResources } from '@/services/query/resource'

import { Billing, Empty, Notice, Refresh } from './common'
import {
  BasicFields,
  CommandFields,
  NetworkFields,
  NodeFields,
  Pairs,
  RolloutFields,
} from './fields'
import {
  type FormValues,
  type ResourceDiscovery,
  cloneValues,
  conflictingRules,
  createPayload,
  deploymentLink,
  deploymentSchema,
  initialValues,
  isAdopting,
  matchedGpu,
  nodePortRange,
  updatePayload,
} from './model'
import { deploymentFailure, useCapabilities, useDeployments } from './queries'

export function DeploymentEditor({ name, clone }: { name?: string; clone?: string }) {
  const { scope, detailOptions } = useDeployments()
  const sourceName = name ?? clone
  const hasSource = !!sourceName && !!scope
  const detail = useQuery({
    ...detailOptions(sourceName ?? ''),
    enabled: hasSource,
    staleTime: 0,
    refetchOnMount: 'always',
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    retry: false,
    refetchInterval: (q) => (name && q.state.data?.rolling ? 5000 : false),
  })
  const caps = useCapabilities()
  const resources = useQuery({
    ...queryResources(true, (r) => r.amountSingleMax > 0 && (!r.type || r.type === 'gpu')),
    enabled: hasSource,
    retry: false,
    staleTime: 0,
    refetchOnMount: 'always',
    refetchOnWindowFocus: false,
  })
  const gpus = resources.isError ? [] : (resources.data ?? [])
  const gpuModels = gpus.map((gpu) => gpu.name)
  const model = matchedGpu(detail.data?.template?.resources ?? {}, gpuModels)
  const id = gpus.find((gpu) => gpu.name === model)?.ID ?? 0
  const linked = {
    enabled: hasSource && id > 0 && detail.isFetchedAfterMount && resources.isFetchedAfterMount,
    staleTime: 0,
    refetchOnMount: 'always',
    refetchOnWindowFocus: false,
    retry: false,
  } as const
  const vgpu = useQuery({ ...queryResourceVGPU(id), ...linked })
  const networks = useQuery({ ...queryResourceNetworks(id), ...linked })
  if (
    hasSource &&
    (!resources.isFetchedAfterMount ||
      (linked.enabled && (!vgpu.isFetchedAfterMount || !networks.isFetchedAfterMount)))
  ) {
    return <Empty loading failed={false} />
  }
  const discovery: ResourceDiscovery = {
    gpuModels,
    vgpuByGpu: {
      [model]:
        !linked.enabled || vgpu.isError
          ? []
          : (vgpu.data?.data ?? []).flatMap((link) =>
              link.vgpuResource ? [link.vgpuResource.name] : []
            ),
    },
    rdmaByGpu: {
      [model]:
        !linked.enabled || networks.isError
          ? []
          : (networks.data?.data ?? []).filter((r) => r.amountSingleMax > 0).map((r) => r.name),
    },
  }
  if (
    !scope ||
    (sourceName && (!detail.data?.template || !detail.isFetchedAfterMount || detail.isError))
  )
    return (
      <>
        <Refresh busy={detail.isFetching} refresh={detail.refetch} />
        <Empty
          loading={detail.isPending || detail.isFetching}
          failed={detail.isError || (!!detail.data && !detail.data.template)}
        />
      </>
    )
  return (
    <Editor
      key={JSON.stringify([scope, name, clone, detail.data?.uid, name && detail.data?.rolling])}
      deployment={name ? detail.data : undefined}
      cloneSource={clone ? detail.data : undefined}
      discovery={discovery}
      disabled={
        name
          ? !!detail.data?.rolling || (!!detail.data && isAdopting(detail.data)) || detail.isError
          : !caps.data?.canCreate || caps.isError
      }
      caps={caps}
    />
  )
}

function Editor({
  deployment,
  cloneSource,
  discovery: initialDiscovery,
  disabled,
  caps,
}: {
  deployment?: DeploymentDetail
  cloneSource?: DeploymentDetail
  discovery: ResourceDiscovery
  disabled: boolean
  caps: ReturnType<typeof useCapabilities>
}) {
  const { t } = useTranslation()
  const { failure, invalidate, isCurrentScope } = useDeployments()
  const navigate = useNavigate()
  // Keep the version that populated the form, even if a background read updates the query.
  const [base, setBase] = useState(deployment)
  const [discovery] = useState(initialDiscovery)
  const [defaults] = useState(() =>
    cloneSource ? cloneValues(cloneSource, discovery) : initialValues(base, discovery)
  )
  const [envOpen, setEnvOpen] = useState(!!defaults.env.length)
  const [nodesOpen, setNodesOpen] = useState(!!defaults.nodeSelector.length)
  const form = useForm<FormValues>({
    resolver: zodResolver(deploymentSchema(t, caps.data)),
    defaultValues: defaults,
  })
  const goBack = (name?: string) =>
    name ? navigate(deploymentLink(name)) : navigate({ to: '/portal/deployments' })
  const save = useMutation({
    retry: false,
    mutationFn: (values: FormValues) => {
      assertAccountListScope(isCurrentScope)
      return base
        ? apiUpdateDeployment(base.name, updatePayload(values, base, discovery))
        : apiCreateDeployment(createPayload(values))
    },
    onSuccess: async ({ data }) => {
      if (!isCurrentScope()) return
      toast.success(t('deployments.done', { name: data.name }))
      await goBack(data.name)
      void invalidate()
    },
    onError: async (error, values) => {
      const latest = await failure(error, values.name, !base)
      const kind = deploymentFailure(error)
      if (isCurrentScope() && (kind === 'host' || kind === 'nodePort')) {
        for (const i of conflictingRules(kind, values.ports, base?.network.ports ?? []))
          form.setError(`ports.${i}.${kind}`, {
            message: t(
              kind === 'host' ? 'deployments.hostConflict' : 'deployments.nodePortConflict'
            ),
          })
      }
      if (!isCurrentScope() || !latest) return
      if (!base) {
        await goBack(latest.name)
        return
      }
      if (latest.resourceVersion !== base.resourceVersion) {
        setBase(latest)
        const next = initialValues(latest, discovery)
        form.reset(next)
        setEnvOpen(!!next.env.length)
        setNodesOpen(!!next.nodeSelector.length)
        toast.info(t('deployments.reloaded'))
      }
    },
  })
  const busy = save.isPending || form.formState.isSubmitting
  const submit = form.handleSubmit(
    (values) => {
      if (!busy && !disabled) save.mutate(values)
    },
    (errors) => {
      if (errors.env) setEnvOpen(true)
      if (errors.nodeSelector) setNodesOpen(true)
      toast.error(t('deployments.checkFields'))
    }
  )
  return (
    <Form {...form}>
      <form
        noValidate
        onSubmit={submit}
        className="grid flex-1 items-start gap-4 md:gap-x-6 lg:grid-cols-3"
      >
        <PageTitle
          wrapActions
          className="lg:col-span-3"
          title={t(base ? 'deployments.edit' : 'deployments.create')}
          description={t(base ? 'deployments.editHint' : 'deployments.createHint')}
        >
          <Button
            variant="outline"
            type="button"
            disabled={busy}
            onClick={() => goBack(base?.name)}
          >
            {t('deployments.cancel')}
          </Button>
          <Button type="submit" disabled={disabled || busy}>
            {t(busy ? 'deployments.saving' : base ? 'deployments.save' : 'deployments.create')}
          </Button>
        </PageTitle>
        <div className="space-y-3 empty:hidden lg:col-span-3">
          {cloneSource && <Notice>{t('deployments.cloneHint', { name: cloneSource.name })}</Notice>}
          <Billing caps={caps.data} />
          {caps.isError && (
            <Notice warn>
              {t('deployments.failed')}
              <Refresh busy={caps.isFetching} refresh={caps.refetch} />
            </Notice>
          )}
          {deployment?.rolling && <Notice warn>{t('deployments.rollingHint')}</Notice>}
          {deployment && isAdopting(deployment) && (
            <Notice warn>{t('deployments.adopting')}</Notice>
          )}
        </div>
        <fieldset disabled={busy || (!!deployment && disabled)} className="contents">
          <div className="flex min-w-0 flex-col gap-4 md:gap-6 lg:col-span-2">
            <Card>
              <CardHeader>
                <CardTitle icon={LayoutGridIcon}>{t('deployments.basic')}</CardTitle>
              </CardHeader>
              <CardContent className="grid grid-cols-1 gap-5">
                <BasicFields editing={!!base} />
                <CommandFields />
              </CardContent>
            </Card>
            <Card>
              <CardHeader>
                <CardTitle icon={BoxesIcon}>{t('deployments.ha')}</CardTitle>
              </CardHeader>
              <CardContent className="grid grid-cols-1 gap-5">
                <RolloutFields editing={!!base} />
              </CardContent>
            </Card>
          </div>
          <div className="flex min-w-0 flex-col gap-4 md:gap-6">
            <VolumeMountsCard form={form} />
            <Card>
              <CardHeader>
                <CardTitle icon={NetworkIcon}>{t('deployments.network')}</CardTitle>
              </CardHeader>
              <CardContent className="grid grid-cols-1 gap-4">
                <NetworkFields
                  key={base?.resourceVersion}
                  editing={!!base}
                  range={nodePortRange(caps.data)}
                />
              </CardContent>
            </Card>
            <AccordionCard
              cardTitle={t('deployments.env')}
              icon={VariableIcon}
              open={envOpen}
              setOpen={setEnvOpen}
            >
              <Pairs name="env" />
            </AccordionCard>
            <AccordionCard
              cardTitle={t('deployments.scheduling')}
              icon={ServerIcon}
              open={nodesOpen}
              setOpen={setNodesOpen}
            >
              <NodeFields />
            </AccordionCard>
          </div>
        </fieldset>
      </form>
    </Form>
  )
}
