// Copyright 2026 The Crater Project Team, RAIDS-Lab
export const approvalOrderTableKeys = {
  admin: 'admin_approvalorder_management',
  portal: 'portal_approvalorder_management',
}

export const approvalOrderListDefaults = { sorting: [{ id: 'createdAt', desc: true }] }

export function migrateApprovalOrderSorting(role: keyof typeof approvalOrderTableKeys) {
  const tableKey = approvalOrderTableKeys[role]
  const sortingKey = `${tableKey}-sorting`
  const migrationKey = `${sortingKey}-v2`
  try {
    const storage = window.localStorage
    if (storage.getItem(migrationKey)) return

    const saved = JSON.parse(storage.getItem(sortingKey) ?? 'null')
    const oldPortalDefault =
      role === 'portal' &&
      Array.isArray(saved) &&
      saved.length === 2 &&
      saved[0]?.id === 'status' &&
      saved[0].desc === false &&
      saved[1]?.id === 'createdAt' &&
      saved[1].desc === true
    if (saved === null || (Array.isArray(saved) && saved.length === 0) || oldPortalDefault) {
      storage.removeItem(`${tableKey}-page-index`)
      storage.removeItem(sortingKey)
    }
    storage.setItem(migrationKey, '1')
  } catch {
    // The table can still load when browser storage is unavailable.
  }
}
