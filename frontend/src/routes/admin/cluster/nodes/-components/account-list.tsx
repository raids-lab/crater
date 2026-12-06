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
import type { UseQueryResult } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import type { IAccount } from '@/services/api/account'

interface AccountSelectProps {
  accounts: UseQueryResult<IAccount[]>
  value: string
  onChange: (value: string) => void
}

export default function AccountSelect({ accounts, value, onChange }: AccountSelectProps) {
  const { t } = useTranslation()
  if (accounts.isError) {
    return (
      <div role="alert" className="flex items-center gap-2 text-sm">
        {t('dataList.loadError')}
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={accounts.isFetching}
          onClick={() => void accounts.refetch()}
        >
          {t('dataList.retry')}
        </Button>
      </div>
    )
  }
  if (accounts.isPending || accounts.data.length === 0) {
    return (
      <p role="status" className="text-muted-foreground text-sm">
        {t(accounts.isPending ? 'common.loading' : 'accountSelect.empty')}
      </p>
    )
  }

  return (
    <Select value={value} onValueChange={onChange}>
      <SelectTrigger id="account-select" className="w-full">
        <SelectValue placeholder={t('accountSelect.placeholder')} />
      </SelectTrigger>
      <SelectContent>
        {accounts.data.map((account) => (
          <SelectItem key={account.name} value={account.name}>
            {account.nickname || account.name}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
