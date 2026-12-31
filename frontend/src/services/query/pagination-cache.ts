import type { QueryClient, QueryKey } from '@tanstack/react-query'

function invalidateLists(queryClient: QueryClient, ...keys: QueryKey[]) {
  return Promise.all(keys.map((queryKey) => queryClient.invalidateQueries({ queryKey })))
}

export const adminAccountListKey = ['remote-list', 'admin-accounts'] as const

export function invalidateAdminAccountLists(queryClient: QueryClient) {
  return invalidateLists(queryClient, adminAccountListKey, ['admin', 'accounts'])
}

export function invalidateAccountMemberBilling(queryClient: QueryClient, accountId: number) {
  void invalidateLists(queryClient, ['admin', 'users'], ['context', 'billing-summary'])
  return queryClient.invalidateQueries({ queryKey: ['account', accountId, 'billing-members'] })
}

export function invalidateAccountBilling(queryClient: QueryClient, accountId: number) {
  return Promise.all([
    invalidateAccountMemberBilling(queryClient, accountId),
    queryClient.invalidateQueries({ queryKey: ['account', accountId, 'billing-config'] }),
  ])
}

export function invalidateResourceBillingPrices(queryClient: QueryClient) {
  return invalidateLists(
    queryClient,
    ['admin', 'resources', 'billing-prices'],
    ['resources', 'billing-price-preview']
  )
}

export function invalidateResourceLists(queryClient: QueryClient) {
  return Promise.all([
    invalidateLists(
      queryClient,
      ['resource', 'list'],
      ['resource', 'networks'],
      ['resource', 'vgpu'],
      ['resources', 'list'],
      ['resources', 'networks'],
      ['resources', 'vgpu'],
      ['gpu']
    ),
    invalidateResourceBillingPrices(queryClient),
  ])
}

export function invalidateSystemBilling(queryClient: QueryClient) {
  return Promise.all([
    invalidateResourceBillingPrices(queryClient),
    invalidateLists(
      queryClient,
      ['admin', 'system-config', 'billing-status'],
      ['system-config', 'billing-status'],
      ['admin', 'users'],
      ['context', 'billing-summary']
    ),
    queryClient.invalidateQueries({
      queryKey: ['account'],
      predicate: ({ queryKey }) =>
        queryKey[2] === 'billing-members' || queryKey[2] === 'billing-config',
    }),
  ])
}

export const harborImagesKey = ['imagepack', 'harbor-images'] as const

export function invalidateImageLists(queryClient: QueryClient) {
  return invalidateLists(
    queryClient,
    ['remote-list', 'imagelink-user'],
    ['remote-list', 'imagelink-admin'],
    ['images'],
    ['allImageTags'],
    harborImagesKey
  )
}

export function invalidateImageBuildLists(queryClient: QueryClient) {
  void queryClient.invalidateQueries({ queryKey: harborImagesKey })
  return invalidateLists(
    queryClient,
    ['remote-list', 'imagepack-user'],
    ['remote-list', 'imagepack-admin'],
    ['imagepack', 'quota']
  )
}

export function invalidateModelDownloadLists(queryClient: QueryClient) {
  void queryClient.invalidateQueries({ queryKey: ['model-downloads-summary'] })
  return queryClient.invalidateQueries({ queryKey: ['remote-list', 'model-downloads'] })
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

export const datasetMountListKey = ['data', 'mount-candidates'] as const

export function invalidateDatasetLists(queryClient: QueryClient, type: string) {
  return invalidateLists(queryClient, ['data', type], datasetMountListKey, [
    'remote-list',
    'admin-datasets',
  ])
}

export const datasetShareKey = (datasetId: number, target: 'user' | 'account') =>
  ['data', 'dataset-share', datasetId, target] as const

export function invalidateDatasetSharing(
  queryClient: QueryClient,
  datasetId: number,
  target: 'user' | 'account'
) {
  const queryKey = datasetShareKey(datasetId, target)
  // Invalidation alone can join an initial read that began before the grant or revoke.
  void queryClient.cancelQueries({ queryKey })
  return queryClient.invalidateQueries({ queryKey })
}
