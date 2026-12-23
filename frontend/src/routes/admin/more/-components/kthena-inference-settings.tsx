import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

import { AlertDialog, ConfirmationContent } from '@/components/ui-custom/alert-dialog'

import {
  apiAdminGetKthenaInferenceStatus,
  apiAdminSetKthenaInferenceStatus,
} from '@/services/api/system-config'

import { showErrorToast } from '@/utils/toast'

const statusKey = ['admin', 'system-config', 'kthena-inference'] as const

// Matches service.MaxServingRuntimeMinutes (the maximum whole minutes in a Go time.Duration).
const maxRuntimeMinutes = 153_722_867

export function KthenaInferenceSettings() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const status = useQuery({
    queryKey: statusKey,
    queryFn: async () => (await apiAdminGetKthenaInferenceStatus()).data,
  })
  const [runtimeDraft, setRuntimeDraft] = useState<string>()
  const [runtimeConfirmation, setRuntimeConfirmation] = useState<number>()
  const runtime = runtimeDraft ?? String(status.data?.maxRuntimeMinutes ?? '')
  const minutes = runtime.trim() === '' ? NaN : Number(runtime)
  const runtimeValid = Number.isSafeInteger(minutes) && minutes >= 0 && minutes <= maxRuntimeMinutes
  const runtimeChanged = runtimeValid && minutes !== status.data?.maxRuntimeMinutes
  const update = useMutation({
    mutationFn: apiAdminSetKthenaInferenceStatus,
    onSuccess: async (_, policy) => {
      if (policy.maxRuntimeMinutes != null) {
        setRuntimeDraft(undefined)
        setRuntimeConfirmation(undefined)
      }
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: statusKey }),
        queryClient.invalidateQueries({ queryKey: ['system-config', 'kthena-inference'] }),
      ])
      toast.success(
        t(
          policy.maxRuntimeMinutes != null
            ? 'systemConfig.kthenaInference.runtimeSaved'
            : policy.enabled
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
              <Button
                variant="outline"
                size="sm"
                onClick={() => {
                  update.reset()
                  void status.refetch()
                }}
              >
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
            onCheckedChange={(enabled) => update.mutate({ enabled })}
            disabled={status.isPending || status.isError || update.isPending}
          />
        </div>
        {status.data && (
          <form
            className="space-y-3 rounded-lg border p-4"
            onSubmit={(event) => {
              event.preventDefault()
              if (runtimeChanged && !update.isPending && !status.isError)
                setRuntimeConfirmation(minutes)
            }}
          >
            <Label htmlFor="deployment-runtime-limit">
              {t('systemConfig.kthenaInference.runtimeLimit')}
            </Label>
            <p id="runtime-limit-help" className="text-muted-foreground text-sm">
              {t('systemConfig.kthenaInference.runtimeHelp')}
            </p>
            <div className="flex flex-wrap gap-2">
              <Input
                id="deployment-runtime-limit"
                aria-describedby={
                  runtimeValid ? 'runtime-limit-help' : 'runtime-limit-help runtime-limit-error'
                }
                aria-invalid={!runtimeValid}
                max={maxRuntimeMinutes}
                type="number"
                min={0}
                step={1}
                required
                className="w-40"
                value={runtime}
                onChange={(event) => setRuntimeDraft(event.target.value)}
                disabled={update.isPending || status.isError}
              />
              <Button
                type="submit"
                variant="outline"
                disabled={update.isPending || status.isError || !runtimeChanged}
              >
                {t('common.saveChanges')}
              </Button>
            </div>
            {!runtimeValid && (
              <p id="runtime-limit-error" className="text-destructive text-sm" role="alert">
                {t('systemConfig.kthenaInference.runtimeInvalid', { max: maxRuntimeMinutes })}
              </p>
            )}
          </form>
        )}
      </CardContent>
      <AlertDialog
        open={runtimeConfirmation !== undefined && !status.isError}
        onOpenChange={(open) => {
          if (!open && !update.isPending) setRuntimeConfirmation(undefined)
        }}
      >
        <ConfirmationContent
          title={t('systemConfig.kthenaInference.runtimeConfirmTitle')}
          description={
            runtimeConfirmation === 0
              ? t('systemConfig.kthenaInference.runtimeConfirmManual')
              : t('systemConfig.kthenaInference.runtimeConfirmDescription', {
                  minutes: runtimeConfirmation,
                })
          }
          cancel={t('common.cancel')}
          confirm={t(update.isPending ? 'common.loading' : 'common.confirm')}
          pending={update.isPending}
          onConfirm={(event) => {
            event.preventDefault()
            if (runtimeConfirmation !== undefined && !status.isError)
              update.mutate({ maxRuntimeMinutes: runtimeConfirmation })
          }}
        />
      </AlertDialog>
    </>
  )
}
