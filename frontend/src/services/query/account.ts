import { queryOptions } from '@tanstack/react-query'

import { type IAccount, apiAccountGet, apiAdminAccountListAll } from '../api/account'
import type { IResponse } from '../types'

export const queryAdminAccounts = () =>
  queryOptions({
    queryKey: ['admin', 'accounts'],
    queryFn: ({ signal }) => apiAdminAccountListAll(signal),
    select: (response) => response.data,
  })

export const selectNodeOccupationAccounts = (response: IResponse<IAccount[]>) =>
  response.data.filter((account) => account.name !== 'default')

export const queryAccountByID = (id: number) =>
  queryOptions({
    queryKey: ['admin', 'accounts', id],
    queryFn: () => apiAccountGet(id),
    select: (res) => res.data,
    enabled: !!id,
  })
