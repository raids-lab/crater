import { apiV1Delete, apiV1Get, apiV1Post, apiV1Put } from '@/services/client'
import { IResponse } from '@/services/types'

export interface INotice {
  id: number
  title: string
  content: string
  active: boolean
  createdAt: string
  updatedAt: string
}

export interface IUpsertNoticeReq {
  title: string
  content: string
}

export const apiGetActiveNotices = () => apiV1Get<IResponse<INotice[]>>('notices')

export const apiAdminListNotices = () => apiV1Get<IResponse<INotice[]>>('admin/notices')

export const apiAdminCreateNotice = (data: IUpsertNoticeReq) =>
  apiV1Post<IResponse<INotice>>('admin/notices', data)

export const apiAdminUpdateNotice = (id: number, data: IUpsertNoticeReq) =>
  apiV1Put<IResponse<INotice>>(`admin/notices/${id}`, data)

export const apiAdminWithdrawNotice = (id: number) =>
  apiV1Delete<IResponse<INotice>>(`admin/notices/${id}`)
