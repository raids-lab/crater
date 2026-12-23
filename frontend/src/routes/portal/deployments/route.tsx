// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { Outlet, createFileRoute } from '@tanstack/react-router'
import { t } from 'i18next'

export const Route = createFileRoute('/portal/deployments')({
  loader: () => ({ crumb: t('navigation.onlineServices') }),
  component: Outlet,
})
