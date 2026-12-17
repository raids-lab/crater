// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation } from '@tanstack/react-query'
import { Copy, EthernetPort, ExternalLink, Pencil, Plus, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { FormProvider, useFieldArray, useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { useCopyToClipboard } from 'usehooks-ts'
import { z } from 'zod'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from '@/components/ui-custom/alert-dialog'

import {
  type DeploymentDetail,
  type DeploymentPort,
  type Endpoint,
  apiUpdateDeploymentNetwork,
} from '@/services/api/deployment'
import { assertAccountListScope } from '@/services/query/account-list-scope'

import { RuleFields } from './fields'
import {
  address,
  conflictingRules,
  isAdopting,
  networkPayload,
  nodePortRange,
  portsSchema,
} from './model'
import { deploymentFailure, useCapabilities, useDeployments } from './queries'

export function EndpointAddress({ endpoint }: { endpoint?: Endpoint }) {
  const { t } = useTranslation()
  const [, copy] = useCopyToClipboard()
  const url = endpoint && address(endpoint)
  if (!url) return <span className="text-muted-foreground text-sm">{t('deployments.pending')}</span>
  return (
    <div className="flex min-w-0 items-center gap-1 text-sm break-all">
      {endpoint.exposure === 'Ingress' ? (
        <a
          href={url}
          className="text-primary hover:underline"
          target="_blank"
          rel="noopener noreferrer"
        >
          {url} <ExternalLink className="inline size-3.5" />
        </a>
      ) : (
        <code>{url}</code>
      )}
      <Button
        type="button"
        size="icon"
        variant="ghost"
        className="size-8 shrink-0"
        aria-label={t('deployments.copy')}
        onClick={async () => {
          if (await copy(url)) toast.success(t('deployments.copied'))
          else toast.error(t('deployments.copyFailed'))
        }}
      >
        <Copy />
      </Button>
    </div>
  )
}

type Exposure = DeploymentPort['exposure']
const tabs = {
  Ingress: 'deployments.ingressRules',
  NodePort: 'deployments.nodePortRules',
  ClusterIP: 'deployments.ClusterIP',
} as const

export function NetworkDialog({ d, close }: { d: DeploymentDetail; close: () => void }) {
  const { t } = useTranslation()
  const { scope, admin, isCurrentScope, failure, invalidate } = useDeployments()
  const caps = useCapabilities()
  const range = nodePortRange(caps.data)
  // Snapshot only the desired network. Endpoints below follow the live query.
  const [base] = useState(() => ({
    scope,
    uid: d.uid,
    name: d.name,
    resourceVersion: d.resourceVersion,
    network: { pdb: d.network.pdb, ports: (d.network.ports ?? []).map((p) => ({ ...p })) },
  }))
  const [tab, setTab] = useState<Exposure>('Ingress')
  const [expanded, setExpanded] = useState<string[]>([])
  const form = useForm<{ ports: DeploymentPort[] }>({
    resolver: zodResolver(z.object({ ports: portsSchema(t, caps.data) })),
    defaultValues: { ports: base.network.ports },
  })
  const { fields, append, remove } = useFieldArray({ control: form.control, name: 'ports' })
  const [existing] = useState(() => new Set(fields.map((row) => row.id)))
  const ports = form.watch('ports')
  const reveal = (i: number) => {
    setTab(ports[i].exposure)
    setExpanded((prev) => [...prev, fields[i].id])
  }
  const current =
    !admin &&
    !!scope &&
    base.scope === scope &&
    base.uid === d.uid &&
    base.name === d.name &&
    !isAdopting(d)
  const save = useMutation({
    retry: false,
    mutationFn: (values: DeploymentPort[]) => {
      assertAccountListScope(() => current && isCurrentScope())
      return apiUpdateDeploymentNetwork(base.name, networkPayload(base, values))
    },
    onSuccess: () => {
      if (!isCurrentScope()) return
      toast.success(t('deployments.done', { name: base.name }))
      close()
      void invalidate()
    },
    onError: async (error, values) => {
      const kind = deploymentFailure(error)
      await failure(error, base.name)
      if (!isCurrentScope()) return
      if (kind === 'version' || kind === 'adopting' || kind === 'saved') {
        close()
        return
      }
      if (kind !== 'host' && kind !== 'nodePort') return
      for (const i of conflictingRules(kind, values, base.network.ports)) {
        form.setError(`ports.${i}.${kind}`, {
          message: t(kind === 'host' ? 'deployments.hostConflict' : 'deployments.nodePortConflict'),
        })
        reveal(i)
      }
    },
  })
  if (!current) return null
  const submit = form.handleSubmit(
    ({ ports }) => {
      if (!save.isPending && form.formState.isDirty) save.mutate(ports)
    },
    ({ ports }) => {
      const index = fields.findIndex((_, i) => ports?.[i])
      if (index >= 0) reveal(index)
      toast.error(t('deployments.checkFields'))
    }
  )
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !save.isPending) close()
      }}
    >
      <DialogContent
        showCloseButton={!save.isPending}
        className="max-h-[90dvh] overflow-y-auto sm:max-w-2xl"
      >
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <EthernetPort className="size-5" />
            {t('deployments.rules')}
          </DialogTitle>
          <DialogDescription className="break-all">
            {base.name} · {t('deployments.networkHint')}
          </DialogDescription>
        </DialogHeader>
        <FormProvider {...form}>
          <form noValidate onSubmit={submit} className="min-w-0 space-y-5">
            <fieldset disabled={save.isPending} className="min-w-0">
              <Tabs value={tab} onValueChange={(v) => setTab(v as Exposure)}>
                <TabsList className="h-auto w-full flex-wrap">
                  {Object.entries(tabs).map(([value, key]) => (
                    <TabsTrigger key={value} value={value}>
                      {t(key)}
                    </TabsTrigger>
                  ))}
                </TabsList>
                <TabsContent value={tab} className="space-y-3 pt-2">
                  {!ports.some((p) => p.exposure === tab) && (
                    <div className="text-muted-foreground flex flex-col items-center gap-3 py-7 text-sm">
                      <EthernetPort className="bg-muted size-11 rounded-full p-3" />
                      {t('deployments.noRules')}
                    </div>
                  )}
                  {fields.map((row, i) => {
                    const port = ports[i]
                    if (port?.exposure !== tab) return null
                    const locked = existing.has(row.id)
                    const editing = !locked || expanded.includes(row.id)
                    const endpoint =
                      locked && d.endpoints?.find((e) => e.name === row.name && e.exposure === tab)
                    return (
                      <div key={row.id} className="bg-sidebar/60 space-y-3 rounded-lg border p-3">
                        <div className="flex flex-wrap items-center gap-2">
                          <div className="mr-auto min-w-0">
                            <p className="text-sm font-medium break-all">
                              {locked ? `${row.name}:${port.port}` : t('deployments.addRule')}
                            </p>
                            {locked && !editing && (
                              <EndpointAddress endpoint={endpoint || undefined} />
                            )}
                          </div>
                          {!editing && (
                            <Button
                              type="button"
                              variant="outline"
                              size="sm"
                              onClick={() => reveal(i)}
                            >
                              <Pencil />
                              {t('deployments.editRule')}
                            </Button>
                          )}
                          <AlertDialog>
                            <AlertDialogTrigger asChild>
                              <Button
                                type="button"
                                variant="ghost"
                                size="icon"
                                className="text-destructive"
                                aria-label={t('deployments.deleteRule')}
                              >
                                <Trash2 />
                              </Button>
                            </AlertDialogTrigger>
                            <AlertDialogContent>
                              <AlertDialogHeader>
                                <AlertDialogTitle>{t('deployments.deleteRule')}</AlertDialogTitle>
                                <AlertDialogDescription>
                                  {t('deployments.deleteRuleHint', {
                                    name: port.name || t('deployments.addRule'),
                                  })}
                                </AlertDialogDescription>
                              </AlertDialogHeader>
                              <AlertDialogFooter>
                                <AlertDialogCancel>{t('deployments.cancel')}</AlertDialogCancel>
                                <AlertDialogAction variant="destructive" onClick={() => remove(i)}>
                                  {t('deployments.delete')}
                                </AlertDialogAction>
                              </AlertDialogFooter>
                            </AlertDialogContent>
                          </AlertDialog>
                        </div>
                        {editing && (
                          <RuleFields index={i} locked={locked} range={range} onExposure={setTab} />
                        )}
                      </div>
                    )
                  })}
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => append({ name: '', port: 8080, exposure: tab })}
                  >
                    <Plus />
                    {t('deployments.addRule')}
                  </Button>
                </TabsContent>
              </Tabs>
            </fieldset>
            <DialogFooter>
              <Button type="button" variant="outline" disabled={save.isPending} onClick={close}>
                {t('deployments.cancel')}
              </Button>
              <Button type="submit" disabled={save.isPending || !form.formState.isDirty}>
                {t(save.isPending ? 'deployments.saving' : 'deployments.save')}
              </Button>
            </DialogFooter>
          </form>
        </FormProvider>
      </DialogContent>
    </Dialog>
  )
}
