import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { UploadCloudIcon } from 'lucide-react'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

import {
  type ILargeFileUploadLimits,
  apiAdminGetLargeFileUploadLimits,
  apiAdminUpdateLargeFileUploadLimits,
} from '@/services/api/system-config'

const queryKey = ['admin', 'system-config', 'large-file-upload-limits'] as const

const fields = ['maxPendingPerUser', 'maxActiveTotal'] as const

export function LargeFileUploadSettings() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const id = useId()
  const [edits, setEdits] = useState<Partial<Record<keyof ILargeFileUploadLimits, string>>>({})
  const [confirmation, setConfirmation] = useState<ILargeFileUploadLimits>()
  const limits = useQuery({
    queryKey,
    queryFn: () => apiAdminGetLargeFileUploadLimits().then(({ data }) => data),
  })
  const save = useMutation({
    mutationFn: apiAdminUpdateLargeFileUploadLimits,
    onSuccess: ({ data }) => {
      queryClient.setQueryData(queryKey, data)
      setConfirmation(undefined)
      setEdits({})
      toast.success(t('systemConfig.largeFileUpload.saveSuccess'))
    },
  })
  const valueFor = (field: keyof ILargeFileUploadLimits) =>
    edits[field] ?? String(limits.data?.[field] ?? '')
  const values = {
    maxPendingPerUser: Number(valueFor('maxPendingPerUser')),
    maxActiveTotal: Number(valueFor('maxActiveTotal')),
  }
  const valid = fields.every((field) => Number.isSafeInteger(values[field]) && values[field] > 0)
  const changed = fields.some((field) => values[field] !== limits.data?.[field])

  return (
    <Card>
      <CardHeader>
        <div className="flex items-center gap-2">
          <UploadCloudIcon className="text-primary size-5" />
          <CardTitle>{t('systemConfig.largeFileUpload.title')}</CardTitle>
        </div>
        <CardDescription>{t('systemConfig.largeFileUpload.description')}</CardDescription>
      </CardHeader>
      <CardContent>
        {limits.isError ? (
          <div role="alert" className="flex items-center gap-3 text-sm">
            <span className="text-destructive">{t('systemConfig.largeFileUpload.loadError')}</span>
            <Button type="button" variant="outline" size="sm" onClick={() => void limits.refetch()}>
              {t('systemConfig.largeFileUpload.retry')}
            </Button>
          </div>
        ) : (
          <form
            className="space-y-4"
            onSubmit={(event) => {
              event.preventDefault()
              if (limits.data && valid && changed) setConfirmation(values)
            }}
          >
            <div className="grid gap-4 sm:grid-cols-2">
              {fields.map((field) => (
                <div className="grid gap-2" key={field}>
                  <Label htmlFor={`${id}-${field}`}>
                    {t(`systemConfig.largeFileUpload.${field}`)}
                  </Label>
                  <Input
                    id={`${id}-${field}`}
                    type="number"
                    min={1}
                    step={1}
                    value={valueFor(field)}
                    disabled={!limits.data || save.isPending}
                    aria-describedby={`${id}-${field}-help`}
                    onChange={(event) => setEdits({ ...edits, [field]: event.currentTarget.value })}
                  />
                  <p id={`${id}-${field}-help`} className="text-muted-foreground text-sm">
                    {t(`systemConfig.largeFileUpload.${field}Help`)}
                  </p>
                </div>
              ))}
            </div>
            <Button
              type="submit"
              size="sm"
              disabled={!limits.data || !valid || !changed || save.isPending}
            >
              {t('common.save')}
            </Button>
          </form>
        )}
      </CardContent>

      <AlertDialog
        open={!!confirmation}
        onOpenChange={(open) => !open && !save.isPending && setConfirmation(undefined)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('systemConfig.largeFileUpload.confirmTitle')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('systemConfig.largeFileUpload.confirmDescription', { ...confirmation })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={save.isPending}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              disabled={!confirmation || save.isPending}
              onClick={(event) => {
                event.preventDefault()
                if (confirmation) save.mutate(confirmation)
              }}
            >
              {t(save.isPending ? 'common.loading' : 'common.confirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  )
}
