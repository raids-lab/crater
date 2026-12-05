import { Link, createFileRoute } from '@tanstack/react-router'
import { t } from 'i18next'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import { DeploymentForm } from '@/components/inference/deployment-form'
import PageTitle from '@/components/layout/page-title'
import Loading from '@/components/placeholder/loading-spinner'

import { useInferenceKeys, useInferenceStatus } from '@/hooks/inference/use-inference-keys'

export const Route = createFileRoute('/portal/inference-services/actions/new')({
  component: CreateDeployment,
  loader: () => ({ crumb: t('kthena.form.title') }),
})

function CreateDeployment() {
  const { scope } = useInferenceKeys()
  const status = useInferenceStatus()
  const { t } = useTranslation()

  if (status.isPending) return <Loading />
  if (!status.data?.enabled) {
    return (
      <PageTitle
        title={t('kthena.form.title')}
        description={status.error?.message ?? t('kthena.singleNode.creationDisabled')}
      >
        <Button asChild variant="outline">
          <Link to="/portal/inference-services">{t('kthena.actions.back')}</Link>
        </Button>
      </PageTitle>
    )
  }
  return <DeploymentForm key={scope.join(':')} />
}
