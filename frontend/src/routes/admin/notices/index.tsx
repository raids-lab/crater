import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { t } from 'i18next'
import { EyeOffIcon, MegaphoneIcon, PencilIcon, PlusIcon } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'

import { TimeDistance } from '@/components/custom/time-distance'
import PageTitle from '@/components/layout/page-title'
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

import {
  INotice,
  IUpsertNoticeReq,
  apiAdminCreateNotice,
  apiAdminListNotices,
  apiAdminUpdateNotice,
  apiAdminWithdrawNotice,
} from '@/services/api/notice'

import { showErrorToast } from '@/utils/toast'

import { cn } from '@/lib/utils'

import { NoticeFormDialog } from './-components/notice-form-dialog'

export const Route = createFileRoute('/admin/notices/')({
  component: NoticeAdminPage,
  loader: () => ({ crumb: t('navigation.notices') }),
})

function NoticeAdminPage() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [formOpen, setFormOpen] = useState(false)
  const [editingNotice, setEditingNotice] = useState<INotice | null>(null)
  const [withdrawTarget, setWithdrawTarget] = useState<INotice | null>(null)

  const noticesQuery = useQuery({
    queryKey: ['admin', 'notices'],
    queryFn: () => apiAdminListNotices().then((response) => response.data),
  })

  const invalidateNotices = () => {
    void queryClient.invalidateQueries({ queryKey: ['admin', 'notices'] })
    void queryClient.invalidateQueries({ queryKey: ['notices', 'active'] })
  }

  const saveMutation = useMutation({
    mutationFn: (values: IUpsertNoticeReq) =>
      editingNotice ? apiAdminUpdateNotice(editingNotice.id, values) : apiAdminCreateNotice(values),
    onSuccess: () => {
      toast.success(editingNotice ? t('notice.toast.updated') : t('notice.toast.published'))
      setFormOpen(false)
      setEditingNotice(null)
      invalidateNotices()
    },
    onError: showErrorToast,
  })

  const withdrawMutation = useMutation({
    mutationFn: (id: number) => apiAdminWithdrawNotice(id),
    onSuccess: () => {
      toast.success(t('notice.toast.withdrawn'))
      setWithdrawTarget(null)
      invalidateNotices()
    },
    onError: showErrorToast,
  })

  const openCreate = () => {
    setEditingNotice(null)
    setFormOpen(true)
  }

  const openEdit = (notice: INotice) => {
    setEditingNotice(notice)
    setFormOpen(true)
  }

  const notices = noticesQuery.data ?? []

  return (
    <div className="mx-auto flex w-full max-w-[1100px] flex-col gap-5">
      <PageTitle title={t('notice.admin.title')} description={t('notice.admin.description')}>
        <Button onClick={openCreate}>
          <PlusIcon />
          {t('notice.admin.publish')}
        </Button>
      </PageTitle>

      {noticesQuery.isPending ? (
        <div className="grid gap-3">
          <Skeleton className="h-40 w-full" />
          <Skeleton className="h-40 w-full" />
        </div>
      ) : noticesQuery.isError ? (
        <Card>
          <CardContent className="flex flex-wrap items-center justify-between gap-3 py-6">
            <span className="text-muted-foreground text-sm">{t('notice.admin.loadFailed')}</span>
            <Button variant="outline" size="sm" onClick={() => void noticesQuery.refetch()}>
              {t('common.refresh')}
            </Button>
          </CardContent>
        </Card>
      ) : notices.length === 0 ? (
        <Card>
          <CardContent className="flex flex-col items-center gap-2 py-10 text-center">
            <MegaphoneIcon className="text-muted-foreground size-8" />
            <p className="text-muted-foreground text-sm">{t('notice.admin.empty')}</p>
          </CardContent>
        </Card>
      ) : (
        <div className="grid gap-3">
          {notices.map((notice) => (
            <Card key={notice.id} className={cn('gap-3 py-4', !notice.active && 'opacity-70')}>
              <CardHeader className="gap-2 px-5">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <CardTitle className="text-base break-words">{notice.title}</CardTitle>
                    <Badge variant={notice.active ? 'default' : 'outline'}>
                      {notice.active
                        ? t('notice.admin.status.active')
                        : t('notice.admin.status.withdrawn')}
                    </Badge>
                  </div>
                  {notice.active && (
                    <div className="flex items-center gap-2">
                      <Button variant="outline" size="sm" onClick={() => openEdit(notice)}>
                        <PencilIcon />
                        {t('notice.admin.edit')}
                      </Button>
                      <Button
                        variant="outline"
                        size="sm"
                        className="text-destructive hover:text-destructive"
                        onClick={() => setWithdrawTarget(notice)}
                      >
                        <EyeOffIcon />
                        {t('notice.admin.withdraw')}
                      </Button>
                    </div>
                  )}
                </div>
              </CardHeader>
              <CardContent className="px-5">
                <p className="text-sm break-words whitespace-pre-wrap">{notice.content}</p>
              </CardContent>
              <CardFooter className="text-muted-foreground flex flex-wrap gap-x-4 gap-y-1 px-5 text-xs">
                <span>
                  {t('notice.admin.createdAt')}: <TimeDistance date={notice.createdAt} />
                </span>
                <span>
                  {t('notice.admin.updatedAt')}: <TimeDistance date={notice.updatedAt} />
                </span>
              </CardFooter>
            </Card>
          ))}
        </div>
      )}

      <NoticeFormDialog
        open={formOpen}
        onOpenChange={setFormOpen}
        notice={editingNotice}
        isPending={saveMutation.isPending}
        onSubmit={(values) => saveMutation.mutate(values)}
      />

      <AlertDialog
        open={withdrawTarget !== null}
        onOpenChange={(open) => {
          if (!open) {
            setWithdrawTarget(null)
          }
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('notice.admin.withdrawTitle')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('notice.admin.withdrawDescription', {
                title: withdrawTarget?.title ?? '',
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={withdrawMutation.isPending}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={withdrawMutation.isPending}
              onClick={() => {
                if (withdrawTarget) {
                  withdrawMutation.mutate(withdrawTarget.id)
                }
              }}
            >
              {withdrawMutation.isPending ? t('common.saving') : t('notice.admin.withdrawConfirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
