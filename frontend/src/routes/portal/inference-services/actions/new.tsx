import { Link, createFileRoute } from '@tanstack/react-router'
import { t } from 'i18next'
import { AlertCircleIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'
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
  if (!status.data?.canCreate) {
    return (
      <div className="space-y-4">
        <PageTitle title={t('kthena.form.title')}>
          <Button asChild variant="outline">
            <Link to="/portal/inference-services">{t('kthena.actions.back')}</Link>
          </Button>
        </PageTitle>
        <Alert variant={status.isError ? 'destructive' : 'default'}>
          <AlertCircleIcon />
          <AlertDescription>
            {t(
              status.isError
                ? 'kthena.form.statusUnavailable'
                : status.data?.enabled
                  ? 'kthena.form.creationNotGranted'
                  : 'kthena.singleNode.creationDisabled'
            )}
            {status.isError && (
              <Button variant="outline" size="sm" onClick={() => void status.refetch()}>
                {t('common.refresh')}
              </Button>
            )}
          </AlertDescription>
        </Alert>
      </div>
    )
  }
  return (
    <DeploymentForm
      key={scope.join(':')}
      supportedGPUModels={status.data.supportedGpuModels ?? []}
      maxRuntimeMinutes={status.data.maxRuntimeMinutes}
    />
  )
}
