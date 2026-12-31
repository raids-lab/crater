import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useId, useState } from 'react'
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
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

import LoadableButton from '@/components/button/loadable-button'

import { type HarborImage, apiCreateHarborImageTag } from '@/services/api/imagepack'
import { getApiErrorData, markApiErrorHandled } from '@/services/client'
import { ERROR_RESOURCE_ALREADY_EXISTS } from '@/services/error_code'
import { harborImagesKey } from '@/services/query/pagination-cache'

const tagPattern = /^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$/

export function HarborTagDialog({ image, onClose }: { image: HarborImage; onClose: () => void }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const inputId = useId()
  const [tagInput, setTagInput] = useState('')
  const tag = tagInput.trim()
  const isValid = tagPattern.test(tag)
  const { mutate, isPending, error, reset } = useMutation({
    mutationFn: apiCreateHarborImageTag,
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: harborImagesKey })
      toast.success(t('imageBuild.harbor.tagAdded'))
      onClose()
    },
    onError: (failure) => markApiErrorHandled(failure),
  })
  const errorData = getApiErrorData(error)
  const message = error
    ? errorData?.code === ERROR_RESOURCE_ALREADY_EXISTS
      ? t('imageBuild.harbor.tagExists')
      : errorData?.msg || t('imageBuild.harbor.addTagFailed')
    : tag && !isValid
      ? t('imageBuild.harbor.invalidTag')
      : null

  return (
    <Dialog open onOpenChange={(open) => !open && !isPending && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('imageBuild.harbor.addTag')}</DialogTitle>
          <DialogDescription className="wrap-anywhere">{image.repository}</DialogDescription>
        </DialogHeader>
        <form
          className="space-y-4"
          onSubmit={(event) => {
            event.preventDefault()
            if (isValid && !isPending)
              mutate({ repository: image.repository, digest: image.digest, tag })
          }}
        >
          <div className="space-y-2">
            <Label htmlFor={inputId}>{t('imageBuild.harbor.tagName')}</Label>
            <Input
              id={inputId}
              value={tagInput}
              disabled={isPending}
              aria-invalid={Boolean(message)}
              onChange={(event) => {
                setTagInput(event.target.value)
                if (error) reset()
              }}
            />
            {message && (
              <p role="alert" className="text-destructive text-sm">
                {message}
              </p>
            )}
          </div>
          <DialogFooter>
            <Button variant="outline" type="button" disabled={isPending} onClick={onClose}>
              {t('common.cancel')}
            </Button>
            <LoadableButton
              type="submit"
              disabled={!isValid}
              isLoading={isPending}
              isLoadingText={t('common.saving')}
            >
              {t('common.save')}
            </LoadableButton>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
