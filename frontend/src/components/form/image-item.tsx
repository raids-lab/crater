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
import { Badge } from '@/components/ui/badge'
import { HoverCard, HoverCardContent, HoverCardTrigger } from '@/components/ui/hover-card'

import { ImageInfoResponse } from '@/services/api/imagepack'

import { shortenImageName } from '@/utils/formatter'

import { cn } from '@/lib/utils'

import { TimeDistance } from '../custom/time-distance'
import { ComboboxItem } from './combobox'

export default function ImageItem({ item }: { item: ComboboxItem<ImageInfoResponse> }) {
  const description = item.detail?.description || '未命名镜像'
  const imageLink = item.detail?.imageLink ?? item.value
  const isPublic = item.detail?.isPublic

  const visibilityBadge = (
    <Badge
      variant={isPublic ? 'default' : 'secondary'}
      className={cn('shrink-0 text-xs', {
        'bg-primary/15 text-primary hover:bg-primary/20': isPublic,
        'bg-purple-500/15 text-purple-600 hover:bg-purple-500/20 dark:text-purple-400': !isPublic,
      })}
    >
      {isPublic ? '公共' : '私有'}
    </Badge>
  )

  const archBadges =
    item.detail?.archs && item.detail.archs.length > 0 ? (
      <div className="flex shrink-0 flex-wrap gap-1">
        {item.detail.archs.map((arch) => {
          const archName = arch.includes('/') ? arch.split('/').slice(1).join('/') : arch
          const isArm = archName.toLowerCase().includes('arm')
          return (
            <span
              key={arch}
              className={cn(
                'inline-flex items-center gap-1 rounded border px-1.5 py-0 font-mono text-xs',
                {
                  'border-orange-600 bg-orange-50 text-orange-600 dark:border-orange-500 dark:bg-orange-950 dark:text-orange-400':
                    isArm,
                  'border-sky-600 bg-blue-50 text-sky-600 dark:border-sky-500 dark:bg-blue-950 dark:text-sky-400':
                    !isArm,
                }
              )}
            >
              <span
                className={cn('size-1 rounded-full', {
                  'bg-orange-600 dark:bg-orange-400': isArm,
                  'bg-sky-600 dark:bg-sky-400': !isArm,
                })}
              />
              {archName}
            </span>
          )
        })}
      </div>
    ) : null

  return (
    <HoverCard openDelay={200} closeDelay={50}>
      <HoverCardTrigger asChild>
        <div className="w-full min-w-0">
          {/* 标题行：描述 + 公共/私有标签 */}
          <div className="flex w-full min-w-0 flex-row items-center justify-between gap-2">
            {visibilityBadge}
            <h4 className="text-foreground min-w-0 flex-1 truncate font-medium">{description}</h4>
            {/* 副标题行：上传者 + 时间 */}
            <div className="text-muted-foreground flex shrink-0 items-center gap-1 text-xs">
              <span className="font-medium">{item.detail?.userInfo.nickname}</span>
              <span>•</span>
              <TimeDistance date={item.detail?.createdAt} className="text-xs" />
            </div>
          </div>

          {/* 镜像地址 + 架构 */}
          <div className="flex min-w-0 items-center gap-2">
            <code className="text-muted-foreground min-w-0 flex-1 truncate rounded px-2 py-1 font-mono text-xs">
              {shortenImageName(imageLink)}
            </code>
            {archBadges}
          </div>
        </div>
      </HoverCardTrigger>
      <HoverCardContent
        side="right"
        align="start"
        sideOffset={8}
        className="w-96 max-w-[calc(100vw-2rem)] space-y-2.5"
        onClick={(event) => event.stopPropagation()}
      >
        <div className="flex items-start gap-2">
          {visibilityBadge}
          <h4 className="text-primary min-w-0 flex-1 text-sm font-semibold break-all">
            {description}
          </h4>
        </div>
        <code className="bg-muted text-foreground block rounded px-2 py-1.5 font-mono text-xs break-all">
          {imageLink}
        </code>
        <div className="text-muted-foreground flex flex-wrap items-center justify-between gap-2 text-xs">
          <div className="flex items-center gap-1">
            {item.detail?.userInfo.nickname && (
              <span className="font-medium">{item.detail.userInfo.nickname}</span>
            )}
            {item.detail?.userInfo.nickname && item.detail?.createdAt && <span>•</span>}
            <TimeDistance date={item.detail?.createdAt} className="text-xs" />
          </div>
          {archBadges}
        </div>
        {item.tags && item.tags.length > 0 && (
          <div className="flex flex-wrap gap-1">
            {item.tags.map((tag) => (
              <Badge key={tag} variant="outline" className="text-xs">
                {tag}
              </Badge>
            ))}
          </div>
        )}
      </HoverCardContent>
    </HoverCard>
  )
}
