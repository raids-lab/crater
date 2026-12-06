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
import { SendIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import type { AgentPageContext } from '@/components/agent/agent-context'

import { type AgentIdentity, apiGetAgentCapabilities } from '@/services/api/agent'

export function AgentWelcome({
  identity,
  accountKey,
  pageContext,
  disabled,
  onSelectExample,
}: {
  identity: AgentIdentity
  accountKey: string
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
    queryKey: ['agent', 'capabilities', identity, accountKey, locale, discoveryContext],
    queryFn: () => apiGetAgentCapabilities(identity, locale, discoveryContext),
    refetchOnWindowFocus: true,
    staleTime: 15_000,
  })
  const capabilities = data?.data ?? []
  return (
    <div className="bg-muted min-w-0 flex-1 space-y-3 rounded-2xl p-4 text-sm leading-6 wrap-anywhere">
      <p>{t('craterAgent.welcome')}</p>
      {capabilities.length > 0 && (
        <details open className="space-y-2">
          <summary className="cursor-pointer font-medium">
            {t('craterAgent.intro.examples')}
          </summary>
          <ul className="mt-2 max-h-64 space-y-2 overflow-y-auto">
            {capabilities.map((capability) => (
              <li key={capability.id} className="space-y-1">
                <p className="font-medium">{capability.title}</p>
                <p className="text-muted-foreground text-xs">{capability.description}</p>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  className="h-auto max-w-full min-w-0 justify-start py-1.5 text-left text-xs whitespace-normal"
                  disabled={disabled}
                  onClick={() => onSelectExample(capability.example)}
                >
                  <SendIcon className="size-3.5 shrink-0" />
                  <span className="min-w-0 wrap-anywhere">{capability.example}</span>
                </Button>
              </li>
            ))}
          </ul>
        </details>
      )}
    </div>
  )
}
