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
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

import { useNoticePreferences } from '@/hooks/use-notice-preferences'

interface NoticeSettingsDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function NoticeSettingsDialog({ open, onOpenChange }: NoticeSettingsDialogProps) {
  const { t } = useTranslation()
  const { disabled, closed, hiddenCount, setEnabled, restoreAll } = useNoticePreferences()
  const canRestore = disabled || closed || hiddenCount > 0

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-[480px]">
        <DialogHeader>
          <DialogTitle>{t('notice.settings.title')}</DialogTitle>
          <DialogDescription>{t('notice.settings.description')}</DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          <div className="flex items-start justify-between gap-4 rounded-lg border p-4">
            <div className="space-y-1">
              <Label htmlFor="notice-settings-enabled">{t('notice.settings.enabled')}</Label>
              <p className="text-muted-foreground text-sm">
                {t('notice.settings.enabledDescription')}
              </p>
            </div>
            <Switch id="notice-settings-enabled" checked={!disabled} onCheckedChange={setEnabled} />
          </div>

          <div className="flex flex-col gap-3 rounded-lg border p-4 sm:flex-row sm:items-center sm:justify-between">
            <div className="space-y-1">
              <p className="text-sm font-medium">{t('notice.settings.hiddenTitle')}</p>
              <p className="text-muted-foreground text-sm">
                {t('notice.settings.hiddenCount', { count: hiddenCount })}
              </p>
            </div>
            <Button
              variant="outline"
              disabled={!canRestore}
              onClick={() => {
                restoreAll()
                toast.success(t('notice.toast.restored'))
              }}
            >
              {t('notice.settings.restore')}
            </Button>
          </div>
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            {t('common.close')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
