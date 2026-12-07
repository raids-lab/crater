import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { CartesianGrid, Line, LineChart, XAxis, YAxis } from 'recharts'
import { z } from 'zod'

import { Button } from '@/components/ui/button'
import { ChartContainer, ChartTooltip, ChartTooltipContent } from '@/components/ui/chart'

import { formatBytes } from '@/utils/formatter'

const metricSeries = z.object({
  metric: z.string(),
  unit: z.enum(['cores', 'MiB', 'percent', 'B/s']),
  status: z.enum(['available', 'no_samples', 'failed']),
  observed: z.number().int().min(0).max(80),
  samples: z.array(z.number().nullable()).max(80).optional(),
  max: z.number().optional(),
  mean: z.number().optional(),
})

const metricResult = z.object({
  data: z.object({
    jobName: z.string().optional(),
    nodeName: z.string().optional(),
    trend: z.object({
      from: z.string().refine((value) => Number.isFinite(Date.parse(value))),
      to: z.string().refine((value) => Number.isFinite(Date.parse(value))),
      stepSeconds: z.number().int().min(1).max(14_400),
      series: z.array(metricSeries).min(1).max(4),
    }),
  }),
})

export default function AgentMetricChart({ output }: { output: unknown }) {
  const { t, i18n } = useTranslation()
  const [selected, setSelected] = useState<string>()
  const parsed = metricResult.safeParse(output)
  if (!parsed.success) return null

  const { jobName, nodeName, trend } = parsed.data.data
  const current =
    trend.series.find((series) => series.metric === selected) ??
    trend.series.find((series) => series.observed > 0) ??
    trend.series[0]
  const name = t(`craterAgent.metrics.${current.metric}`, { defaultValue: current.metric })
  const clock = new Intl.DateTimeFormat(i18n.language, { hour: '2-digit', minute: '2-digit' })
  const dateTime = new Intl.DateTimeFormat(i18n.language, {
    dateStyle: 'short',
    timeStyle: 'medium',
  })
  const number = new Intl.NumberFormat(i18n.language, { maximumSignificantDigits: 4 })
  const unit = current.unit === 'cores' ? t('craterAgent.metrics.cores') : current.unit
  const showValue = (value: number) => {
    if (current.unit === 'B/s' && Math.abs(value) >= 1024) return `${formatBytes(value, 1)}/s`
    return current.unit === 'percent'
      ? `${number.format(value)}%`
      : `${number.format(value)} ${unit}`
  }
  const data = (current.samples ?? []).map((value, index) => ({
    at: Date.parse(trend.from) + index * trend.stepSeconds * 1000,
    value,
  }))
  const title = jobName
    ? t('craterAgent.metrics.jobTrend', { name: jobName })
    : t('craterAgent.metrics.nodeTrend', { name: nodeName })

  return (
    <figure className="bg-muted/20 min-w-0 space-y-2 rounded-lg border p-3">
      <figcaption className="space-y-0.5">
        <p className="text-sm font-medium wrap-anywhere">{title}</p>
        <p className="text-muted-foreground text-xs">
          {dateTime.format(new Date(trend.from))} – {dateTime.format(new Date(trend.to))}
        </p>
      </figcaption>
      {trend.series.length > 1 && (
        <div className="flex flex-wrap gap-1">
          {trend.series.map((series) => (
            <Button
              key={series.metric}
              type="button"
              size="sm"
              variant={current.metric === series.metric ? 'secondary' : 'ghost'}
              aria-pressed={current.metric === series.metric}
              onClick={() => setSelected(series.metric)}
              className="h-7 px-2 text-xs"
            >
              {t(`craterAgent.metrics.${series.metric}`, { defaultValue: series.metric })}
            </Button>
          ))}
        </div>
      )}
      {data.length > 0 ? (
        <>
          <ChartContainer
            config={{ value: { label: name, color: 'var(--chart-1)' } }}
            className="aspect-auto h-36 w-full"
          >
            <LineChart data={data} accessibilityLayer>
              <CartesianGrid vertical={false} />
              <XAxis
                dataKey="at"
                type="number"
                domain={['dataMin', 'dataMax']}
                tickCount={4}
                tickFormatter={(value: number) => clock.format(value)}
                tickLine={false}
              />
              <YAxis
                width={54}
                tickLine={false}
                tickCount={3}
                tickFormatter={(value: number) =>
                  current.unit === 'B/s' && Math.abs(value) >= 1024
                    ? formatBytes(value, 1)
                    : number.format(value)
                }
              />
              <ChartTooltip
                content={({ active, label, payload }) => (
                  <ChartTooltipContent
                    active={active}
                    payload={payload}
                    labelFormatter={
                      typeof label === 'number' && Number.isFinite(label)
                        ? () => dateTime.format(label)
                        : undefined
                    }
                    formatter={(value) => <span>{showValue(Number(value))}</span>}
                  />
                )}
              />
              <Line
                dataKey="value"
                type="linear"
                stroke="var(--color-value)"
                connectNulls={false}
                isAnimationActive={false}
                dot={current.observed === 1}
              />
            </LineChart>
          </ChartContainer>
          {current.mean !== undefined && current.max !== undefined && (
            <p className="text-muted-foreground text-xs">
              {t('craterAgent.metrics.summary', {
                count: current.observed,
                mean: showValue(current.mean),
                max: showValue(current.max),
              })}
            </p>
          )}
        </>
      ) : (
        <p className="text-muted-foreground text-xs">
          {t(
            current.status === 'failed'
              ? 'craterAgent.metrics.queryFailed'
              : 'craterAgent.metrics.noSamples'
          )}
        </p>
      )}
    </figure>
  )
}
