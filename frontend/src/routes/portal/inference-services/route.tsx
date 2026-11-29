import { Outlet, createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/portal/inference-services')({ component: Outlet })
