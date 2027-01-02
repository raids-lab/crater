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
  type AuthSession,
  getAuthSession,
  getLegacyRefreshToken,
  replaceAuthSession,
  requireAuthSession,
  rotateAuthSession,
} from '@/services/auth-session'
import { apiClient, apiRequest } from '@/services/client'

import { OK } from '../error_code'
import { IResponse } from '../types'
import { IUserAttributes } from './admin/user'

/**
 * Signup
 */
export interface ISignup {
  userName: string
  password: string
}

/**
 * Login
 */
export interface ILogin {
  ticket?: string
  state?: string
  auth: string
  token?: string
  username?: string
  password?: string
}

// const (
// 	RoleGuest Role = iota
// 	RoleUser
// 	RoleAdmin
// )
export enum Role {
  Guest = 1,
  User,
  Admin,
}

export enum AccessMode {
  NotAllowed = 1,
  ReadOnly,
  ReadWrite,
}

export interface IUserContext {
  queue: string
  roleQueue: Role
  rolePlatform: Role
  accessQueue: AccessMode
  accessPublic: AccessMode
  space: string
}

export interface IAuthResponse {
  accessToken: string
  refreshToken: string
  user: IUserAttributes
  context: IUserContext
}

// 定义认证模式枚举
export enum AuthMode {
  LDAP = 'ldap',
  NORMAL = 'normal',
}

export interface IAuthModeResponse {
  sso?: { alias?: string; loginURL: string; serviceURL: string }
  enableLdap: boolean
  ldapAlias?: string
  ldapHelp?: string
  enableNormalLogin: boolean
  enableNormalRegister: boolean
}

export type ICheckResponse = {
  user: IUserAttributes
  context: IUserContext
  version: IBackendVersionInfo
}

export type IBackendVersionInfo = {
  appVersion: string
  commitSHA: string
  buildType: string
  buildTime: string
}

export const apiSignup = async (user: ISignup) => {
  const response = await apiRequest(
    () => apiClient.post('auth/signup', { json: user }).json<IResponse<IAuthResponse>>(),
    undefined,
    'caller'
  )
  return response.data
}

export const apiGetAuthMode = () =>
  apiRequest(
    () => apiClient.get('auth/mode').json<IResponse<IAuthModeResponse>>(),
    undefined,
    'caller'
  )

export const apiLogin = (user: ILogin) =>
  apiRequest(
    () => apiClient.post('auth/login', { json: user }).json<IResponse<IAuthResponse>>(),
    undefined,
    'caller'
  )

export const apiCheckToken = () =>
  apiRequest(
    () => apiClient.get('auth/check').json<IResponse<ICheckResponse | undefined>>(),
    undefined,
    'caller'
  )

// The legacy client wrote its tokens separately. Exchange only its refresh
// credential before mounting any authenticated UI or publishing a new owner.
let legacyRestore: { owner: AuthSession; pending: Promise<void> } | undefined

export async function restoreAuthSession() {
  const owner = getAuthSession()
  const original = getLegacyRefreshToken()
  if (original) {
    if (legacyRestore?.owner !== owner) {
      const pending = apiRequest(
        () =>
          apiClient
            .post('auth/refresh', { json: { refreshToken: original } })
            .json<IResponse<Pick<IAuthResponse, 'accessToken' | 'refreshToken'>>>(),
        undefined,
        'caller'
      ).then(({ data }) => {
        if (!data?.accessToken || !data.refreshToken) throw new Error('Incomplete session response')
        return rotateAuthSession(owner, original, data.accessToken, data.refreshToken)
      })
      legacyRestore = { owner, pending }
    }
    try {
      await legacyRestore.pending
    } finally {
      if (legacyRestore?.owner === owner) legacyRestore = undefined
    }
    requireAuthSession(owner)
  }
  return apiCheckToken()
}

let latestQueueSwitch = 0

export const apiQueueSwitch = async (
  queue: string,
  applyContext: (context: IUserContext) => void | Promise<void>
): Promise<void> => {
  const session = getAuthSession()
  const sequence = ++latestQueueSwitch
  const isCurrent = () => getAuthSession() === session && sequence === latestQueueSwitch

  let response: IResponse<IAuthResponse>
  try {
    response = await apiRequest(
      () => apiClient.post('v1/auth/switch', { json: { queue } }).json<IResponse<IAuthResponse>>(),
      undefined,
      'caller'
    )
  } catch (error) {
    if (!isCurrent()) return
    throw error
  }
  if (!isCurrent()) return
  if (response.code !== OK) throw new Error(response.msg)

  const { accessToken, refreshToken, context } = response.data
  // A newer switch can start while this tab waits for another writer's transaction.
  if (await replaceAuthSession(accessToken, refreshToken, session, isCurrent)) {
    await applyContext(context)
  }
}
