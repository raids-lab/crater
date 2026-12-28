import { apiV1Delete, apiV1Get, apiV1Post, apiV1Put } from '@/services/client'
import { IResponse } from '@/services/types'

export type NoticeSeverity = 'normal' | 'important' | 'urgent'
export type NoticeAudience = 'platform' | 'user'
export type NoticeSource = 'admin' | 'system'

export interface INotice {
  id: number
  title: string
  content: string
  category: string
  severity: NoticeSeverity
  audience: NoticeAudience
  source: NoticeSource
  userId?: number | null
  userName: string
  userNickname: string
  relatedType?: string
  relatedId?: string
  templateKey?: string
  templateParams?: Record<string, string> | null
  active: boolean
  read: boolean
  createdBy: string
  createdAt: string
  updatedAt: string
}

export interface INoticeList {
  items: INotice[]
  unreadCount: number
}

export interface ICreateNoticeReq {
  title: string
  content: string
  category?: string
  severity: NoticeSeverity
  audience: NoticeAudience
  userId?: number
}

export interface IUpdateNoticeReq {
  title: string
  content: string
  category?: string
  severity: NoticeSeverity
  updatedAt: string
}

export const NOTICE_TITLE_MAX = 200
export const NOTICE_CONTENT_MAX = 20000
export const NOTICE_CATEGORY_MAX = 64

export const apiGetNotices = () => apiV1Get<IResponse<INoticeList>>('notices')

export const apiMarkNoticeRead = (id: number) => apiV1Put<IResponse<null>>(`notices/${id}/read`)

export const apiMarkAllNoticesRead = () =>
  apiV1Put<IResponse<{ count: number }>>('notices/read-all')

export const apiAdminListNotices = () => apiV1Get<IResponse<INotice[]>>('admin/notices')

export const apiAdminCreateNotice = (data: ICreateNoticeReq) =>
  apiV1Post<IResponse<INotice>>('admin/notices', data)

export const apiAdminUpdateNotice = (id: number, data: IUpdateNoticeReq) =>
  apiV1Put<IResponse<INotice>>(`admin/notices/${id}`, data)

export const apiAdminWithdrawNotice = (id: number) =>
  apiV1Delete<IResponse<INotice>>(`admin/notices/${id}`)
