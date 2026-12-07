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
  CheckCircle2Icon,
  CircleAlertIcon,
  Clock3Icon,
  HelpCircleIcon,
  XCircleIcon,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

interface CronJobRecordStatusProps {
  status: string
}

const appearances = {
  success: { icon: CheckCircle2Icon, color: 'text-green-600' },
  failed: { icon: XCircleIcon, color: 'text-red-600' },
  partial_failure: { icon: CircleAlertIcon, color: 'text-amber-700 dark:text-amber-400' },
  canceled: { icon: CircleAlertIcon, color: 'text-muted-foreground' },
  running: { icon: Clock3Icon, color: 'text-blue-600 dark:text-blue-400' },
  unknown: { icon: HelpCircleIcon, color: 'text-muted-foreground' },
} as const

export default function CronJobRecordStatus({ status }: CronJobRecordStatusProps) {
  const { t } = useTranslation()
  const key = Object.prototype.hasOwnProperty.call(appearances, status)
    ? (status as keyof typeof appearances)
    : 'unknown'
  const { icon: Icon, color } = appearances[key]

  return (
    <div className={`flex items-center gap-1 ${color}`}>
      <Icon aria-hidden className="size-4" />
      <span>{t(`cronJob.record.table.${key}`)}</span>
    </div>
  )
}
