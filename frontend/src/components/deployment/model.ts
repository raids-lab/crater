// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { z } from 'zod'

import type {
  CreateDeployment,
  Deployment,
  DeploymentConfig,
  DeploymentDetail,
  DeploymentTemplate,
  Endpoint,
  Probe,
  UpdateDeployment,
} from '@/services/api/deployment'

export const probes = ['readinessProbe', 'livenessProbe', 'startupProbe'] as const
export const exposures = ['ClusterIP', 'Ingress', 'NodePort'] as const
export const timings = [
  'initialDelaySeconds',
  'periodSeconds',
  'timeoutSeconds',
  'failureThreshold',
  'successThreshold',
] as const
export const maxInt = 2147483647
// "new" is a valid DNS label as well as the static creation route.
export function deploymentLink(name: string, admin = false) {
  if (!admin && name === 'new')
    return { to: '/portal/deployments/new', search: { service: name } } as const
  return {
    to: admin ? '/admin/deployments/$name' : '/portal/deployments/$name',
    params: { name },
  } as const
}

export function imageArchitectures(values: string[]) {
  const archs = values.map((value) => {
    const arch = value
      .trim()
      .toLowerCase()
      .replace(/^linux\//, '')
      .split('/')[0]
    if (arch === 'x86_64') return 'amd64'
    if (arch === 'aarch64') return 'arm64'
    return arch
  })
  return [...new Set(archs.filter(Boolean))]
}

export const rolloutDefaults = (ha: 'required' | 'preferred') =>
  ha === 'required'
    ? { maxSurge: '0', maxUnavailable: '1' }
    : { maxSurge: '1', maxUnavailable: '0' }

export function statusOf(d: Deployment) {
  if (d.replicas === 0) return 'stopped'
  if (d.paused) return 'paused'
  if (d.reconcileHealth === 'Degraded') return 'degraded'
  return d.rolling || d.readyReplicas !== d.replicas || d.updatedReplicas !== d.replicas
    ? 'progressing'
    : 'running'
}
export function address(e: Endpoint) {
  if (e.exposure === 'Ingress') return e.host ? 'https://' + e.host : undefined
  if (e.exposure === 'NodePort')
    return e.host && e.nodePort
      ? (e.host.includes(':') ? '[' + e.host + ']' : e.host) + ':' + e.nodePort
      : undefined
  return e.service + ':' + e.port
}

const label = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/
const quantity = /^\+?(\d+\.?\d*|\.\d+)([numkMGTPE]|[KMGTPE]i|[eE][+-]?\d+)?$/
const validQuantity = (s: string) => quantity.test(s) && parseFloat(s) > 0
const validPath = (p: string) =>
  !p.includes('\\') &&
  !p.includes('\0') &&
  p.split('/').every((v) => v !== '' && v !== '.' && v !== '..')
const validResource = (s: string) => {
  const parts = s.split('/')
  const name = parts.pop() ?? ''
  return (
    /^[a-zA-Z0-9](?:[a-zA-Z0-9_.-]{0,61}[a-zA-Z0-9])?$/.test(name) &&
    (!parts.length ||
      (parts.length === 1 &&
        parts[0].length <= 253 &&
        parts[0].split('.').every((part) => part.length <= 63 && label.test(part))))
  )
}
export function deploymentSchema(t: (key: string) => string) {
  const invalid = t('deployments.invalid')
  const number = (min: number, max = maxInt) =>
    z
      .number({ invalid_type_error: invalid, required_error: invalid })
      .int(invalid)
      .min(min, invalid)
      .max(max, invalid)
  const text = z.string()
  const pair = z.object({ name: text, value: text })
  const port = number(1, 65535)
  const rollout = text.regex(/^\d+%?$/, invalid).refine((v) => parseInt(v) <= maxInt, invalid)
  const probe = z
    .object({
      type: z.enum(['HTTPGet', 'TCPSocket']),
      path: text,
      port,
      initialDelaySeconds: number(0),
      periodSeconds: number(1),
      timeoutSeconds: number(1),
      failureThreshold: number(1),
      successThreshold: number(1),
    })
    .superRefine((p, ctx) => {
      if (
        p.type === 'HTTPGet' &&
        (!/^\/(?!\/)[^\s]*$/.test(p.path) || /%(?![a-f\d]{2})/i.test(p.path))
      )
        ctx.addIssue({ code: 'custom', path: ['path'], message: t('deployments.pathError') })
    })
    .optional()
  return z
    .object({
      name: text
        .max(63, invalid)
        .regex(label, t('deployments.nameHint'))
        .refine((v) => v !== 'capabilities', t('deployments.nameHint')),
      image: z.object({ imageLink: text.trim().min(1, invalid), archs: z.array(text) }),
      replicas: number(0),
      haMode: z.enum(['preferred', 'required']),
      strategy: z.discriminatedUnion('type', [
        z.object({ type: z.literal('RollingUpdate'), maxSurge: rollout, maxUnavailable: rollout }),
        z.object({ type: z.literal('Recreate') }),
      ]),
      ports: z.array(
        z.object({
          name: text
            .max(15, invalid)
            .regex(label, invalid)
            .regex(/[a-z]/, invalid)
            .refine((v) => !v.includes('--'), invalid),
          port,
          exposure: z.enum(exposures),
        })
      ),
      pdb: z.boolean(),
      commandMode: z.enum(['image', 'custom']),
      command: z.array(text),
      args: z.array(text),
      useCraterStartScript: z.boolean(),
      terminationGracePeriodSeconds: number(0),
      readinessProbe: probe,
      livenessProbe: probe,
      startupProbe: probe,
      env: z.array(pair.extend({ name: text.regex(/^[-._a-zA-Z][-._a-zA-Z0-9]*$/, invalid) })),
      nodeSelector: z.array(
        pair.extend({
          name: text.refine(validResource, invalid),
          value: text.regex(/^(?:[a-zA-Z0-9](?:[a-zA-Z0-9_.-]{0,61}[a-zA-Z0-9])?)?$/, invalid),
        })
      ),
      volumeMounts: z.array(
        z.object({
          type: z.union([z.literal(1), z.literal(2)]),
          mountPath: text,
          subPath: text,
          datasetID: z.number().optional(),
        })
      ),
      raw: z.boolean(),
      cpu: z.number({ invalid_type_error: invalid }).or(z.nan()),
      memory: z.number({ invalid_type_error: invalid }).or(z.nan()),
      cpuQuantity: text,
      memoryQuantity: text,
      gpuCount: number(0),
      gpuModel: text,
      network: z.object({ enabled: z.boolean(), model: text.optional() }),
      vgpu: z.object({
        enabled: z.boolean(),
        models: z.array(z.object({ label: text, value: z.number().or(z.nan()) })),
      }),
      extra: z.array(
        pair.extend({
          name: text.refine(validResource, invalid),
          value: text.refine(validQuantity, invalid),
        })
      ),
    })
    .superRefine((v, ctx) => {
      const issue = (path: (string | number)[], message = invalid) =>
        ctx.addIssue({ code: 'custom', path, message })
      const s = v.strategy
      if (s.type === 'RollingUpdate') {
        if (!parseInt(s.maxSurge) && !parseInt(s.maxUnavailable))
          issue(['strategy', 'maxUnavailable'], t('deployments.doubleZero'))
        if (s.maxUnavailable.endsWith('%') && parseInt(s.maxUnavailable) > 100)
          issue(['strategy', 'maxUnavailable'])
      }
      if (v.commandMode === 'custom' && !v.command[0]?.trim())
        issue(['command'], t('deployments.commandHint'))
      for (const k of ['startupProbe', 'livenessProbe'] as const)
        if (v[k] && v[k].successThreshold !== 1) issue([k, 'successThreshold'])
      for (const k of ['cpu', 'memory'] as const) {
        if (!v.raw && (!Number.isSafeInteger(v[k]) || v[k] < 1)) issue([k])
        if (v.raw && !validQuantity(v[(k + 'Quantity') as 'cpuQuantity' | 'memoryQuantity']))
          issue([k + 'Quantity'])
      }
      const resources = new Set(['cpu', 'memory'])
      const addResource = (key: string, path: (string | number)[]) => {
        if (!validResource(key)) issue(path)
        else if (resources.has(key)) issue(path, t('deployments.duplicate'))
        resources.add(key)
      }
      if (v.gpuCount > 0) {
        addResource(v.gpuModel, ['gpuModel'])
        if (v.network.enabled) addResource(v.network.model ?? '', ['network', 'model'])
        if (v.vgpu.enabled) {
          if (!v.vgpu.models.length) issue(['vgpu', 'enabled'], t('resourceForm.vgpuRequired'))
          v.vgpu.models.forEach(({ label, value }, i) => {
            addResource(label, ['vgpu', 'models', i, 'label'])
            if (!Number.isSafeInteger(value) || value < 1) issue(['vgpu', 'models', i, 'value'])
          })
        }
      }
      for (const k of ['ports', 'env', 'nodeSelector', 'extra'] as const) {
        const seen = k === 'extra' ? resources : new Set<string>()
        v[k].forEach(({ name }, i) => {
          if (seen.has(name)) issue([k, i, 'name'], t('deployments.duplicate'))
          seen.add(name)
        })
      }
      const paths = new Set<string>()
      v.volumeMounts.forEach(({ type, subPath, datasetID, mountPath }, i) => {
        if (
          !mountPath.startsWith('/') ||
          !validPath(mountPath.slice(1)) ||
          mountPath === '/crater-start.sh' ||
          paths.has(mountPath)
        )
          issue(['volumeMounts', i, 'mountPath'], t('deployments.mountError'))
        paths.add(mountPath)
        if (
          type === 1
            ? !/^(user|account|public)(\/|$)/.test(subPath) || !validPath(subPath)
            : !datasetID || !Number.isSafeInteger(datasetID) || datasetID < 1
        )
          issue(['volumeMounts', i, 'subPath'])
      })
    })
}
export type FormValues = z.infer<ReturnType<typeof deploymentSchema>>
const pairs = (map?: Record<string, string>) =>
  Object.entries(map ?? {}).map(([name, value]) => ({ name, value }))
export function probeDefaults(p?: Probe) {
  return {
    type: p?.type ?? 'HTTPGet',
    path: p?.path ?? '/',
    port: p?.port ?? 8080,
    initialDelaySeconds: p?.initialDelaySeconds ?? 0,
    periodSeconds: p?.periodSeconds ?? 10,
    timeoutSeconds: p?.timeoutSeconds ?? 1,
    failureThreshold: p?.failureThreshold ?? 3,
    successThreshold: p?.successThreshold ?? 1,
  }
}
export interface ResourceDiscovery {
  readonly gpuModels: readonly string[]
  readonly vgpuByGpu: Readonly<Record<string, readonly string[]>>
  readonly rdmaByGpu: Readonly<Record<string, readonly string[]>>
}
export const noDiscovery: ResourceDiscovery = { gpuModels: [], vgpuByGpu: {}, rdmaByGpu: {} }
const positiveInteger = (value: string) =>
  /^[1-9]\d*$/.test(value) && Number.isSafeInteger(Number(value))
export function matchedGpu(resources: Record<string, string>, models: readonly string[]) {
  return (
    Object.keys(resources).find(
      (key) =>
        models.includes(key) && positiveInteger(resources[key]) && Number(resources[key]) <= maxInt
    ) ?? ''
  )
}

export function initialValues(d?: DeploymentDetail, discovery = noDiscovery): FormValues {
  const tpl = d?.template
  const { cpu = '1', memory = '1Gi', ...extra } = tpl?.resources ?? {}
  const gpuModel = matchedGpu(extra, discovery.gpuModels)
  const gpuCount = gpuModel ? Number(extra[gpuModel]) : 0
  if (gpuModel) delete extra[gpuModel]
  const models: FormValues['vgpu']['models'] = []
  for (const label of (gpuModel && discovery.vgpuByGpu[gpuModel]) || []) {
    if (!positiveInteger(extra[label])) continue
    models.push({ label, value: Number(extra[label]) })
    delete extra[label]
  }
  const network = gpuModel
    ? discovery.rdmaByGpu[gpuModel]?.find((key) => extra[key] === '1')
    : undefined
  if (network) delete extra[network]
  const raw = !/^\d+$/.test(cpu) || !/^\d+Gi$/.test(memory)
  return {
    name: d?.name ?? '',
    image: { imageLink: tpl?.image ?? '', archs: tpl?.archs ?? [] },
    replicas: d?.replicas ?? 1,
    haMode: tpl?.haMode ?? 'preferred',
    strategy: d?.strategy ?? { type: 'RollingUpdate', ...rolloutDefaults('preferred') },
    ports: d?.network.ports ?? [],
    pdb: d?.network.pdb ?? false,
    commandMode: tpl?.commandMode ?? 'image',
    command: tpl?.command ?? [],
    args: tpl?.args ?? [],
    useCraterStartScript: tpl?.useCraterStartScript ?? false,
    terminationGracePeriodSeconds: tpl?.terminationGracePeriodSeconds ?? 30,
    raw,
    cpu: raw ? 1 : Number(cpu),
    memory: raw ? 1 : parseInt(memory),
    cpuQuantity: cpu,
    memoryQuantity: memory,
    gpuCount,
    gpuModel,
    network: { enabled: !!network, model: network },
    vgpu: { enabled: models.length > 0, models },
    extra: pairs(extra),
    env: tpl?.env ?? [],
    nodeSelector: pairs(tpl?.nodeSelector),
    volumeMounts: (tpl?.volumeMounts ?? []).map((m) => ({
      ...m,
      subPath: m.type === 2 ? String(m.datasetID) : m.subPath,
    })),
    ...Object.fromEntries(probes.map((k) => [k, tpl?.[k] && probeDefaults(tpl[k])])),
  }
}
const record = (items: FormValues['extra']) =>
  Object.fromEntries(items.map(({ name, value }) => [name, value]))
function configuration(v: FormValues): DeploymentConfig {
  const resources = {
    cpu: v.raw ? v.cpuQuantity : String(v.cpu),
    memory: v.raw ? v.memoryQuantity : v.memory + 'Gi',
    ...record(v.extra),
    ...(v.gpuCount > 0 ? { [v.gpuModel]: String(v.gpuCount) } : {}),
    ...(v.gpuCount > 0 && v.network.enabled && v.network.model ? { [v.network.model]: '1' } : {}),
    ...(v.gpuCount > 0 && v.vgpu.enabled
      ? Object.fromEntries(v.vgpu.models.map(({ label, value }) => [label, String(value)]))
      : {}),
  }
  const template: DeploymentTemplate = {
    image: v.image.imageLink,
    resources,
    haMode: v.haMode,
    commandMode: v.commandMode,
    ...(v.image.archs.length ? { archs: v.image.archs } : {}),
    ...(v.commandMode === 'custom'
      ? { command: v.command, ...(v.args.length ? { args: v.args } : {}) }
      : {}),
    ...(v.useCraterStartScript ? { useCraterStartScript: true } : {}),
    ...(v.terminationGracePeriodSeconds !== 30
      ? { terminationGracePeriodSeconds: v.terminationGracePeriodSeconds }
      : {}),
    ...(v.env.length ? { env: v.env } : {}),
    ...(v.nodeSelector.length ? { nodeSelector: record(v.nodeSelector) } : {}),
  }
  if (v.volumeMounts.length)
    template.volumeMounts = v.volumeMounts.map((m) =>
      m.type === 1
        ? { type: 1, subPath: m.subPath, mountPath: m.mountPath }
        : { type: 2, datasetID: m.datasetID!, mountPath: m.mountPath }
    )
  for (const k of probes) {
    const p = v[k]
    if (!p) continue
    const { path, ...rest } = p
    template[k] = p.type === 'HTTPGet' ? { ...rest, path } : rest
  }
  return { template, strategy: v.strategy, network: { ports: v.ports, pdb: v.pdb } }
}
export function createPayload(v: FormValues): CreateDeployment {
  return { name: v.name, replicas: v.replicas, ...configuration(v) }
}
// Object member order is immaterial. Array order (especially command and args) is significant.
function canonical(value: unknown) {
  return JSON.stringify(value, (_, item: unknown) =>
    item && typeof item === 'object' && !Array.isArray(item)
      ? Object.fromEntries(Object.entries(item).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)))
      : item
  )
}
export function updatePayload(
  v: FormValues,
  d: DeploymentDetail,
  discovery = noDiscovery
): UpdateDeployment {
  const config = configuration(v)
  // Preserve omitted defaults and exact resource quantities on strategy/network-only edits.
  if (
    d.template &&
    canonical(config.template) === canonical(configuration(initialValues(d, discovery)).template)
  )
    config.template = d.template
  return { ...config, resourceVersion: d.resourceVersion }
}
