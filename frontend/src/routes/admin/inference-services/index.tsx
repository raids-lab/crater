import { createFileRoute } from '@tanstack/react-router'

import { DeploymentList } from '@/components/inference/deployment-list'

export const Route = createFileRoute('/admin/inference-services/')({
  component: () => <DeploymentList admin />,
})
