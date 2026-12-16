// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { Outlet, createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/portal/deployments/$name')({
  loader: ({ params }) => ({ crumb: params.name }),
  component: Outlet,
})
