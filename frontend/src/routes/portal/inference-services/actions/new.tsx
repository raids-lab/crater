import { Link, createFileRoute } from '@tanstack/react-router'
import { t } from 'i18next'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import { DeploymentForm } from '@/components/inference/deployment-form'
import { DeploymentCreationNotice } from '@/components/inference/deployment-summary'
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
  if (!status.data?.canCreate) {
    return (
      <div className="space-y-4">
        <PageTitle title={t('kthena.form.title')}>
          <Button asChild variant="outline">
            <Link to="/portal/inference-services">{t('kthena.actions.back')}</Link>
          </Button>
        </PageTitle>
        <DeploymentCreationNotice status={status} />
      </div>
    )
  }
  return <DeploymentForm key={scope.join(':')} status={status} />
}
