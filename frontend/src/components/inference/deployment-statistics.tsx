import { useQuery } from '@tanstack/react-query'
import { BarChart3Icon } from 'lucide-react'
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

import { StatList } from '@/components/metrics/stat-list'
import { MetricSection } from '@/components/ui-custom/metric-section'

import { type KthenaPodRun, apiKthenaPodStatistics } from '@/services/api/inference'

import { useInferenceKeys } from '@/hooks/inference/use-inference-keys'

export function DeploymentStatistics({
  id,
  runs,
  admin = false,
}: {
  id: string
  runs?: KthenaPodRun[]
  admin?: boolean
}) {
  const { t, i18n } = useTranslation()
  const keys = useInferenceKeys(admin)
  const [selected, setSelected] = useState('')
  const podUID = runs?.find((run) => run.uid === selected)?.uid ?? runs?.[0]?.uid ?? ''
  const dataQuery = useQuery({
    queryKey: [...keys.detail(id), 'statistics', podUID] as const,
    queryFn: async ({ queryKey: [, admin], signal }) =>
      (await apiKthenaPodStatistics(id, podUID, signal, admin)).data,
    enabled: !!podUID,
    staleTime: 5 * 60_000,
    retry: false,
  })
  const data = dataQuery.data
  const language = i18n.resolvedLanguage
  const number = new Intl.NumberFormat(language, { maximumFractionDigits: 2 })
  const percentage = new Intl.NumberFormat(language, { style: 'percent', maximumFractionDigits: 2 })
  const date = new Intl.DateTimeFormat(language, { dateStyle: 'short', timeStyle: 'medium' })
  const formatMemory = (value: number) =>
    value >= 1024 ? `${number.format(value / 1024)} GiB` : `${number.format(value)} MiB`
  const metrics = [
    {
      key: 'cpu',
      label: t('kthena.history.stats.cpu'),
      values: data?.cpuCores,
      format: number.format,
    },
    {
      key: 'memory',
      label: t('kthena.history.stats.memory'),
      values: data?.memoryMiB,
      format: formatMemory,
    },
    {
      key: 'gpu',
      label: t('kthena.history.stats.gpu'),
      values: data?.gpuUtilization,
      format: percentage.format,
    },
    {
      key: 'gpu-memory',
      label: t('kthena.history.stats.gpuMemory'),
      values: data?.gpuMemoryMiB,
      format: formatMemory,
    },
  ]

  return (
    <div className="max-w-5xl space-y-3">
      {runs && runs.length > 1 && (
        <Select value={podUID} onValueChange={setSelected}>
          <SelectTrigger aria-label={t('kthena.history.stats.selectPod')} className="max-w-full">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {runs.map((run) => (
              <SelectItem key={run.uid} value={run.uid}>
                {date.format(new Date(run.startedAt))} – {date.format(new Date(run.endedAt))}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      )}
      {data && (
        <div className="text-muted-foreground space-y-1 text-sm">
          <p className="font-mono wrap-anywhere">{data.podName}</p>
          <p>
            {t('kthena.metrics.window', {
              from: date.format(new Date(data.from)),
              to: date.format(new Date(data.to)),
            })}
          </p>
        </div>
      )}
      <MetricSection
        title={t('kthena.history.stats.title')}
        icon={<BarChart3Icon className="size-4" />}
        className="md:grid-cols-2 lg:grid-cols-4"
      >
        {metrics
          .filter(({ values }) => values != null)
          .map(({ key, label, values, format }) => (
            <Card key={key} className="gap-3 py-4">
              <CardHeader className="px-4">
                <CardTitle className="text-sm">{label}</CardTitle>
              </CardHeader>
              <CardContent className="px-4">
                <StatList
                  className="grid-cols-2 gap-x-2"
                  items={[
                    {
                      key: 'mean',
                      label: t('kthena.history.stats.average'),
                      value: values?.average,
                    },
                    { key: 'peak', label: t('kthena.history.stats.peak'), value: values?.peak },
                  ]
                    .filter(({ value }) => value !== undefined)
                    .map(({ value, ...item }) => ({
                      ...item,
                      value: value !== undefined ? format(value) : '',
                    }))}
                />
              </CardContent>
            </Card>
          ))}
        {podUID && dataQuery.isPending && (
          <p role="status" className="text-muted-foreground col-span-full text-sm">
            {t('kthena.history.stats.loading')}
          </p>
        )}
        {dataQuery.isError && (
          <Alert variant="destructive" className="col-span-full">
            <AlertDescription className="col-start-1 flex flex-wrap items-center gap-3">
              <span>{t('kthena.history.stats.failed')}</span>
              <Button variant="outline" size="sm" onClick={() => void dataQuery.refetch()}>
                {t('common.refresh')}
              </Button>
            </AlertDescription>
          </Alert>
        )}
        {(!podUID || (dataQuery.isSuccess && !data)) && (
          <p className="text-muted-foreground col-span-full text-sm">
            {t('kthena.history.stats.empty')}
          </p>
        )}
      </MetricSection>
    </div>
  )
}
