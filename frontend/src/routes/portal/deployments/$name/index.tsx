// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { createFileRoute } from '@tanstack/react-router'

import { DeploymentPage } from '@/components/deployment/detail'

export const Route = createFileRoute('/portal/deployments/$name/')({ component: Detail })
function Detail() {
  return <DeploymentPage name={Route.useParams().name} />
}
