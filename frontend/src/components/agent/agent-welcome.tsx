/**
 * Copyright 2026 The Crater Project Team, RAIDS-Lab
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
import { useQuery } from '@tanstack/react-query'
import {
  ActivityIcon,
  BookOpenIcon,
  BotIcon,
  ChevronRightIcon,
  CpuIcon,
  DownloadIcon,
  FolderIcon,
  LayersIcon,
  ListChecksIcon,
  type LucideIcon,
  MessageSquareTextIcon,
  SlidersHorizontalIcon,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import type { AgentPageContext } from '@/components/agent/agent-context'

import {
  type AgentCapability,
  type AgentIdentity,
  apiGetAgentCapabilities,
} from '@/services/api/agent'

const capabilityIcons: Record<string, LucideIcon> = {
  jobs: ActivityIcon,
  workloads: ActivityIcon,
  cluster: CpuIcon,
  accelerators: CpuIcon,
  scheduling: ListChecksIcon,
  downloads: DownloadIcon,
  training: LayersIcon,
  files: FolderIcon,
  storage: FolderIcon,
  forms: SlidersHorizontalIcon,
  approvals: ListChecksIcon,
  platform: BookOpenIcon,
  guide: BookOpenIcon,
}

export function AgentWelcome({
  identity,
  accountKey,
  pageRoute,
  pageContext,
  disabled,
  onSelectExample,
}: {
  identity: AgentIdentity
  accountKey: string
  pageRoute: string
  pageContext?: AgentPageContext
  disabled: boolean
  onSelectExample: (prompt: string) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = i18n.resolvedLanguage ?? 'zh'
  // Discovery needs the active form's field contract but never its entered values.
  const discoveryContext = pageContext?.form
    ? {
        ...pageContext,
        form: {
          ...pageContext.form,
          currentValues: {},
          defaultValuePaths: undefined,
          options: undefined,
          feedback: undefined,
        },
      }
    : pageContext
  const { data } = useQuery({
    queryKey: ['agent', 'capabilities', identity, accountKey, locale, pageRoute, discoveryContext],
    queryFn: () => apiGetAgentCapabilities(identity, locale, discoveryContext, pageRoute),
    refetchOnWindowFocus: true,
    staleTime: 15_000,
  })
  const capabilities = data?.data ?? []
  const exampleButton = (capability: AgentCapability) => (
    <Button
      type="button"
      variant="ghost"
      className="h-auto min-h-8 max-w-full justify-start rounded-md px-2 py-1.5 text-left text-xs font-normal wrap-anywhere whitespace-normal"
      disabled={disabled}
      onClick={() => onSelectExample(capability.example)}
    >
      <span className="min-w-0">{capability.example}</span>
    </Button>
  )

  return (
    <div className="@container mx-auto w-full max-w-xl space-y-4 py-5 text-center">
      <div className="space-y-2.5">
        <div className="bg-primary/10 text-primary mx-auto flex size-11 items-center justify-center rounded-2xl">
          <BotIcon aria-hidden="true" className="size-5" />
        </div>
        <h2 className="text-xl font-semibold tracking-tight @sm:text-2xl">
          {t('craterAgent.welcome')}
        </h2>
        <p className="text-muted-foreground text-sm">{t('craterAgent.intro.summary')}</p>
      </div>
      {capabilities.length > 0 && (
        <>
          <ul
            aria-label={t('craterAgent.intro.examples')}
            className="flex flex-wrap justify-center gap-2"
          >
            {capabilities.slice(0, 4).map((capability) => {
              const Icon = capabilityIcons[capability.id] ?? MessageSquareTextIcon
              return (
                <li key={capability.id} className="max-w-full min-w-0">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    className="max-w-full gap-1.5 rounded-full text-xs font-medium shadow-none"
                    disabled={disabled}
                    title={capability.example}
                    onClick={() => onSelectExample(capability.example)}
                  >
                    <Icon aria-hidden="true" className="text-primary size-3.5" />
                    <span className="truncate">{capability.title}</span>
                  </Button>
                </li>
              )
            })}
          </ul>
          <details className="group text-sm">
            <summary className="text-muted-foreground hover:text-foreground focus-visible:ring-ring mx-auto flex w-fit cursor-pointer list-none items-center gap-1 rounded-sm px-1.5 py-1 text-xs focus-visible:ring-2 focus-visible:outline-none [&::-webkit-details-marker]:hidden">
              {t('craterAgent.intro.moreCapabilities')}
              <ChevronRightIcon aria-hidden="true" className="size-3.5 group-open:rotate-90" />
            </summary>
            <ul className="mt-4 space-y-3 text-left">
              {capabilities.map((capability) => (
                <li key={capability.id} className="space-y-1">
                  <p className="font-medium">{capability.title}</p>
                  <p className="text-muted-foreground text-xs">{capability.description}</p>
                  {exampleButton(capability)}
                </li>
              ))}
            </ul>
          </details>
        </>
      )}
    </div>
  )
}
