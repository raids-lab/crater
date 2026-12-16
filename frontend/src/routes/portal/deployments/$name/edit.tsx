// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { createFileRoute } from '@tanstack/react-router'
import { t } from 'i18next'

import { DeploymentEditor } from '@/components/deployment/editor'

export const Route = createFileRoute('/portal/deployments/$name/edit')({
  loader: () => ({ crumb: t('deployments.edit') }),
  component: Edit,
})
function Edit() {
  return <DeploymentEditor name={Route.useParams().name} />
}
