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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'

import { AdminUserSelect, useAdminUserOptions } from '@/components/form/admin-user-select'
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui-custom/alert-dialog'

import {
  type ICreateNoticeReq,
  type INotice,
  NOTICE_CATEGORY_MAX,
  NOTICE_CONTENT_MAX,
  NOTICE_TITLE_MAX,
  type NoticeAudience,
  type NoticeSeverity,
} from '@/services/api/notice'

const createNoticeSchema = (t: TFunction) =>
  z
    .object({
      title: z
        .string()
        .trim()
        .min(1, t('notice.form.titleRequired'))
        .max(NOTICE_TITLE_MAX, t('notice.form.titleTooLong')),
      content: z
        .string()
        .trim()
        .min(1, t('notice.form.contentRequired'))
        .max(NOTICE_CONTENT_MAX, t('notice.form.contentTooLong')),
      category: z.string().trim().max(NOTICE_CATEGORY_MAX, t('notice.form.categoryTooLong')),
      severity: z.enum(['normal', 'important', 'urgent']),
      audience: z.enum(['platform', 'user']),
      userId: z.string().optional(),
    })
    .superRefine((values, ctx) => {
      if (values.audience === 'user' && !values.userId) {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          path: ['userId'],
          message: t('notice.form.recipientRequired'),
        })
      }
    })

interface FormValues {
  title: string
  content: string
  category: string
  severity: NoticeSeverity
  audience: NoticeAudience
  userId?: string
}

interface NoticeFormDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  notice: INotice | null
  defaultAudience: NoticeAudience
  isPending: boolean
  onSubmit: (values: ICreateNoticeReq) => Promise<void>
}

export function NoticeFormDialog({
  open,
  onOpenChange,
  notice,
  defaultAudience,
  isPending,
  onSubmit,
}: NoticeFormDialogProps) {
  const { t } = useTranslation()
  const [pendingValues, setPendingValues] = useState<ICreateNoticeReq | null>(null)
  const form = useForm<FormValues>({
    resolver: zodResolver(createNoticeSchema(t)),
    defaultValues: {
      title: '',
      content: '',
      category: '',
      severity: 'normal',
      audience: defaultAudience,
      userId: '',
    },
  })
  const audience = form.watch('audience')
  const recipientQuery = useAdminUserOptions(
    pendingValues?.audience === 'user' && Boolean(pendingValues?.userId)
  )
  const pendingRecipient =
    pendingValues?.audience === 'user' && pendingValues.userId
      ? recipientQuery.data?.find((option) => option.value === String(pendingValues.userId))
      : undefined

  useEffect(() => {
    if (open) {
      form.reset({
        title: notice?.title ?? '',
        content: notice?.content ?? '',
        category: notice?.category ?? '',
        severity: notice?.severity ?? 'normal',
        audience: notice?.audience ?? defaultAudience,
        userId: notice?.userId ? String(notice.userId) : '',
      })
    } else {
      setPendingValues(null)
    }
  }, [defaultAudience, form, notice, open])

  const submitForm = (values: FormValues) => {
    setPendingValues({
      title: values.title,
      content: values.content,
      category: values.category,
      severity: values.severity,
      audience: values.audience,
      userId: values.audience === 'user' && values.userId ? Number(values.userId) : undefined,
    })
  }

  return (
    <>
      <Dialog
        open={open}
        onOpenChange={(nextOpen) => {
          if (!isPending) onOpenChange(nextOpen)
        }}
      >
        <DialogContent className="sm:max-w-[640px]">
          <DialogHeader>
            <DialogTitle>
              {notice ? t('notice.form.editTitle') : t('notice.form.createTitle')}
            </DialogTitle>
            <DialogDescription>{t('notice.form.description')}</DialogDescription>
          </DialogHeader>

          <Form {...form}>
            <form onSubmit={form.handleSubmit(submitForm)} className="space-y-4">
              <fieldset disabled={isPending} className="space-y-4">
                <FormField
                  control={form.control}
                  name="title"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('notice.form.titleLabel')}</FormLabel>
                      <FormControl>
                        <Input
                          maxLength={NOTICE_TITLE_MAX}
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
                          maxLength={NOTICE_CONTENT_MAX}
                          rows={7}
                          placeholder={t('notice.form.contentPlaceholder')}
                          {...field}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <div className="grid gap-4 sm:grid-cols-2">
                  <FormField
                    control={form.control}
                    name="severity"
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('notice.form.severityLabel')}</FormLabel>
                        <Select value={field.value} onValueChange={field.onChange}>
                          <FormControl>
                            <SelectTrigger>
                              <SelectValue />
                            </SelectTrigger>
                          </FormControl>
                          <SelectContent>
                            <SelectItem value="normal">{t('notice.severity.normal')}</SelectItem>
                            <SelectItem value="important">
                              {t('notice.severity.important')}
                            </SelectItem>
                            <SelectItem value="urgent">{t('notice.severity.urgent')}</SelectItem>
                          </SelectContent>
                        </Select>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                  {audience === 'platform' ? (
                    <FormField
                      control={form.control}
                      name="category"
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('notice.form.categoryLabel')}</FormLabel>
                          <FormControl>
                            <Input
                              maxLength={NOTICE_CATEGORY_MAX}
                              placeholder={t('notice.form.categoryPlaceholder')}
                              {...field}
                            />
                          </FormControl>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                  ) : null}
                </div>
                {!notice ? (
                  <FormField
                    control={form.control}
                    name="audience"
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('notice.form.audienceLabel')}</FormLabel>
                        <Select value={field.value} onValueChange={field.onChange}>
                          <FormControl>
                            <SelectTrigger>
                              <SelectValue />
                            </SelectTrigger>
                          </FormControl>
                          <SelectContent>
                            <SelectItem value="platform">
                              {t('notice.audience.platform')}
                            </SelectItem>
                            <SelectItem value="user">{t('notice.audience.user')}</SelectItem>
                          </SelectContent>
                        </Select>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                ) : null}
                {!notice && audience === 'user' ? (
                  <FormField
                    control={form.control}
                    name="userId"
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('notice.form.recipientLabel')}</FormLabel>
                        <FormControl>
                          <AdminUserSelect
                            value={field.value ? [field.value] : []}
                            onChange={(values) => field.onChange(values[values.length - 1] ?? '')}
                            placeholder={t('notice.form.recipientPlaceholder')}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                ) : null}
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
          if (!nextOpen && !isPending) setPendingValues(null)
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {notice ? t('notice.form.confirmUpdateTitle') : t('notice.form.confirmCreateTitle')}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {notice
                ? t('notice.form.confirmUpdateDescription', { title: pendingValues?.title ?? '' })
                : pendingValues?.audience === 'user'
                  ? t('notice.form.confirmPersonalDescription', {
                      title: pendingValues?.title ?? '',
                    })
                  : t('notice.form.confirmCreateDescription', {
                      title: pendingValues?.title ?? '',
                    })}
              {pendingRecipient ? (
                <span className="mt-2 block">
                  {t('notice.form.confirmPersonalRecipient', {
                    name: pendingRecipient.label,
                    username: pendingRecipient.labelNote,
                  })}
                </span>
              ) : null}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={isPending}>{t('common.cancel')}</AlertDialogCancel>
            <Button
              type="button"
              disabled={isPending}
              onClick={() => {
                if (pendingValues) void onSubmit(pendingValues)
              }}
            >
              {isPending
                ? t('common.saving')
                : notice
                  ? t('common.saveChanges')
                  : t('notice.form.publish')}
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}
