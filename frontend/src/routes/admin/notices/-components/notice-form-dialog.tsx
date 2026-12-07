import { zodResolver } from '@hookform/resolvers/zod'
import type { TFunction } from 'i18next'
import { useEffect, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import * as z from 'zod'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui-custom/alert-dialog'

import type { INotice, IUpsertNoticeReq } from '@/services/api/notice'

const createNoticeSchema = (t: TFunction) =>
  z.object({
    title: z
      .string()
      .trim()
      .min(1, t('notice.form.titleRequired'))
      .max(200, t('notice.form.titleTooLong')),
    content: z
      .string()
      .trim()
      .min(1, t('notice.form.contentRequired'))
      .max(20000, t('notice.form.contentTooLong')),
  })

interface NoticeFormDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  notice: INotice | null
  isPending: boolean
  onSubmit: (values: IUpsertNoticeReq) => void
}

export function NoticeFormDialog({
  open,
  onOpenChange,
  notice,
  isPending,
  onSubmit,
}: NoticeFormDialogProps) {
  const { t } = useTranslation()
  const [pendingValues, setPendingValues] = useState<IUpsertNoticeReq | null>(null)
  const form = useForm<IUpsertNoticeReq>({
    resolver: zodResolver(createNoticeSchema(t)),
    defaultValues: { title: '', content: '' },
  })

  useEffect(() => {
    if (open) {
      form.reset({
        title: notice?.title ?? '',
        content: notice?.content ?? '',
      })
    } else {
      setPendingValues(null)
    }
  }, [form, notice, open])

  return (
    <>
      <Dialog
        open={open}
        onOpenChange={(nextOpen) => {
          if (!isPending) {
            onOpenChange(nextOpen)
          }
        }}
      >
        <DialogContent className="sm:max-w-[560px]">
          <DialogHeader>
            <DialogTitle>
              {notice ? t('notice.form.editTitle') : t('notice.form.createTitle')}
            </DialogTitle>
            <DialogDescription>{t('notice.form.description')}</DialogDescription>
          </DialogHeader>

          <Form {...form}>
            <form onSubmit={form.handleSubmit(setPendingValues)} className="space-y-4">
              <fieldset disabled={isPending} className="space-y-4">
                <FormField
                  control={form.control}
                  name="title"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('notice.form.titleLabel')}</FormLabel>
                      <FormControl>
                        <Input
                          maxLength={200}
                          placeholder={t('notice.form.titlePlaceholder')}
                          {...field}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name="content"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('notice.form.contentLabel')}</FormLabel>
                      <FormControl>
                        <Textarea
                          maxLength={20000}
                          rows={7}
                          placeholder={t('notice.form.contentPlaceholder')}
                          {...field}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </fieldset>
              <DialogFooter>
                <Button
                  type="button"
                  variant="outline"
                  disabled={isPending}
                  onClick={() => onOpenChange(false)}
                >
                  {t('common.cancel')}
                </Button>
                <Button type="submit" disabled={isPending}>
                  {isPending
                    ? t('common.saving')
                    : notice
                      ? t('common.saveChanges')
                      : t('notice.form.publish')}
                </Button>
              </DialogFooter>
            </form>
          </Form>
        </DialogContent>
      </Dialog>

      <AlertDialog
        open={pendingValues !== null}
        onOpenChange={(nextOpen) => {
          if (!nextOpen) {
            setPendingValues(null)
          }
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {notice ? t('notice.form.confirmUpdateTitle') : t('notice.form.confirmCreateTitle')}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {notice
                ? t('notice.form.confirmUpdateDescription', {
                    title: pendingValues?.title ?? '',
                  })
                : t('notice.form.confirmCreateDescription', {
                    title: pendingValues?.title ?? '',
                  })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={isPending}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              disabled={isPending}
              onClick={() => {
                if (pendingValues) {
                  const values = pendingValues
                  setPendingValues(null)
                  onSubmit(values)
                }
              }}
            >
              {notice ? t('common.saveChanges') : t('notice.form.publish')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}
