import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

import {
  apiAdminGetKthenaInferenceStatus,
  apiAdminSetKthenaInferenceStatus,
} from '@/services/api/system-config'

import { showErrorToast } from '@/utils/toast'

const statusKey = ['admin', 'system-config', 'kthena-inference'] as const

export function KthenaInferenceSettings() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const status = useQuery({
    queryKey: statusKey,
    queryFn: async () => (await apiAdminGetKthenaInferenceStatus()).data,
  })
  const update = useMutation({
    mutationFn: apiAdminSetKthenaInferenceStatus,
    onSuccess: async (_, enabled) => {
      queryClient.setQueryData(statusKey, { enabled })
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: statusKey }),
        queryClient.invalidateQueries({ queryKey: ['system-config', 'kthena-inference'] }),
      ])
      toast.success(
        t(
          enabled
            ? 'systemConfig.kthenaInference.enabledSuccess'
            : 'systemConfig.kthenaInference.disabledSuccess'
        )
      )
    },
    onError: showErrorToast,
  })
  return (
    <>
      <CardHeader>
        <CardTitle>{t('systemConfig.kthenaInference.title')}</CardTitle>
        <CardDescription>{t('systemConfig.kthenaInference.description')}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4" aria-busy={status.isPending || update.isPending}>
        {status.isError && (
          <Alert variant="destructive">
            <AlertDescription className="flex flex-wrap items-center gap-2">
              {t('common.error')}
              <Button variant="outline" size="sm" onClick={() => void status.refetch()}>
                {t('common.refresh')}
              </Button>
            </AlertDescription>
          </Alert>
        )}
        {update.isError && (
          <Alert variant="destructive">
            <AlertDescription className="wrap-anywhere">
              {update.error instanceof Error ? update.error.message : t('common.error')}
              <Button variant="outline" size="sm" onClick={() => update.mutate(update.variables)}>
                {t('common.refresh')}
              </Button>
            </AlertDescription>
          </Alert>
        )}
        <div className="flex items-center justify-between gap-3 rounded-lg border p-4 shadow-sm">
          <div className="space-y-0.5">
            <Label htmlFor="allow-model-deployment" className="text-base">
              {t('systemConfig.kthenaInference.switchLabel')}
            </Label>
            <p id="model-deployment-switch-help" className="text-muted-foreground text-sm">
              {t('systemConfig.kthenaInference.switchDescription')}
            </p>
          </div>
          <Switch
            id="allow-model-deployment"
            aria-describedby="model-deployment-switch-help"
            checked={status.data?.enabled ?? false}
            onCheckedChange={(enabled) => update.mutate(enabled)}
            disabled={status.isPending || status.isError || update.isPending}
          />
        </div>
      </CardContent>
    </>
  )
}
