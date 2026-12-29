// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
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
import { Textarea } from '@/components/ui/textarea'

import { apiAdminUserRestore } from '@/services/api/admin/user'
import { getApiErrorData, markApiErrorHandled } from '@/services/client'
import { ERROR_DIRECTORY_IDENTITY_MISMATCH } from '@/services/error_code'

import { showErrorToast } from '@/utils/toast'

import type { AdminUserRow } from './types'

export function UserRestoreDialog({
  user,
  onClose,
  checkTarget,
}: {
  user: AdminUserRow
  onClose: () => void
  checkTarget: () => void
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [reason, setReason] = useState('')
  const [checks, setChecks] = useState([false, false, false])
  const restore = useMutation({
    mutationFn: () => {
      checkTarget()
      return apiAdminUserRestore(user.name, {
        userId: user.id,
        reason: reason.trim(),
        identityVerified: checks[0],
        spaceVerified: checks[1],
        projectsVerified: checks[2],
      })
    },
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['remote-list', 'admin-users'] }),
        queryClient.invalidateQueries({ queryKey: ['admin', 'userlist'] }),
        queryClient.invalidateQueries({ queryKey: ['admin', 'users', 'billing-summary'] }),
        queryClient.invalidateQueries({ queryKey: ['usersOutOfProject'] }),
      ])
      toast.success(t('userRestore.success'))
      onClose()
    },
    onError: (error) => {
      if (getApiErrorData(error)?.code === ERROR_DIRECTORY_IDENTITY_MISMATCH) {
        markApiErrorHandled(error)
        return
      }
      showErrorToast(error)
    },
  })
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !restore.isPending) onClose()
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('userRestore.title', { name: user.name })}</DialogTitle>
          <DialogDescription>{t('userRestore.description')}</DialogDescription>
        </DialogHeader>
        <p className="text-sm">
          ID: {user.id} · {t('userRestore.space')}: {user.space}
        </p>
        <p className="text-sm break-all">
          {t('userRestore.identity')}: {user.ldapIdentity || t('userRestore.legacy')}
        </p>
        {['identityCheck', 'spaceCheck', 'projectsCheck'].map((key, index) => (
          <label key={key} className="flex items-start gap-2 text-sm">
            <input
              type="checkbox"
              checked={checks[index]}
              disabled={restore.isPending}
              onChange={(event) =>
                setChecks(checks.map((value, i) => (i === index ? event.target.checked : value)))
              }
            />
            {t(`userRestore.${key}`)}
          </label>
        ))}
        <Textarea
          aria-label={t('userRestore.reason')}
          placeholder={t('userRestore.reason')}
          value={reason}
          maxLength={2000}
          disabled={restore.isPending}
          onChange={(event) => setReason(event.target.value)}
        />
        {getApiErrorData(restore.error)?.code === ERROR_DIRECTORY_IDENTITY_MISMATCH && (
          <p role="alert" className="text-destructive text-sm">
            {t('userRestore.identityMismatch')}
          </p>
        )}
        <DialogFooter>
          <Button variant="outline" disabled={restore.isPending} onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button
            disabled={restore.isPending || !reason.trim() || !checks.every(Boolean)}
            onClick={() => restore.mutate()}
          >
            {t('userRestore.action')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
