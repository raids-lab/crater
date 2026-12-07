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
import { linkOptions } from '@tanstack/react-router'
import { useAtomValue } from 'jotai'

import { UserAvatar } from '@/components/user/user-avatar'

import { IUserInfo } from '@/services/api/vcjob'

import useIsAdmin from '@/hooks/use-admin'

import { getUserPseudonym } from '@/utils/pseudonym'
import { globalHideUsername } from '@/utils/store'

import { cn } from '@/lib/utils'

import TooltipLink from './tooltip-link'

const adminUserLinkOptions = linkOptions({
  to: '/admin/users/$name',
  params: { name: '' },
  search: { tab: '' },
})

const portalUserLinkOptions = linkOptions({
  to: '/portal/users/$name',
  params: { name: '' },
  search: { tab: '' },
})

const UserLabel = ({
  info,
  className,
  detailed = false,
}: {
  info: IUserInfo
  className?: string
  detailed?: boolean
}) => {
  const hideUsername = useAtomValue(globalHideUsername)
  const isAdminMode = useIsAdmin()

  const username = hideUsername ? getUserPseudonym(info.username) : info.username
  const displayName = hideUsername ? username : info.nickname || username
  const name = (
    <span
      className={cn('truncate text-sm', detailed ? 'block font-medium' : 'font-normal', className)}
    >
      {displayName}
    </span>
  )

  return (
    <TooltipLink
      {...(isAdminMode ? adminUserLinkOptions : portalUserLinkOptions)}
      params={{ name: info.username }}
      className={detailed ? 'inline-flex max-w-full min-w-0 items-center gap-2.5' : undefined}
      name={
        detailed ? (
          <>
            <span aria-hidden="true" className="shrink-0">
              <UserAvatar user={{ name: username }} />
            </span>
            <span className="min-w-0 leading-tight">
              {name}
              {username !== displayName && (
                <span className="text-muted-foreground block truncate text-xs">@{username}</span>
              )}
            </span>
          </>
        ) : (
          name
        )
      }
      tooltip={
        <p>
          查看{displayName}
          <span className="mx-0.5 font-mono">(@{username})</span>
          信息
        </p>
      }
    />
  )
}

export default UserLabel
