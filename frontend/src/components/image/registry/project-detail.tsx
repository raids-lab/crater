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
import { type UseQueryResult, useQuery } from '@tanstack/react-query'
import { BoxIcon, HardDriveIcon, KeyIcon, UserRoundIcon } from 'lucide-react'
import { type FC, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'

import LoadingCircleIcon from '@/components/icon/loading-circle-icon'
import { StatisticsQueryStatus } from '@/components/metrics/statistics-query-status'

import { type HarborImageList, apiUserGetQuota } from '@/services/api/imagepack'

import { UserHarborCredentialsDialog } from './user-harbor-credentials-dialog'

interface ProjectDetailProps {
  inventory: UseQueryResult<HarborImageList, Error>
}

export const ProjectDetail: FC<ProjectDetailProps> = ({ inventory }) => {
  const { t, i18n } = useTranslation()
  const [isDialogOpen, setIsDialogOpen] = useState(false)
  const quotaQuery = useQuery({
    queryKey: ['imagepack', 'quota'],
    queryFn: () => apiUserGetQuota(),
    select: (res) => res.data,
  })
  const gib = new Intl.NumberFormat(i18n.resolvedLanguage, { maximumFractionDigits: 2 })
  const quota = quotaQuery.data
  const quotaText =
    quota?.unlimited || (quota && quota.quota < 0)
      ? t('imageBuild.harbor.unlimitedQuota')
      : quota && `${gib.format(quota.quota)} GiB`
  return (
    <>
      <div className="grid grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-4">
        <Card className="shadow-xs">
          <CardHeader>
            <CardTitle className="flex items-center gap-1.5 text-base">
              <BoxIcon className="text-primary size-5" />
              {t('imageBuild.harbor.imageCount')}
            </CardTitle>
          </CardHeader>
          <CardContent>
            <p className="text-2xl font-bold">
              {inventory.isError ? '—' : (inventory.data?.images.length ?? '—')}
            </p>
            <StatisticsQueryStatus query={inventory} />
          </CardContent>
        </Card>
        <Card className="shadow-xs">
          <CardHeader>
            <CardTitle className="flex items-center gap-1.5 text-base">
              <HardDriveIcon className="text-primary size-5" />
              存储用量
            </CardTitle>
          </CardHeader>
          <CardContent>
            <p className="text-2xl font-bold">
              {quotaQuery.isLoading ? (
                <LoadingCircleIcon />
              ) : quotaQuery.isSuccess ? (
                `${gib.format(quotaQuery.data.used)} GiB / ${quotaText}`
              ) : (
                '—'
              )}
            </p>
            <StatisticsQueryStatus query={quotaQuery} />
          </CardContent>
        </Card>

        <Card className="shadow-xs">
          <CardHeader>
            <CardTitle className="flex items-center gap-1.5 text-base">
              <UserRoundIcon className="text-primary size-5" />
              仓库项目
            </CardTitle>
          </CardHeader>
          <CardContent>
            <p className="text-2xl font-bold">
              {quotaQuery.isLoading ? (
                <LoadingCircleIcon />
              ) : (
                (inventory.data?.project ?? quotaQuery.data?.project ?? '—')
              )}
            </p>
          </CardContent>
        </Card>

        <Card className="shadow-xs">
          <CardHeader>
            <CardTitle className="flex items-center gap-1.5 text-base">
              <KeyIcon className="text-primary size-5" />
              访问凭据
            </CardTitle>
          </CardHeader>
          <CardContent>
            <Button variant="outline" onClick={() => setIsDialogOpen(true)} className="w-full">
              获取初始凭据
            </Button>
          </CardContent>
        </Card>
      </div>

      <UserHarborCredentialsDialog isDialogOpen={isDialogOpen} setIsDialogOpen={setIsDialogOpen} />
    </>
  )
}
