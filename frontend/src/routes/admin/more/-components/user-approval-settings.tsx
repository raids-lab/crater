import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Loader2Icon } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

import {
  apiAdminGetUserApprovalConfig,
  apiAdminSetUserApprovalConfig,
} from '@/services/api/system-config'

export function UserApprovalSettings() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const queryKey = ['admin', 'system-config', 'user-approval']
  const config = useQuery({
    queryKey,
    queryFn: () => apiAdminGetUserApprovalConfig().then((res) => res.data),
  })
  const update = useMutation({
    mutationFn: apiAdminSetUserApprovalConfig,
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey })
      toast.success(t('userApproval.saveSuccess'))
    },
  })

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('userApproval.settingsTitle')}</CardTitle>
        <CardDescription>{t('userApproval.settingsDescription')}</CardDescription>
      </CardHeader>
      <CardContent>
        {config.isPending ? (
          <p role="status" className="text-muted-foreground text-sm">
            {t('common.loading')}
          </p>
        ) : config.isError ? (
          <div role="alert" className="flex flex-wrap items-center gap-2 text-sm">
            <span>{t('dataList.loadError')}</span>
            <Button variant="outline" size="sm" onClick={() => void config.refetch()}>
              {t('dataList.retry')}
            </Button>
          </div>
        ) : (
          <div className="flex items-center justify-between gap-4 rounded-lg border p-4">
            <div className="min-w-0 space-y-1">
              <Label htmlFor="user-approval-required">{t('userApproval.switchLabel')}</Label>
              <p className="text-muted-foreground text-sm">{t('userApproval.switchDescription')}</p>
            </div>
            <div className="flex shrink-0 items-center gap-2">
              {update.isPending && <Loader2Icon className="size-4 animate-spin" aria-hidden />}
              <Switch
                id="user-approval-required"
                checked={config.data.enabled}
                disabled={update.isPending}
                onCheckedChange={(enabled) => update.mutate(enabled)}
              />
            </div>
          </div>
        )}
      </CardContent>
    </Card>
  )
}
