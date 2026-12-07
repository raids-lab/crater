import { useTranslation } from 'react-i18next'

export function DeploymentsUnavailableNotice({ unavailable }: { unavailable?: boolean }) {
  const { t } = useTranslation()
  return unavailable ? (
    <p role="status" className="text-highlight-orange text-sm">
      {t('jobs.deploymentsUnavailable')}
    </p>
  ) : null
}
