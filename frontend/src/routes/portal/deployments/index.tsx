// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { createFileRoute } from '@tanstack/react-router'

import { DeploymentList } from '@/components/deployment/list'

export const Route = createFileRoute('/portal/deployments/')({ component: DeploymentList })
