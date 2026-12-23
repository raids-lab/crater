import { createFileRoute } from '@tanstack/react-router'

import { DeploymentDetail } from '@/components/inference/deployment-detail'
import { detailLinkOptions, detailValidateSearch } from '@/components/layout/detail-page'

export const Route = createFileRoute('/portal/inference-services/$id')({
  component: DeploymentRoute,
  loader: ({ params }) => ({ crumb: params.id }),
  validateSearch: detailValidateSearch,
})

function DeploymentRoute() {
  const { id } = Route.useParams()
  const { tab } = Route.useSearch()
  const navigate = Route.useNavigate()
  return (
    <DeploymentDetail
      id={id}
      tab={tab}
      setTab={(tab) => void navigate(detailLinkOptions(tab))}
      back={() => navigate({ to: '/portal/inference-services' })}
    />
  )
}
