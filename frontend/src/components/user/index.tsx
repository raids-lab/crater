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
// i18n-processed-v1.1.0
// Modified code
import { useQuery } from '@tanstack/react-query'
import { useAtomValue } from 'jotai'
import {
  Activity,
  Calendar,
  ChartLineIcon,
  Database,
  GpuIcon,
  HardDrive,
  List,
  ShieldBanIcon,
  User,
  Users,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import TipBadge from '@/components/badge/tip-badge'
import { UserBanStatusBadge } from '@/components/badge/user-ban-status-badge'
import { TimeDistance } from '@/components/custom/time-distance'
import DetailPage, { DetailPageCoreProps } from '@/components/layout/detail-page'
import GrafanaIframe from '@/components/layout/embed/grafana-iframe'
// 引入新的通用组件
import { StatisticsDashboard } from '@/components/statistics/statistics-dashboard'
import TensorboardPanelList from '@/components/tensorboard/tensorboard-panel-list'

import { Role } from '@/services/api/auth'
import { apiGetUser } from '@/services/api/user'
import { USER_BAN_STATUS_REFETCH_INTERVAL } from '@/services/api/user-ban'
import { visibleUserFields } from '@/services/user-fields'

import useIsAdmin from '@/hooks/use-admin'
import { useUserFields } from '@/hooks/use-user-fields'

import { getUserPseudonym } from '@/utils/pseudonym'
import { atomUserInfo, globalHideUsername } from '@/utils/store'
import { configGrafanaUserAtom } from '@/utils/store/config'

import RecentActivity from './recent-activity'
import SharedItems from './shared-items'
import { UserAvatar } from './user-avatar'
import { UserBanHistory } from './user-ban-history'
import { UserImageQuota } from './user-image-quota'
import { UserJobsOverview } from './user-jobs'

export default function UserDetail({ name, ...props }: DetailPageCoreProps & { name: string }) {
  const { t } = useTranslation()
  const { fields, label: fieldLabel } = useUserFields()
  const hideUsername = useAtomValue(globalHideUsername)
  const currentUser = useAtomValue(atomUserInfo)
  const grafanaUser = useAtomValue(configGrafanaUserAtom)
  const isAdminView = useIsAdmin()
  const isCurrentUserProfile = !isAdminView && currentUser?.name === name
  // TODO: 这两个标签页对应的能力尚未实现，先在正式版本中隐藏（管理员/用户视图都隐藏）。
  // 等 SharedItems / RecentActivity 真实可用后，再把该开关改为可配置项（feature flag / config）。
  const hideUnimplementedTabs = true

  // 1. 获取用户信息
  const { data: user } = useQuery({
    queryKey: ['user', name],
    queryFn: () => apiGetUser(name || ''),
    select: (data) => data.data,
    enabled: !!name,
    refetchInterval: USER_BAN_STATUS_REFETCH_INTERVAL,
  })

  // Header 部分保持不变
  const header = (
    <div className="flex flex-col gap-4 sm:flex-row sm:items-center">
      <UserAvatar user={user} className="size-20" size={80} />
      <div className="min-w-0">
        <h1 className="flex flex-wrap items-center gap-2 text-3xl font-bold">
          {hideUsername ? getUserPseudonym(user?.name) : user?.nickname || user?.name}
          {user?.role === Role.Admin && <TipBadge />}
          {user && (
            <UserBanStatusBadge
              banned={user.banned}
              adminUserName={isAdminView ? name : undefined}
              visibleUserName={isAdminView ? undefined : name}
              isCurrentUser={currentUser?.name === name}
            />
          )}
        </h1>
        <p className="text-muted-foreground">
          @{hideUsername ? getUserPseudonym(user?.name) : user?.name}
        </p>
      </div>
    </div>
  )

  const privilegedProfile = isAdminView || currentUser?.name === name
  const info = visibleUserFields(fields)
    .filter((key) => key !== 'nickname' && (privilegedProfile || fields[key]?.showToAll))
    .map((key) => {
      const value = user?.[key]
      const isTime = key === 'createdAt' || key === 'lastLoginAt' || key === 'expiredAt'
      return {
        icon: isTime ? Calendar : key === 'group' ? Users : User,
        title: fieldLabel(key),
        value:
          isTime && value && Number.isFinite(Date.parse(value)) ? (
            <TimeDistance date={value} />
          ) : (
            value || t('userDetail.info.notSet')
          ),
      }
    })

  // Tab configuration
  const tabs = [
    {
      key: 'gpu',
      icon: GpuIcon,
      label: t('userDetail.tabs.gpuMonitoring'),
      children: <GrafanaIframe baseSrc={`${grafanaUser.nvidia}?var-user=${user?.name}`} />,
    },
    {
      key: 'activity',
      icon: Activity,
      label: t('userDetail.tabs.userActivity'), // 或 "Resource Statistics"
      // 核心修改点：直接使用 StatisticsDashboard
      children: (
        <StatisticsDashboard
          scope="user"
          targetID={user?.id}
          // 只有当 user.id 存在时才发起请求，避免空 ID 请求
          enabled={!!user?.id}
        />
      ),
      scrollable: true,
    },
    {
      key: 'jobs',
      icon: List,
      label: t('userDetail.tabs.userJobs'),
      children: <UserJobsOverview username={name} />,
      scrollable: true,
    },
    ...(isAdminView
      ? [
          {
            key: 'image-quota',
            icon: HardDrive,
            label: t('userDetail.imageQuota.title'),
            children: <UserImageQuota key={name} username={name} hideUsername={hideUsername} />,
            scrollable: true,
          },
        ]
      : []),
    ...(isCurrentUserProfile
      ? [
          {
            key: 'tensorboard',
            icon: ChartLineIcon,
            label: t('userDetail.tabs.tensorboard'),
            children: <TensorboardPanelList />,
            scrollable: true,
          },
        ]
      : []),
    {
      key: 'ban-history',
      icon: ShieldBanIcon,
      label: t('userBan.history.tab'),
      children: <UserBanHistory username={name} showOperator={isAdminView} />,
      scrollable: true,
    },
    ...(!hideUnimplementedTabs
      ? ([
          {
            key: 'shared',
            icon: Database,
            label: t('userDetail.tabs.sharedResources'),
            children: <SharedItems />,
            scrollable: true,
          },
          {
            key: 'recent',
            icon: Calendar,
            label: t('userDetail.tabs.recentActivity'),
            children: <RecentActivity />,
            scrollable: true,
          },
        ] as const)
      : []),
  ]

  return <DetailPage {...props} header={header} info={info} tabs={tabs} />
}
