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
import { ArrowDownUp, Cpu, Gpu as GpuIcon, MemoryStick as Memory } from 'lucide-react'

import type { IJupyterDetail, ProfileData } from '@/services/api/vcjob'

import { MetricCard } from '../ui-custom/metric-card'
import { MetricSection } from '../ui-custom/metric-section'
import { ProgressCard } from '../ui-custom/progress-card'
import { JobInfoSections } from './schedule-info-section'

type ProfileField = [
  field: keyof ProfileData,
  label: string,
  description: string,
  unit?: string,
  limit?: keyof ProfileData,
]

const profileGroups = [
  {
    title: 'CPU 相关指标',
    icon: Cpu,
    fields: [
      ['cpu_usage_avg', 'Average CPU Usage', '作业运行期间 CPU 平均使用量', 'Core', 'cpu_limit'],
      ['cpu_usage_max', 'Maximum CPU Usage', '作业运行期间 CPU 峰值使用量', 'Core', 'cpu_limit'],
      ['cpu_usage_std', 'CPU Usage Std Dev', '作业运行期间 CPU 使用量标准差', 'Core', 'cpu_limit'],
      ['cpu_mem_avg', 'Average CPU Memory', '作业运行期间内存平均使用量', 'MB', 'mem_limit'],
      ['cpu_mem_max', 'Maximum CPU Memory', '作业运行期间内存峰值使用量', 'MB', 'mem_limit'],
      ['cpu_mem_std', 'CPU Memory Std Dev', '作业运行期间内存使用量标准差', 'MB', 'mem_limit'],
    ],
  },
  {
    title: 'GPU 利用率相关指标',
    icon: GpuIcon,
    fields: [
      ['gpu_util_avg', 'Average GPU Utilization', '作业运行期间 GPU 平均利用率'],
      ['gpu_util_max', 'Maximum GPU Utilization', '作业运行期间 GPU 峰值利用率'],
      ['gpu_util_std', 'GPU Utilization Std Dev', '运行期间 GPU 利用率的标准差'],
    ],
  },
  {
    title: 'GPU 内存相关指标',
    icon: Memory,
    fields: [
      [
        'gpu_mem_avg',
        'Average GPU Memory',
        '作业运行期间 GPU 内存平均使用量',
        'MB',
        'gpu_mem_total',
      ],
      [
        'gpu_mem_max',
        'Maximum GPU Memory',
        '作业运行期间 GPU 内存峰值使用量',
        'MB',
        'gpu_mem_total',
      ],
      [
        'gpu_mem_std',
        'GPU Memory Std Dev',
        '作业运行期间 GPU 内存使用量标准差',
        'MB',
        'gpu_mem_total',
      ],
      ['dram_util_avg', 'Average DRAM Utilization', '作业运行期间 DRAM 平均利用率'],
      ['dram_util_max', 'Maximum DRAM Utilization', '作业运行期间 DRAM 峰值利用率'],
      ['dram_util_std', 'DRAM Utilization Std Dev', '作业运行期间 DRAM 利用率标准差'],
      ['mem_copy_util_avg', 'Average Memory Copy Utilization', '作业运行期间内存拷贝平均利用率'],
      ['mem_copy_util_max', 'Maximum Memory Copy Utilization', '作业运行期间内存拷贝峰值利用率'],
      ['mem_copy_util_std', 'Memory Copy Utilization Std Dev', '作业运行期间内存拷贝利用率标准差'],
    ],
  },
  {
    title: 'GPU 流式多处理器相关指标',
    icon: GpuIcon,
    fields: [
      ['sm_active_avg', 'Average SM Active', '作业运行期间 GPU 流式多处理器平均活跃度'],
      ['sm_active_max', 'Maximum SM Active', '作业运行期间 GPU 流式多处理器峰值活跃度'],
      ['sm_active_std', 'SM Active Std Dev', '作业运行期间 GPU 流式多处理器活跃度标准差'],
      ['sm_occupancy_avg', 'Average SM Occupancy', '作业运行期间 GPU 流式多处理器平均占用率'],
      ['sm_occupancy_max', 'Maximum SM Occupancy', '作业运行期间 GPU 流式多处理器峰值占用率'],
      ['sm_occupancy_std', 'SM Occupancy Std Dev', '作业运行期间 GPU 流式多处理器占用率标准差'],
      ['sm_util_avg', 'SM Utilization Std Dev', '作业运行期间 GPU 流式多处理器平均利用率', ''],
      ['sm_util_max', 'SM Utilization Std Dev', '作业运行期间 GPU 流式多处理器峰值利用率', ''],
      ['sm_util_std', 'SM Utilization Std Dev', '作业运行期间 GPU 流式多处理器利用率标准差', ''],
    ],
  },
  {
    title: 'Tensor 相关指标',
    icon: GpuIcon,
    fields: [
      ['tensor_active_avg', 'Average Tensor Active', '作业运行期间 Tensor 平均活跃度'],
      ['tensor_active_max', 'Maximum Tensor Active', '作业运行期间 Tensor 峰值活跃度'],
      ['tensor_active_std', 'Tensor Active Std Dev', '作业运行期间 Tensor 活跃度标准差'],
    ],
  },
  {
    title: 'FP 相关指标',
    icon: GpuIcon,
    fields: [
      ['fp64_active_avg', 'Average FP64 Active', '作业运行期间 FP64 平均活跃度'],
      ['fp64_active_max', 'Maximum FP64 Active', '作业运行期间 FP64 峰值活跃度'],
      ['fp64_active_std', 'FP64 Active Std Dev', '作业运行期间 FP64 活跃度标准差'],
      ['fp32_active_avg', 'Average FP32 Active', '作业运行期间 FP32 平均活跃度'],
      ['fp32_active_max', 'Maximum FP32 Active', '作业运行期间 FP32 峰值活跃度'],
      ['fp32_active_std', 'FP32 Active Std Dev', '作业运行期间 FP32 活跃度标准差'],
      ['fp16_active_avg', 'Average FP16 Active', '作业运行期间 FP16 平均活跃度'],
      ['fp16_active_max', 'Maximum FP16 Active', '作业运行期间 FP16 峰值活跃度'],
      ['fp16_active_std', 'FP16 Active Std Dev', '作业运行期间 FP16 活跃度标准差'],
    ],
  },
  {
    title: 'PCIe 传输相关指标',
    icon: ArrowDownUp,
    fields: [
      ['pcie_tx_avg', 'Average PCIe TX', '作业运行期间 PCIe 平均传输速率', 'MB/s'],
      ['pcie_tx_max', 'Maximum PCIe TX', '作业运行期间 PCIe 峰值传输速率', 'MB/s'],
      ['pcie_rx_avg', 'Average PCIe RX', '作业运行期间 PCIe 平均接收速率', 'MB/s'],
      ['pcie_rx_max', 'Maximum PCIe RX', '作业运行期间 PCIe 峰值接收速率', 'MB/s'],
    ],
  },
] satisfies { title: string; icon: typeof Cpu; fields: ProfileField[] }[]

export default function ProfileDashboard({ data }: { data: IJupyterDetail }) {
  const profile = data.profileData
  return (
    <div className="space-y-6">
      <JobInfoSections data={data} />
      {profile &&
        profileGroups.map(({ title, icon: Icon, fields }) => {
          const cards = fields.flatMap(([field, label, description, unit, limit]) => {
            const value = profile[field]
            if (value === undefined) return []
            const props = { title: label, description, value }
            return [
              unit === undefined || limit ? (
                <ProgressCard
                  key={field}
                  {...props}
                  unit={unit}
                  max={limit ? profile[limit] : undefined}
                  showPercentage={!limit}
                />
              ) : (
                <MetricCard key={field} {...props} unit={unit} />
              ),
            ]
          })
          return (
            cards.length > 0 && (
              <MetricSection key={title} title={title} icon={<Icon className="size-5" />}>
                {cards}
              </MetricSection>
            )
          )
        })}
    </div>
  )
}
