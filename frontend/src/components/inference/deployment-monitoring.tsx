import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import Loading from '@/components/placeholder/loading-spinner'
import { NothingCore } from '@/components/placeholder/nothing'

import { type KthenaPod, apiKthenaPodMetrics } from '@/services/api/inference'

import { useInferenceKeys } from '@/hooks/inference/use-inference-keys'

export function DeploymentMonitoring({
  id,
  pods,
  admin = false,
}: {
  id: string
  pods: KthenaPod[]
  admin?: boolean
}) {
  const { t, i18n } = useTranslation()
  const keys = useInferenceKeys(admin)
  const [selectedUID, setSelectedUID] = useState('')
  const scheduled = pods.filter((pod) => pod.nodeName)
  const pod = scheduled.find((item) => item.uid === selectedUID) ?? scheduled[0]
  const podName = pod?.name ?? ''
  const podUID = pod?.uid ?? ''
  const query = useQuery({
    queryKey: [...keys.detail(id), 'metrics', podName, podUID] as const,
    queryFn: async ({ queryKey: [, admin], signal }) =>
      (await apiKthenaPodMetrics(id, { name: podName, uid: podUID }, signal, admin)).data,
    enabled: !!podUID,
    staleTime: 60_000,
  })
  const data = query.data
  const language = i18n.resolvedLanguage
  const number = new Intl.NumberFormat(language, { maximumFractionDigits: 2 })
  const percentage = new Intl.NumberFormat(language, { style: 'percent', maximumFractionDigits: 1 })
  const date = new Intl.DateTimeFormat(language, { dateStyle: 'short', timeStyle: 'short' })
  const metrics = [
    [t('kthena.metrics.cpu'), data?.cpuCores, ''],
    [t('kthena.metrics.memory'), data?.memoryMiB, ' MiB'],
    [t('kthena.metrics.gpu'), data?.gpuUtilization, '%'],
    [t('kthena.metrics.gpuMemory'), data?.gpuMemoryMiB, ' MiB'],
  ] as const

  if (!pod)
    return <NothingCore title={t('kthena.metrics.noPod')} className="min-h-48 text-center" />

  return (
    <Card className="max-w-4xl">
      <CardHeader className="gap-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <CardTitle>{t('kthena.detail.monitorTab')}</CardTitle>
          <Button
            size="sm"
            variant="outline"
            disabled={query.isFetching}
            onClick={() => void query.refetch()}
          >
            {t('common.refresh')}
          </Button>
        </div>
        {scheduled.length > 1 ? (
          <Select value={pod.uid} onValueChange={setSelectedUID}>
            <SelectTrigger className="max-w-full" aria-label={t('kthena.metrics.selectPod')}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {scheduled.map((item) => (
                <SelectItem key={item.uid} value={item.uid}>
                  {item.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        ) : (
          <p className="font-mono text-sm wrap-anywhere">{pod.name}</p>
        )}
      </CardHeader>
      <CardContent>
        {query.isPending && <Loading />}
        {query.isError && (
          <Alert variant="destructive">
            <AlertDescription className="col-start-1 wrap-anywhere">
              {query.error.message}
            </AlertDescription>
          </Alert>
        )}
        {query.isSuccess &&
          (!data || metrics.every(([, value]) => value === undefined) ? (
            <NothingCore title={t('kthena.metrics.noSamples')} className="min-h-32 text-center" />
          ) : (
            <div className="space-y-3">
              <p className="text-muted-foreground text-sm">
                {t('kthena.metrics.window', {
                  from: date.format(new Date(data.from)),
                  to: date.format(new Date(data.to)),
                })}
              </p>
              <dl className="divide-y rounded-md border">
                {metrics.map(([label, value, unit]) => (
                  <div key={label} className="flex justify-between gap-3 px-3 py-2 text-sm">
                    <dt>{label}</dt>
                    <dd className="text-muted-foreground shrink-0 tabular-nums">
                      {value === undefined
                        ? '—'
                        : unit === '%'
                          ? percentage.format(value)
                          : number.format(value) + unit}
                    </dd>
                  </div>
                ))}
              </dl>
            </div>
          ))}
      </CardContent>
    </Card>
  )
}
