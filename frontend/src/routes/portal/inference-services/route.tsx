import { Outlet, createFileRoute } from '@tanstack/react-router'
import { t } from 'i18next'

export const Route = createFileRoute('/portal/inference-services')({
  component: Outlet,
  loader: () => ({ crumb: t('navigation.modelDeployments') }),
})
