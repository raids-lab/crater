import { ActivityIcon, Cable, CpuIcon, MemoryStick, Zap } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'

import AcceleratorBadge from '@/components/badge/accelerator-badge'

import type { DeviceDisplayGroup } from './device-layout'

export function DeviceHardwareCard({ group }: { group: DeviceDisplayGroup }) {
  const { t } = useTranslation()
  const { metadata } = group
  const runtimeLabel = metadata?.vendorDomain?.includes('nvidia')
    ? `CUDA ${t('nodeDetail.info.version')}`
    : metadata?.vendorDomain?.includes('amd')
      ? `ROCm ${t('nodeDetail.info.version')}`
      : t('nodeDetail.info.version')
  const specs = [
    { icon: Cable, label: t('nodeDetail.gpu.driverVersion'), value: metadata?.driver || '-' },
    { icon: ActivityIcon, label: runtimeLabel, value: metadata?.runtimeVersion || '-' },
    {
      icon: MemoryStick,
      label: t('nodeDetail.gpu.memory'),
      value: metadata?.memory ? `${parseInt(metadata.memory, 10) / 1024} GB` : '-',
    },
    { icon: CpuIcon, label: t('nodeDetail.gpu.architecture'), value: metadata?.arch || '-' },
  ]

  return (
    <Card className="min-w-0">
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base">
          <Zap className="size-4 shrink-0" aria-hidden="true" />
          {t('nodeDetail.info.acceleratorInfo')}
        </CardTitle>
      </CardHeader>
      <CardContent className="min-w-0 space-y-6">
        <div className="bg-muted text-foreground flex min-w-0 flex-wrap items-center gap-3 rounded-md px-4 py-3">
          {metadata?.resourceName && <AcceleratorBadge acceleratorString={metadata.resourceName} />}
          <span className="min-w-0 text-base font-semibold tracking-tight [overflow-wrap:anywhere]">
            {(metadata?.product || group.label).toUpperCase()}
          </span>
        </div>

        <dl className="grid grid-cols-2 gap-4">
          {specs.map(({ icon: Icon, label, value }) => (
            <div key={label} className="min-w-0 space-y-2">
              <dt className="text-muted-foreground flex items-start gap-2 text-sm">
                <Icon className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
                <span className="min-w-0 [overflow-wrap:anywhere]">{label}</span>
              </dt>
              <dd>
                <Badge
                  variant="secondary"
                  className="max-w-full min-w-0 font-mono text-xs [overflow-wrap:anywhere] whitespace-normal"
                >
                  {value}
                </Badge>
              </dd>
            </div>
          ))}
        </dl>
      </CardContent>
    </Card>
  )
}
