import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import { StatList } from '@/components/metrics/stat-list'
import { StatisticsQueryStatus } from '@/components/metrics/statistics-query-status'
import { NothingCore } from '@/components/placeholder/nothing'

import {
  type KthenaPod,
  type KthenaPodRun,
  type KthenaPodStatistics,
  apiKthenaPodMetrics,
  apiKthenaPodStatistics,
} from '@/services/api/inference'

import { useInferenceKeys } from '@/hooks/inference/use-inference-keys'

const metrics = ['cpuCores', 'memoryMiB', 'gpuUtilization', 'gpuMemoryMiB'] as const
const labels = ['cpu', 'memory', 'gpu', 'gpuMemory'] as const

type MetricProps = { id: string; admin: boolean } & (
  | { pods: KthenaPod[]; runs?: never }
  | { runs: KthenaPodRun[]; pods?: never }
)

export function DeploymentMetrics({ id, admin, pods, runs }: MetricProps) {
  const { t, i18n } = useTranslation()
  const keys = useInferenceKeys(admin)
  const history = runs !== undefined
  const [selectedUID, setSelectedUID] = useState('')
  const number = new Intl.NumberFormat(i18n.resolvedLanguage, { maximumFractionDigits: 2 })
  const percent = new Intl.NumberFormat(i18n.resolvedLanguage, {
    style: 'percent',
    maximumFractionDigits: history ? 2 : 1,
  })
  const date = new Intl.DateTimeFormat(i18n.resolvedLanguage, {
    dateStyle: 'short',
    timeStyle: history ? 'medium' : 'short',
  })
  const options =
    runs?.map((run) => ({
      uid: run.uid,
      name: `${date.format(new Date(run.startedAt))} – ${date.format(new Date(run.endedAt))}`,
    })) ??
    pods?.filter((pod) => pod.nodeName) ??
    []
  const pod = options.find((candidate) => candidate.uid === selectedUID) ?? options[0]
  const query = useQuery({
    queryKey: [
      ...keys.detail(id),
      history ? 'statistics' : 'metrics',
      pod?.uid ?? '',
      history ? '' : (pod?.name ?? ''),
    ] as const,
    queryFn: async ({
      queryKey: [, admin, , , deployment, mode, uid, name],
      signal,
    }): Promise<KthenaPodStatistics | null> => {
      if (mode === 'statistics')
        return (await apiKthenaPodStatistics(deployment!, uid, signal, admin)).data
      const { data } = await apiKthenaPodMetrics(deployment!, { name, uid }, signal, admin)
      if (!data) return null
      const { from, to, cpuCores, memoryMiB, gpuUtilization, gpuMemoryMiB } = data
      return {
        podName: name,
        from,
        to,
        cpuCores: { average: cpuCores },
        memoryMiB: { average: memoryMiB },
        gpuUtilization: { average: gpuUtilization },
        gpuMemoryMiB: { average: gpuMemoryMiB },
      }
    },
    enabled: !!pod?.uid,
    staleTime: history ? 5 * 60_000 : 60_000,
    retry: history ? false : undefined,
  })
  const data = query.data
  const title = t(history ? 'kthena.history.stats.title' : 'kthena.detail.monitorTab')
  const format = (key: (typeof metrics)[number], value: number) => {
    if (key === 'gpuUtilization') return percent.format(value)
    if (key === 'cpuCores') return number.format(value)
    return value >= 1024 ? `${number.format(value / 1024)} GiB` : `${number.format(value)} MiB`
  }
  const reading = metrics.map((key, i) => {
    const values = data?.[key] ?? {}
    return {
      key,
      label: t(`kthena.${history ? 'history.stats' : 'metrics'}.${labels[i]}`),
      items: (['average', 'peak'] as const).flatMap((stat) => {
        const value = values[stat]
        return value === undefined
          ? []
          : [{ key: stat, label: t(`kthena.history.stats.${stat}`), value: format(key, value) }]
      }),
    }
  })
  const observed = reading.filter(({ items }) => items.length > 0)

  if (!history && !pod)
    return <NothingCore title={t('kthena.metrics.noPod')} className="min-h-48 text-center" />

  return (
    <Card className="max-w-5xl">
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        {!history && (
          <CardAction>
            <Button
              size="sm"
              variant="outline"
              disabled={query.isFetching}
              onClick={() => void query.refetch()}
            >
              {t('common.refresh')}
            </Button>
          </CardAction>
        )}
      </CardHeader>
      <CardContent className="space-y-4">
        {options.length > 1 && (
          <Select value={pod.uid} onValueChange={setSelectedUID}>
            <SelectTrigger
              className="max-w-full"
              aria-label={t(
                history ? 'kthena.history.stats.selectPod' : 'kthena.metrics.selectPod'
              )}
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {options.map(({ uid, name }) => (
                <SelectItem key={uid} value={uid}>
                  {name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
        {(data || (!history && pod)) && (
          <div className="text-muted-foreground text-sm">
            <p className="font-mono wrap-anywhere">{data?.podName ?? pod?.name}</p>
            {data && (
              <p>
                {t('kthena.metrics.window', {
                  from: date.format(new Date(data.from)),
                  to: date.format(new Date(data.to)),
                })}
              </p>
            )}
          </div>
        )}
        {pod && <StatisticsQueryStatus query={query} errorDetail={query.error?.message} />}
        {(!pod || (!query.isPending && !query.isError && observed.length === 0)) && (
          <NothingCore
            title={t(
              history
                ? 'kthena.history.stats.empty'
                : pod
                  ? 'kthena.metrics.noSamples'
                  : 'kthena.metrics.noPod'
            )}
          />
        )}
        {observed.length > 0 &&
          (history ? (
            <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
              {observed.map(({ key, label, items }) => (
                <section className="rounded-md border p-3" key={key}>
                  <h3 className="mb-2 text-sm font-medium">{label}</h3>
                  <StatList className="grid-cols-2 gap-x-2" items={items} />
                </section>
              ))}
            </div>
          ) : (
            <StatList
              className="[&>div]:bg-muted/50 grid-cols-2 gap-3 lg:grid-cols-4 [&_dd]:mt-2 [&_dd]:leading-tight [&>div]:rounded-lg [&>div]:p-3"
              items={observed.map(({ key, label, items: [item] }) => ({
                key,
                label,
                value: item.value,
              }))}
            />
          ))}
      </CardContent>
    </Card>
  )
}
