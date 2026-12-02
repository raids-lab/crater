// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { useQuery } from '@tanstack/react-query'
import type { ComponentProps } from 'react'

import SelectBox from '@/components/custom/select-box'
import { ListQueryField } from '@/components/form/list-query-field'

import { apiAdminUserListAll } from '@/services/api/admin/user'

export function AdminUserSelect(props: Omit<ComponentProps<typeof SelectBox>, 'options'>) {
  const users = useQuery({
    queryKey: ['admin', 'userlist'],
    queryFn: ({ signal }) => apiAdminUserListAll(signal),
    select: (res) =>
      res.data.map((user) => ({
        value: String(user.id),
        label: user.attributes.nickname || user.name,
        labelNote: user.name,
      })),
  })
  return (
    <ListQueryField query={users}>
      {users.isSuccess && <SelectBox {...props} options={users.data} />}
    </ListQueryField>
  )
}
