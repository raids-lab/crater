// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { createFileRoute } from '@tanstack/react-router'
import { t } from 'i18next'

import { DeploymentPage } from '@/components/deployment/detail'
import { DeploymentEditor } from '@/components/deployment/editor'
import { isDeploymentName } from '@/components/deployment/model'

export const Route = createFileRoute('/portal/deployments/new')({
  validateSearch: (input): { service?: string; clone?: string } => {
    if (input.service === 'new') return { service: input.service }
    return isDeploymentName(input.clone) ? { clone: input.clone } : {}
  },
  loaderDeps: ({ search }) => ({ service: search.service }),
  loader: ({ deps }) => ({ crumb: deps.service ?? t('deployments.create') }),
  component: NewService,
})

function NewService() {
  const { service, clone } = Route.useSearch()
  return service ? <DeploymentPage name={service} /> : <DeploymentEditor clone={clone} />
}
