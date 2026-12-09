/**
 * Copyright 2025 RAIDS Lab
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
import {
  ActivityIcon,
  CpuIcon,
  HardDriveIcon,
  LucideIcon,
  MemoryStick,
  ServerIcon,
} from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Cell, Label, Pie, PieChart, ResponsiveContainer } from 'recharts'

import { Badge } from '@/components/ui/badge'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Progress } from '@/components/ui/progress'
import { Separator } from '@/components/ui/separator'

import { DevicePanel } from '@/components/devices/device-panel'

import { IClusterNodeDetail, IClusterNodeGPU } from '@/services/api/cluster'

import { convertKResourceToResource } from '@/utils/resource'

type NodeInfoTabProps = {
  nodeDetail?: IClusterNodeDetail
  gpuDetail?: IClusterNodeGPU
}

function NodeInfoField({
  icon: Icon,
  label,
  value,
}: {
  icon: LucideIcon
  label: string
  value: string
}) {
  return (
    <div className="min-w-0 space-y-2">
      <dt className="text-muted-foreground flex items-start gap-2 text-sm">
        <Icon className="mt-0.5 size-4 shrink-0" />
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
  )
}

export const NodeInfoTab = ({ nodeDetail, gpuDetail }: NodeInfoTabProps) => {
  const { t } = useTranslation()
  const [isDataLoaded, setIsDataLoaded] = useState(false)

  useEffect(() => {
    if (nodeDetail?.used?.cpu !== undefined && nodeDetail?.capacity?.cpu !== undefined) {
      const timer = setTimeout(() => setIsDataLoaded(true), 50)
      return () => clearTimeout(timer)
    } else {
      setIsDataLoaded(false)
    }
  }, [nodeDetail?.used?.cpu, nodeDetail?.capacity?.cpu])

  if (!nodeDetail) return null

  const cpuUsedValue = nodeDetail.used?.cpu
    ? convertKResourceToResource('cpu', nodeDetail.used.cpu)
    : undefined
  const cpuCapacityValue = nodeDetail.capacity?.cpu
    ? convertKResourceToResource('cpu', nodeDetail.capacity.cpu)
    : undefined
  const cpuCapacity = cpuCapacityValue !== undefined ? cpuCapacityValue.toFixed(2) : '-'
  const cpuPercentage =
    cpuUsedValue !== undefined && cpuCapacityValue !== undefined && cpuCapacityValue > 0
      ? Math.round((cpuUsedValue / cpuCapacityValue) * 100)
      : 0

  const cpuChartData = isDataLoaded
    ? [
        { name: 'Used', value: cpuUsedValue || 0 },
        { name: 'Free', value: Math.max(0, (cpuCapacityValue || 0) - (cpuUsedValue || 0)) },
      ]
    : [
        { name: 'Used', value: 0 },
        { name: 'Free', value: cpuCapacityValue || 0 },
      ]

  const memoryUsedGi = nodeDetail.used?.memory
    ? convertKResourceToResource('memory', nodeDetail.used.memory)
    : undefined
  const memoryCapacityGi = nodeDetail.capacity?.memory
    ? convertKResourceToResource('memory', nodeDetail.capacity.memory)
    : undefined
  const memoryPercentage =
    memoryUsedGi !== undefined && memoryCapacityGi !== undefined && memoryCapacityGi > 0
      ? (memoryUsedGi / memoryCapacityGi) * 100
      : 0

  // 磁盘容量
  const diskCapacityGi = nodeDetail.capacity?.['ephemeral-storage']
    ? convertKResourceToResource('memory', nodeDetail.capacity['ephemeral-storage'])
    : undefined

  const CHART_COLORS = {
    used: 'var(--primary)',
    free: 'var(--muted)',
  }

  return (
    <div className="@container/node-info w-full min-w-0">
      <div className="grid min-w-0 grid-cols-1 gap-4 @min-[56rem]/node-info:grid-cols-2">
        <Card className="min-w-0">
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <ActivityIcon className="size-4 shrink-0" />
              {t('nodeDetail.info.basicInfo')}
            </CardTitle>
          </CardHeader>
          <CardContent className="min-w-0 space-y-4">
            <div className="space-y-3">
              <div className="space-y-1.5">
                <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 text-xs">
                  <div className="text-muted-foreground flex items-center gap-2">
                    <MemoryStick className="size-3.5 shrink-0" />
                    <span>{t('nodeDetail.info.memoryCapacity')}</span>
                  </div>
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <span className="font-mono font-medium [overflow-wrap:anywhere]">
                      {memoryUsedGi !== undefined && memoryCapacityGi !== undefined
                        ? `${memoryUsedGi.toFixed(2)} / ${memoryCapacityGi.toFixed(2)} GB`
                        : memoryCapacityGi !== undefined
                          ? `- / ${memoryCapacityGi.toFixed(2)} GB`
                          : '-'}
                    </span>
                    {memoryPercentage > 0 && (
                      <span className="text-muted-foreground font-mono text-[10px]">
                        ({memoryPercentage.toFixed(1)}%)
                      </span>
                    )}
                  </div>
                </div>
                <Progress value={memoryPercentage} className="h-1.5" />
              </div>

              <Separator className="mt-6" />

              <dl className="mt-6 grid grid-cols-[repeat(auto-fit,minmax(min(100%,12rem),1fr))] gap-4">
                <NodeInfoField
                  icon={HardDriveIcon}
                  label={t('nodeDetail.info.diskCapacity')}
                  value={diskCapacityGi !== undefined ? `${diskCapacityGi.toFixed(2)} GB` : '-'}
                />
                <NodeInfoField
                  icon={ServerIcon}
                  label={t('nodeDetail.info.kernelVersion')}
                  value={nodeDetail.kernelVersion || '-'}
                />
              </dl>
            </div>
          </CardContent>
        </Card>

        <Card className="@container/cpu min-w-0">
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <CpuIcon className="size-4 shrink-0" />
              {t('nodeDetail.info.cpuInfo')}
            </CardTitle>
          </CardHeader>
          <CardContent className="min-w-0">
            <div className="flex min-w-0 flex-col items-center gap-6 @min-[28rem]/cpu:flex-row">
              <div className="flex shrink-0 flex-col items-center gap-2">
                <div className="relative h-[100px] w-[100px]">
                  <ResponsiveContainer width="100%" height="100%">
                    <PieChart>
                      <Pie
                        data={cpuChartData}
                        cx="50%"
                        cy="50%"
                        innerRadius={30}
                        outerRadius={45}
                        startAngle={90}
                        endAngle={-270}
                        dataKey="value"
                        stroke="none"
                        isAnimationActive={isDataLoaded}
                        animationBegin={0}
                        animationDuration={800}
                      >
                        <Cell fill={CHART_COLORS.used} />
                        <Cell fill={CHART_COLORS.free} />
                        <Label
                          content={({ viewBox }) => {
                            if (viewBox && 'cx' in viewBox && 'cy' in viewBox) {
                              return (
                                <text
                                  x={viewBox.cx}
                                  y={viewBox.cy}
                                  textAnchor="middle"
                                  dominantBaseline="middle"
                                >
                                  <tspan
                                    x={viewBox.cx}
                                    y={viewBox.cy}
                                    className="fill-foreground text-lg font-bold"
                                  >
                                    {cpuPercentage}%
                                  </tspan>
                                </text>
                              )
                            }
                          }}
                        />
                      </Pie>
                    </PieChart>
                  </ResponsiveContainer>
                </div>
                {cpuUsedValue !== undefined && cpuCapacityValue !== undefined && (
                  <div className="text-muted-foreground font-mono text-[10px]">
                    {cpuUsedValue.toFixed(2)} / {cpuCapacityValue.toFixed(2)} Cores
                  </div>
                )}
              </div>
              <div className="flex w-full min-w-0 flex-1 flex-col justify-center gap-4">
                <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,7rem),1fr))] gap-4">
                  <div className="min-w-0">
                    <div className="text-muted-foreground mb-1 text-[10px] tracking-wider uppercase">
                      {t('nodeDetail.info.architecture')}
                    </div>
                    <div className="text-lg font-bold [overflow-wrap:anywhere]">
                      {nodeDetail.arch.toUpperCase()}
                    </div>
                  </div>
                  <div className="min-w-0">
                    <div className="text-muted-foreground mb-1 text-[10px] tracking-wider uppercase">
                      {t('nodeDetail.info.cpuCount')}
                    </div>
                    <div className="flex flex-wrap items-baseline gap-1">
                      <span className="text-lg font-bold [overflow-wrap:anywhere]">
                        {cpuCapacity}
                      </span>
                      <span className="text-muted-foreground text-xs">Cores</span>
                    </div>
                  </div>
                </div>
                <dl className="min-w-0 border-t pt-4">
                  <NodeInfoField
                    icon={CpuIcon}
                    label={t('nodeDetail.info.cpuModel')}
                    value={nodeDetail.cpuModel || '-'}
                  />
                </dl>
              </div>
            </div>
          </CardContent>
        </Card>

        <div className="min-w-0 @min-[56rem]/node-info:col-span-2">
          <DevicePanel node={nodeDetail.name} gpuDetail={gpuDetail} />
        </div>
      </div>
    </div>
  )
}

export default NodeInfoTab
