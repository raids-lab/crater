/**
 * Copyright 2026 The Crater Project Team, RAIDS-Lab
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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { HTTPError } from 'ky'
import { CircleHelp, HardDrive, RefreshCw } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Progress } from '@/components/ui/progress'

import SimpleTooltip from '@/components/label/simple-tooltip'
import { StatisticsQueryStatus } from '@/components/metrics/statistics-query-status'

import { apiAdminGetImageQuota, apiAdminSetImageQuota } from '@/services/api/imagepack'
import { adminImageQuotaKey } from '@/services/query/image'

import { getUserPseudonym } from '@/utils/pseudonym'
import { showErrorToast } from '@/utils/toast'

import { cn } from '@/lib/utils'

const GiB = 1024 ** 3

export function UserImageQuota({
  username,
  hideUsername,
  dialog,
}: {
  username: string
  hideUsername: boolean
  dialog?: { checkTarget: () => void; onClose: () => void }
}) {
  const { t, i18n } = useTranslation()
  const client = useQueryClient()
  const [input, setInput] = useState('')
  const [change, setChange] = useState<{ current: string; size: number } | null>(null)
  const quota = useQuery({
    queryKey: adminImageQuotaKey(username),
    queryFn: ({ signal }) => apiAdminGetImageQuota(username, signal),
    select: (response) => response.data,
    retry: false,
  })
  const update = useMutation({
    mutationFn: (size: number) => {
      dialog?.checkTarget()
      return apiAdminSetImageQuota(username, size)
    },
    onSuccess: () => {
      toast.success(t('userDetail.imageQuota.saved'))
      setInput('')
      dialog?.onClose()
    },
    onError: (error) => {
      // apiRequest already handles HTTP responses, but rethrows transport errors silently.
      if (!(error instanceof HTTPError)) showErrorToast(error)
    },
    onSettled: async () => {
      setChange(null)
      await Promise.all([
        client.invalidateQueries({ queryKey: adminImageQuotaKey(username) }),
        client.invalidateQueries({ queryKey: ['imagepack', 'quota'] }),
      ])
    },
  })

  const { data } = quota
  if (!data) return <StatisticsQueryStatus query={quota} />

  const project = hideUsername ? getUserPseudonym(username) : data.project
  const used = data.usedBytes / GiB
  const limit = data.quotaBytes / GiB
  const formattedLimit =
    data.quotaBytes === -1
      ? t('storageManagement.unlimited')
      : `${limit.toLocaleString(i18n.language)} GiB`
  const newSize = Number(input) * GiB
  const minimum = Math.max(1, Math.ceil(used))
  const invalid =
    !/^\d+$/.test(input) ||
    !Number.isSafeInteger(newSize) ||
    newSize < data.usedBytes ||
    newSize <= 0
  const disabled =
    invalid || newSize === data.quotaBytes || quota.isFetching || quota.isError || update.isPending

  return (
    <Card
      className={dialog ? 'gap-4 border-0 py-0 shadow-none' : 'mx-auto my-4 max-w-2xl shadow-sm'}
    >
      <CardHeader
        className={cn('flex flex-row items-center justify-between gap-3', dialog && 'px-0')}
      >
        <div className="min-w-0 space-y-1">
          {!dialog && (
            <CardTitle className="flex items-center gap-2 text-base">
              <HardDrive className="size-4" /> {t('userDetail.imageQuota.title')}
            </CardTitle>
          )}
          <p className="text-muted-foreground text-sm break-all">{project}</p>
        </div>
        <Button
          variant="outline"
          size="sm"
          disabled={quota.isFetching || update.isPending}
          onClick={() => void quota.refetch()}
        >
          <RefreshCw /> {t('common.refresh')}
        </Button>
      </CardHeader>
      <CardContent className={cn('space-y-5', dialog && 'px-0')}>
        <StatisticsQueryStatus query={quota} />
        {!data.exists ? (
          <p className="text-muted-foreground text-sm">{t('userDetail.imageQuota.missing')}</p>
        ) : (
          <>
            <div className="space-y-3">
              <dl className="flex flex-wrap justify-between gap-3 text-sm">
                <div>
                  <dt className="text-muted-foreground">{t('userDetail.imageQuota.used')}</dt>
                  <dd className="text-xl font-semibold tabular-nums">
                    {used.toLocaleString(i18n.language, { maximumFractionDigits: 3 })} GiB
                  </dd>
                </div>
                <div className="text-right">
                  <dt className="text-muted-foreground">{t('userDetail.imageQuota.limit')}</dt>
                  <dd className="text-xl font-semibold tabular-nums">{formattedLimit}</dd>
                </div>
              </dl>
              {limit > 0 && (
                <Progress
                  aria-label={t('userDetail.imageQuota.used')}
                  value={Math.min(100, (used / limit) * 100)}
                />
              )}
            </div>
            <form
              className="space-y-2 border-t pt-5"
              onSubmit={(event) => {
                event.preventDefault()
                if (!disabled) setChange({ current: formattedLimit, size: newSize })
              }}
            >
              <div className="flex items-center gap-1">
                <Label htmlFor="image-quota">{t('userDetail.imageQuota.newLimit')}</Label>
                <SimpleTooltip
                  ariaLabel={t('userDetail.imageQuota.newLimit')}
                  tooltip={t('userDetail.imageQuota.help')}
                >
                  <CircleHelp className="text-muted-foreground size-4" />
                </SimpleTooltip>
              </div>
              <div className="flex flex-wrap items-center gap-3">
                <Input
                  id="image-quota"
                  className="min-w-32 flex-1"
                  inputMode="numeric"
                  value={input}
                  disabled={update.isPending}
                  onChange={(event) => setInput(event.target.value)}
                  aria-invalid={!!input && invalid}
                  aria-describedby="image-quota-help"
                />
                <Button type="submit" disabled={disabled}>
                  {t('userDetail.imageQuota.adjust')}
                </Button>
              </div>
              <p
                id="image-quota-help"
                className={
                  input && invalid ? 'text-destructive text-sm' : 'text-muted-foreground text-sm'
                }
              >
                {t('userDetail.imageQuota.minimum', { minimum })}
              </p>
            </form>
            {change && (
              <Dialog
                open
                onOpenChange={(open) => {
                  if (!open && !update.isPending) setChange(null)
                }}
              >
                <DialogContent>
                  <DialogHeader>
                    <DialogTitle>{t('userDetail.imageQuota.adjust')}</DialogTitle>
                    <DialogDescription className="break-words">
                      {t('userDetail.imageQuota.confirm', {
                        project,
                        current: change.current,
                        next: change.size / GiB,
                      })}
                    </DialogDescription>
                  </DialogHeader>
                  <DialogFooter>
                    <Button
                      variant="outline"
                      disabled={update.isPending}
                      onClick={() => setChange(null)}
                    >
                      {t('common.cancel')}
                    </Button>
                    <Button disabled={disabled} onClick={() => update.mutate(change.size)}>
                      {update.isPending ? t('common.saving') : t('common.confirm')}
                    </Button>
                  </DialogFooter>
                </DialogContent>
              </Dialog>
            )}
          </>
        )}
      </CardContent>
    </Card>
  )
}
