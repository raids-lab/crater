import type { QueryClient, QueryKey } from '@tanstack/react-query'

function invalidateLists(queryClient: QueryClient, ...keys: QueryKey[]) {
  return Promise.all(keys.map((queryKey) => queryClient.invalidateQueries({ queryKey })))
}

export const adminAccountListKey = ['remote-list', 'admin-accounts'] as const

export function invalidateAdminAccountLists(queryClient: QueryClient) {
  return invalidateLists(queryClient, adminAccountListKey, ['admin', 'accounts'])
}

export function invalidateAccountBilling(queryClient: QueryClient, accountId: number) {
  return invalidateLists(
    queryClient,
    ['account', accountId, 'billing-config'],
    ['account', accountId, 'billing-members']
  )
}

export function invalidateImageLists(queryClient: QueryClient) {
  return invalidateLists(
    queryClient,
    ['remote-list', 'imagelink-user'],
    ['remote-list', 'imagelink-admin'],
    ['images'],
    ['allImageTags']
  )
}

export const imageBuildFinishedCountKey = ['imagepack-finished-count'] as const

export function invalidateImageBuildLists(queryClient: QueryClient) {
  void queryClient.invalidateQueries({ queryKey: imageBuildFinishedCountKey })
  return invalidateLists(
    queryClient,
    ['remote-list', 'imagepack-user'],
    ['remote-list', 'imagepack-admin'],
    ['imagepack', 'quota']
  )
}

export function invalidateModelDownloadLists(queryClient: QueryClient) {
  return invalidateLists(
    queryClient,
    ['remote-list', 'model-downloads'],
    ['model-downloads-summary']
  )
}

export function invalidateApprovalOrderLists(queryClient: QueryClient) {
  // Approval completion only waits for order data. The summary refreshes independently.
  void queryClient.invalidateQueries({ queryKey: ['approval-order-summary'] })
  return invalidateLists(
    queryClient,
    ['remote-list', 'approval-orders-admin'],
    ['remote-list', 'approval-orders-me'],
    ['approvalorders', 'byName']
  )
}

export function invalidateDatasetLists(queryClient: QueryClient, type: string) {
  return invalidateLists(queryClient, ['data', type], ['remote-list', 'admin-datasets'])
}
