// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { useIntersectionObserver } from 'usehooks-ts'

import { Button } from '@/components/ui/button'

import { MetricMeter } from '@/components/ui-custom/metric-meter'

import { type AdminProjectQuota, apiAdminGetImageQuota } from '@/services/api/imagepack'
import { getApiErrorData } from '@/services/client'
import { adminImageQuotaKey } from '@/services/query/image'

function QuotaUsage({ quota }: { quota: AdminProjectQuota }) {
  const { t, i18n } = useTranslation()
  if (!quota.exists) {
    return <span title={t('userDetail.imageQuota.missing')}>—</span>
  }
  const { usedBytes, quotaBytes } = quota
  if (quotaBytes === -1) return <span>{t('storageManagement.unlimited')}</span>
  if (quotaBytes === 0) return <span>—</span>

  const formatSize = (bytes: number) =>
    `${(bytes / 1024 ** 3).toLocaleString(i18n.language, { maximumFractionDigits: 3 })} GiB`
  const percent = (usedBytes / quotaBytes) * 100
  return (
    <MetricMeter
      className="w-max min-w-32"
      percent={percent}
      primary={`${percent.toFixed(1)} %`}
      secondary={`${formatSize(usedBytes)} / ${formatSize(quotaBytes)}`}
    />
  )
}

export function UserImageQuotaCell({ username }: { username: string }) {
  const { t } = useTranslation()
  const { ref, isIntersecting } = useIntersectionObserver()
  // A page can contain 200 rows. Only visible cells should request Harbor data or show failures.
  const quota = useQuery({
    queryKey: adminImageQuotaKey(username),
    queryFn: ({ signal }) => apiAdminGetImageQuota(username, signal, 'caller'),
    select: (response) => response.data,
    retry: false,
    enabled: isIntersecting,
    staleTime: 60_000,
  })

  return (
    <div
      ref={ref}
      className="text-muted-foreground flex min-h-12 min-w-32 items-center text-xs tabular-nums"
    >
      {quota.isError ? (
        <Button
          variant="link"
          size="sm"
          className="px-0 text-xs"
          title={getApiErrorData(quota.error)?.msg || quota.error.message}
          disabled={quota.isFetching}
          onClick={() => void quota.refetch()}
        >
          {t('userTable.imageQuota.retry')}
        </Button>
      ) : quota.data ? (
        <QuotaUsage quota={quota.data} />
      ) : (
        t('common.loading')
      )}
    </div>
  )
}
