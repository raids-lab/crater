import type { TFunction } from 'i18next'
import { AlertOctagonIcon, AlertTriangleIcon, InfoIcon, type LucideIcon } from 'lucide-react'

import type { INotice, NoticeSeverity } from '@/services/api/notice'

export interface SeverityMeta {
  icon: LucideIcon
  className: string
  badgeClassName: string
  labelKey: string
}

export const SEVERITY_META: Record<NoticeSeverity, SeverityMeta> = {
  normal: {
    icon: InfoIcon,
    className: 'text-highlight-blue',
    badgeClassName: 'border-highlight-blue/20 bg-highlight-blue/10 text-highlight-blue',
    labelKey: 'notice.severity.normal',
  },
  important: {
    icon: AlertTriangleIcon,
    className: 'text-highlight-orange',
    badgeClassName: 'border-highlight-orange/20 bg-highlight-orange/10 text-highlight-orange',
    labelKey: 'notice.severity.important',
  },
  urgent: {
    icon: AlertOctagonIcon,
    className: 'text-highlight-red',
    badgeClassName: 'border-highlight-red/20 bg-highlight-red/10 text-highlight-red',
    labelKey: 'notice.severity.urgent',
  },
}

export function noticeTitle(notice: INotice, t: TFunction): string {
  if (notice.templateKey) {
    return t(`${notice.templateKey}.title`, {
      ...(notice.templateParams ?? {}),
      defaultValue: notice.title,
    })
  }
  return notice.title
}

export function noticeContent(notice: INotice, t: TFunction): string {
  if (notice.templateKey) {
    return t(`${notice.templateKey}.body`, {
      ...(notice.templateParams ?? {}),
      defaultValue: notice.content,
    })
  }
  return notice.content
}

export function noticeScopeLabel(notice: INotice, t: TFunction): string {
  return notice.audience === 'platform' ? t('notice.scope.platform') : t('notice.scope.personal')
}
