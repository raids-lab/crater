// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { createFileRoute } from '@tanstack/react-router'
import { t } from 'i18next'

import { DeploymentPage } from '@/components/deployment/detail'
import { DeploymentEditor } from '@/components/deployment/editor'

export const Route = createFileRoute('/portal/deployments/new')({
  validateSearch: (input): { service?: string } =>
    input.service === 'new' ? { service: input.service } : {},
  loaderDeps: ({ search }) => ({ service: search.service }),
  loader: ({ deps }) => ({ crumb: deps.service ?? t('deployments.create') }),
  component: NewService,
})

function NewService() {
  const { service } = Route.useSearch()
  return service ? <DeploymentPage name={service} /> : <DeploymentEditor />
}
