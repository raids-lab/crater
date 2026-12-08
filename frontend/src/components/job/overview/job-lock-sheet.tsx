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
import { useQuery } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { ClockIcon } from 'lucide-react'
import { useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DropdownMenuItem } from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'

import {
  jobLockReasonMaxLength,
  jobLockRequestSchema,
  useJobLockRequest,
} from '@/components/approval-order/use-job-lock-request'
import { DurationFields } from '@/components/form/duration-fields'
import FormLabelMust from '@/components/form/form-label-must'
import SandwichSheet, { SandwichLayout } from '@/components/sheet/sandwich-sheet'

import { NodeStatus } from '@/services/api/cluster'
import { IJobInfo } from '@/services/api/vcjob'
import { queryNodes } from '@/services/query/node'

interface JobLockSheetProps {
  isOpen: boolean
  onOpenChange: (open: boolean) => void
  jobName: string
}

export const JobLockSheet = ({ isOpen, onOpenChange, jobName }: JobLockSheetProps) => {
  const { isSubmitting, submitJobLock } = useJobLockRequest()
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [duration, setDuration] = useState<{ days: number; hours: number; totalHours: number }>({
    days: 0,
    hours: 0,
    totalHours: 0,
  })
  const [reason, setReason] = useState('')
  const request = { jobName, hours: duration.totalHours, reason }
  const validRequest = jobLockRequestSchema.safeParse(request).success

  const commonReasons = ['模型训练尚未结束', '需要保留环境进行调试', '等待数据处理']

  const handleDurationChange = useCallback(
    (val: { days: number; hours: number; totalHours: number }) => setDuration(val),
    []
  )
  const handleSubmit = async () => {
    try {
      if (!(await submitJobLock(request))) return
      onOpenChange(false)
      setDuration({ days: 0, hours: 0, totalHours: 0 })
      setReason('')
      toast.success(t('jobLock.requestCreated'), {
        action: {
          label: t('navigation.myOrders'),
          onClick: () => void navigate({ to: '/portal/more/orders' }),
        },
      })
    } catch {
      toast.error(t('craterAgent.approval.saveFailed'))
    }
  }

  return (
    <SandwichSheet
      isOpen={isOpen}
      onOpenChange={onOpenChange}
      title={t('craterAgent.approval.new')}
      description={t('jobLock.requestDescription', { jobName })}
      className="w-full sm:w-[25vw] sm:max-w-none sm:min-w-[600px]"
    >
      <SandwichLayout
        footer={
          <>
            <Button variant="outline" onClick={() => onOpenChange(false)} disabled={isSubmitting}>
              取消
            </Button>
            <Button onClick={handleSubmit} disabled={isSubmitting || !validRequest}>
              {isSubmitting ? '提交中...' : '提交申请'}
            </Button>
          </>
        }
      >
        <div className="bg-muted/40 mt-4 space-y-2 rounded-md p-4 text-sm">
          <p>{t('jobLock.cleanupPolicy')}</p>
          <p>{t('jobLock.autoApprovalPolicy')}</p>
        </div>

        <div className="grid gap-6 py-6">
          <div>
            <div className="mb-2 block text-sm">
              延长时间
              <span className="ml-1 inline-block align-middle">
                <FormLabelMust />
              </span>
            </div>
            <DurationFields
              value={{ days: duration.days, hours: duration.hours }}
              onChange={handleDurationChange}
              origin={null}
              showPreview={true}
            />
          </div>

          <div>
            <div className="mb-2">
              <div className="text-sm font-medium">
                申请原因
                <span className="ml-1 inline-block align-middle">
                  <FormLabelMust />
                </span>
              </div>
            </div>

            <div>
              <Input
                value={reason}
                onChange={(e) => setReason(e.target.value)}
                maxLength={jobLockReasonMaxLength}
                className="w-full"
                placeholder="请输入申请原因"
              />
              <div className="flex gap-2 overflow-x-auto pt-2 pb-1">
                {commonReasons.map((r) => (
                  <Badge
                    key={r}
                    variant="outline"
                    className="shrink-0 cursor-pointer border-orange-600 bg-orange-50 text-orange-600 transition-colors hover:bg-orange-100 dark:border-orange-500 dark:bg-orange-950 dark:text-orange-400 dark:hover:bg-orange-900"
                    onClick={() => setReason(r)}
                  >
                    {r}
                  </Badge>
                ))}
              </div>
            </div>
          </div>
        </div>
      </SandwichLayout>
    </SandwichSheet>
  )
}

interface JobLockMenuItemProps {
  jobInfo: IJobInfo
  onLock: () => void
}

export const JobLockMenuItem = ({ jobInfo, onLock }: JobLockMenuItemProps) => {
  const { t } = useTranslation()
  const { data: nodes } = useQuery(queryNodes())

  const areNodesReady = useMemo(() => {
    if (!jobInfo.nodes || jobInfo.nodes.length === 0) return true
    if (!nodes) return true

    const jobNodes = nodes.filter((node) => jobInfo.nodes.includes(node.name))
    if (jobNodes.length === 0) return true

    return jobNodes.every((node) => node.status === NodeStatus.Ready)
  }, [jobInfo.nodes, nodes])

  const handleLockClick = (e: React.MouseEvent) => {
    if (!areNodesReady) {
      e.preventDefault()
      toast.error(t('jobs.lock.nodeUnavailable'))
      return
    }

    onLock()
  }

  return (
    <DropdownMenuItem
      onClick={handleLockClick}
      className={!areNodesReady ? 'cursor-not-allowed opacity-50' : ''}
    >
      <div className="flex w-full items-center gap-2">
        <ClockIcon className="text-highlight-blue size-4" />
        {t('jobs.actions.dropdown.requestLock')}
      </div>
    </DropdownMenuItem>
  )
}
