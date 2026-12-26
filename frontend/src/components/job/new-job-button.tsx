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
import { linkOptions, useNavigate } from '@tanstack/react-router'
import { t } from 'i18next'
import { PlusCircleIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import ListedButton, { SplitButtonItem } from '@/components/button/listed-button'

import { JobType } from '@/services/api/vcjob'
import { queryJobCreationRestrictions } from '@/services/query/job'

export const linkJupyterJob = linkOptions({
  to: '/portal/jobs/new/jupyter-job',
  search: { fromJob: '', fromTemplate: 0 },
  get label() {
    return t('jobs.new.jupyterJob')
  },
})

export const linkWebIDEJob = linkOptions({
  to: '/portal/jobs/new/webide-job',
  search: { fromJob: '', fromTemplate: 0 },
  get label() {
    return t('jobs.new.webIDEJob')
  },
})

export const linkPyTorchDDPJob = linkOptions({
  to: '/portal/jobs/new/pytorch-ddp-job',
  search: { fromJob: '', fromTemplate: 0 },
  get label() {
    return t('jobs.new.pytorchDDPJob')
  },
})

export const linkTensorFlowPSJob = linkOptions({
  to: '/portal/jobs/new/tensorflow-ps-job',
  search: { fromJob: '', fromTemplate: 0 },
  get label() {
    return t('jobs.new.tensorflowPSJob')
  },
})

export const linkSingleJob = linkOptions({
  to: '/portal/jobs/new/single-job',
  search: { fromJob: '', fromTemplate: 0 },
  get label() {
    return t('jobs.new.singleJob')
  },
})

export const interOptions = [linkJupyterJob, linkWebIDEJob]

export const customOptions = [linkPyTorchDDPJob, linkTensorFlowPSJob, linkSingleJob]

export const allOptions = [...interOptions, ...customOptions]

export const getNewJobLink = (jobType: JobType) => {
  switch (jobType) {
    case JobType.Jupyter:
      return linkJupyterJob
    case JobType.WebIDE:
      return linkWebIDEJob
    case JobType.Custom:
      return linkSingleJob
    case JobType.Tensorflow:
      return linkTensorFlowPSJob
    case JobType.Pytorch:
      return linkPyTorchDDPJob
    default:
      return linkSingleJob
  }
}

export function useNewJobLink(jobType?: JobType) {
  const { data } = useQuery({
    ...queryJobCreationRestrictions,
    enabled: jobType === JobType.WebIDE,
  })
  if (!jobType || (jobType === JobType.WebIDE && data?.disableWebIDE !== false)) return null
  return getNewJobLink(jobType)
}

const ListedNewJobButton = ({ mode }: { mode: 'inter' | 'custom' | 'all' }) => {
  const navigate = useNavigate()
  const { t } = useTranslation()
  const { data, isLoading } = useQuery({
    ...queryJobCreationRestrictions,
    enabled: mode !== 'custom',
  })
  if (isLoading) return null
  const options = { inter: interOptions, custom: customOptions, all: allOptions }[mode]
  const items: SplitButtonItem[] = options
    .filter((option) => option !== linkWebIDEJob || data?.disableWebIDE === false)
    .map((option) => ({
      key: option.to,
      title: option.label,
      action: () => navigate(option),
    }))

  return (
    <ListedButton
      icon={<PlusCircleIcon className="size-4" />}
      renderTitle={(title) => `${t('jobs.new.action')}${title || ''}`}
      itemTitle={t('jobs.new.type')}
      items={items}
      cacheKey={mode}
    />
  )
}

export default ListedNewJobButton
