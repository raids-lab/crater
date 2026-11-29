import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { type FormEvent, useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'

import TooltipButton from '@/components/button/tooltip-button'

import { createLargeFileUploadOrder } from '@/services/api/approvalorder'
import { hashUploadFile } from '@/services/api/resumable-upload'
import { getApiErrorData } from '@/services/client'
import { ERROR_TOO_MANY_REQUESTS } from '@/services/error_code'

import { cn } from '@/lib/utils'

import { FileSelectDialog } from './file-select-dialog'
import { FileSizeComponent } from './file-size'
import { getFolderTitle } from './lazy-file-tree'

export function LargeFileUploadRequestDialog({
  targetDir,
  className,
}: {
  targetDir: string
  className?: string
}) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const [file, setFile] = useState<File>()
  const [reason, setReason] = useState('')
  const [destinationDir, setDestinationDir] = useState(targetDir)
  const [hashProgress, setHashProgress] = useState<number>()
  const id = useId()
  const [root, ...folders] = destinationDir.split('/')
  const destination = [getFolderTitle(t, root), ...folders].join(' / ')

  const submitOrder = useMutation({
    mutationFn: async ({
      file,
      targetDir,
      reason,
    }: {
      file: File
      targetDir: string
      reason: string
    }) => {
      setHashProgress(0)
      const sha256 = await hashUploadFile(file, setHashProgress)
      setHashProgress(undefined)
      return createLargeFileUploadOrder(
        { fileName: file.name, sizeBytes: file.size, targetDir, sha256 },
        reason
      )
    },
    onSettled: () => setHashProgress(undefined),
    onSuccess: ({ data }) => {
      toast.success(t('fileActions.largeUpload.submitted'))
      setOpen(false)
      setFile(undefined)
      setReason('')
      void queryClient.invalidateQueries({ queryKey: ['portal', 'approvalorders'] })
      void queryClient.invalidateQueries({ queryKey: ['admin', 'approvalorders'] })
      void navigate({ to: '/portal/more/orders/$id', params: { id: String(data.id) } })
    },
  })

  function onOpenChange(next: boolean) {
    if (submitOrder.isPending) return
    setOpen(next)
    if (next) {
      setDestinationDir(targetDir)
    } else {
      submitOrder.reset()
      setFile(undefined)
      setReason('')
    }
  }

  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (file && file.size > 0 && reason.trim()) {
      submitOrder.mutate({ file, targetDir: destinationDir, reason: reason.trim() })
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogTrigger asChild>
        <TooltipButton
          variant="outline"
          size="sm"
          className={cn('h-8 px-2.5', className)}
          tooltipContent={t('fileActions.largeUpload.requestTooltip')}
        >
          {t('fileActions.largeUpload.trigger')}
        </TooltipButton>
      </DialogTrigger>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{t('fileActions.largeUpload.title')}</DialogTitle>
          <DialogDescription>{t('fileActions.largeUpload.description')}</DialogDescription>
        </DialogHeader>
        <form className="space-y-4" onSubmit={onSubmit}>
          <div className="grid gap-2">
            <Label>{t('fileActions.largeUpload.targetDir')}</Label>
            <FileSelectDialog
              value={destination}
              handleSubmit={(item) => setDestinationDir(item.id)}
              allowSelectFile={false}
              rootPath="user"
              title={t('fileActions.largeUpload.chooseDirectory')}
              description={t('fileActions.largeUpload.directoryDescription')}
              triggerLabel={t('fileActions.largeUpload.chooseDirectory')}
              disabled={submitOrder.isPending}
              isrw
            />
          </div>
          <div className="grid gap-2">
            <Label htmlFor={`${id}-file`}>{t('fileActions.largeUpload.localFile')}</Label>
            <Input
              id={`${id}-file`}
              type="file"
              required
              disabled={submitOrder.isPending}
              onChange={(event) => setFile(event.currentTarget.files?.[0])}
            />
            {file && (
              <p className="text-muted-foreground text-sm">
                <FileSizeComponent size={file.size} />
              </p>
            )}
          </div>
          <div className="grid gap-2">
            <Label htmlFor={`${id}-reason`}>{t('fileActions.largeUpload.reason')}</Label>
            <Textarea
              id={`${id}-reason`}
              value={reason}
              required
              disabled={submitOrder.isPending}
              onChange={(event) => setReason(event.currentTarget.value)}
            />
          </div>
          {submitOrder.isError && (
            <p role="alert" className="text-destructive text-sm">
              {getApiErrorData(submitOrder.error)?.code === ERROR_TOO_MANY_REQUESTS
                ? t('fileActions.largeUpload.pendingLimitReached')
                : submitOrder.error.message}
            </p>
          )}
          {hashProgress !== undefined && (
            <p role="status" className="text-muted-foreground text-sm tabular-nums">
              {t('fileActions.largeUpload.calculating', { progress: hashProgress })}
            </p>
          )}
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={submitOrder.isPending}
              onClick={() => onOpenChange(false)}
            >
              {t('common.cancel')}
            </Button>
            <Button type="submit" disabled={!file?.size || !reason.trim() || submitOrder.isPending}>
              {t(
                submitOrder.isPending
                  ? 'fileActions.largeUpload.submitting'
                  : 'fileActions.largeUpload.submit'
              )}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
