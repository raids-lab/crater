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
import { ArrowUpLeftIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import type { AgentPageContext } from '@/components/agent/agent-context'

import {
  type AgentCapability,
  type AgentIdentity,
  apiGetAgentCapabilities,
} from '@/services/api/agent'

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
      className="bg-muted/55 hover:bg-accent h-full min-h-10 w-full min-w-0 justify-start gap-2 rounded-lg px-3 py-2 text-left leading-snug font-normal wrap-anywhere whitespace-normal"
      disabled={disabled}
      onClick={() => onSelectExample(capability.example)}
    >
      <ArrowUpLeftIcon aria-hidden="true" className="text-muted-foreground shrink-0" />
      <span className="min-w-0">{capability.example}</span>
    </Button>
  )

  return (
    <div className="@container mx-auto w-full max-w-lg space-y-4 pt-3 pb-1 text-center">
      <h2 className="text-xl font-semibold tracking-tight @sm:text-2xl">
        {t('craterAgent.welcome')}
      </h2>
      {capabilities.length > 0 && (
        <>
          <ul
            aria-label={t('craterAgent.intro.examples')}
            className="grid grid-cols-1 gap-2 @md:grid-cols-2"
          >
            {capabilities.slice(0, 4).map((capability) => (
              <li key={capability.id}>{exampleButton(capability)}</li>
            ))}
          </ul>
          <details className="text-sm">
            <summary className="text-muted-foreground hover:text-foreground focus-visible:ring-ring mx-auto w-fit cursor-pointer rounded-sm px-1.5 py-1 underline-offset-4 hover:underline focus-visible:ring-2 focus-visible:outline-none">
              {t('craterAgent.intro.moreCapabilities')}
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
