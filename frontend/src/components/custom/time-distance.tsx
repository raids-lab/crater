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
// i18n-processed-v1.1.0 (no translatable strings)
import { format, formatDistanceToNow } from 'date-fns'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from '@/components/ui/tooltip'

import { dateLocale } from '@/utils/formatter'

import { cn } from '@/lib/utils'

export const TimeDistance = ({
  date,
  className,
  addSuffix = true,
}: {
  date?: string
  className?: string
  addSuffix?: boolean
}) => {
  const [timeDiff, setTimeDiff] = useState('')
  const startTime = useMemo(() => (date ? new Date(date) : null), [date])
  const { i18n } = useTranslation()
  const locale = dateLocale(i18n.resolvedLanguage ?? i18n.language)

  useEffect(() => {
    if (!startTime) return
    const updateTimeDiff = () => {
      const timeDifference = formatDistanceToNow(startTime, {
        locale,
        addSuffix,
      })
      // Strip approximate prefixes, but preserve phrases without digits (for
      // example, "less than a minute ago") so recent times never render blank.
      const stripped = timeDifference.replace(/^[^\d]*\s*/, '')
      setTimeDiff(stripped === '' ? timeDifference : stripped)
    }

    updateTimeDiff()
    const timer = setInterval(updateTimeDiff, 10000)
    return () => clearInterval(timer)
  }, [startTime, locale, addSuffix])

  if (!startTime) {
    return null
  }

  return (
    <TooltipProvider delayDuration={10}>
      <Tooltip>
        <TooltipTrigger className={cn('cursor-help', className)}>{timeDiff}</TooltipTrigger>
        <TooltipContent>{format(startTime, 'PPPp', { locale: locale })}</TooltipContent>
      </Tooltip>
    </TooltipProvider>
  )
}
