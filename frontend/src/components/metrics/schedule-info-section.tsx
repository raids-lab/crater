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
import { formatDistanceStrict } from 'date-fns'
import { zhCN } from 'date-fns/locale'
import { ClockIcon } from 'lucide-react'

import { IJupyterDetail } from '@/services/api/vcjob'

import { formatElapsedSeconds } from '@/utils/formatter'

import { MetricCard } from '../ui-custom/metric-card'
import { MetricSection } from '../ui-custom/metric-section'
import { TerminatedSection } from './terminated-section'

const secondsPerUnit = { h: 3600, m: 60, s: 1, ms: 1e-3, µs: 1e-6, ns: 1e-9 }

function pullDurationSeconds(duration: string) {
  let seconds = 0
  for (const [, value, unit] of duration.matchAll(/(\d+(?:\.\d+)?)(ms|µs|ns|h|m|s)/g)) {
    seconds += Number(value) * secondsPerUnit[unit as keyof typeof secondsPerUnit]
  }
  return seconds
}

export function JobInfoSections({ data }: { data: IJupyterDetail }) {
  const { completedAt, createdAt, startedAt, scheduleData, terminatedStates } = data
  const metrics = []
  if (completedAt && createdAt && startedAt) {
    const start = new Date(startedAt)
    const pull = pullDurationSeconds(scheduleData?.imagePullTime ?? '')
    const wait = Math.max(0, (start.getTime() - Date.parse(createdAt)) / 1000 - pull)
    metrics.push(
      {
        title: '作业排队用时',
        value: formatElapsedSeconds(wait, zhCN),
        description: '作业从创建到被调度到节点的时间',
      },
      {
        title: '镜像拉取用时',
        value: formatElapsedSeconds(pull, zhCN),
        description: '镜像拉取所花费的时间，为空说明镜像已缓存',
      },
      {
        title: '作业运行用时',
        value: formatDistanceStrict(new Date(completedAt), start, { locale: zhCN }),
        description: '作业执行的总时长',
      }
    )
  }

  return (
    <>
      {terminatedStates?.map((state, index) => (
        <TerminatedSection key={index} state={state} index={index} />
      ))}
      {metrics.length > 0 && (
        <MetricSection title="作业调度信息" icon={<ClockIcon className="size-5" />}>
          {metrics
            .filter(({ value }) => value)
            .map((metric) => (
              <MetricCard key={metric.title} {...metric} unit="" />
            ))}
        </MetricSection>
      )}
    </>
  )
}
