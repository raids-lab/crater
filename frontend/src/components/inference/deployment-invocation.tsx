import { useAtomValue } from 'jotai'
import { useTranslation } from 'react-i18next'

import { Card, CardContent } from '@/components/ui/card'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import { CopyableCommand } from '@/components/codeblock/copyable-command'

import type { KthenaService } from '@/services/api/inference'

import { configAPIBaseAtom } from '@/utils/store/config'

export function DeploymentInvocation({
  service,
}: {
  service: Pick<KthenaService, 'phase' | 'access'>
}) {
  const { t } = useTranslation()
  const apiBase = useAtomValue(configAPIBaseAtom)
  const { access, phase } = service
  if (phase !== 'Ready' || !access?.proxyBaseURL || !access.modelName) {
    const unavailable = ['Suspended', 'Stopping', 'Deleting'].includes(phase)
    const failed = ['Invalid', 'Failed', 'Degraded'].includes(phase)
    return (
      <Card className="max-w-3xl">
        <CardContent>
          <p className="text-muted-foreground text-sm">
            {t(
              unavailable
                ? 'kthena.stop.invokeUnavailable'
                : failed
                  ? 'kthena.singleNode.invokeFailed'
                  : 'kthena.singleNode.waitingForServing'
            )}
          </p>
        </CardContent>
      </Card>
    )
  }
  const base = apiBase?.replace(/\/+$/, '') ?? ''
  const baseURL = new URL(base + '/api' + access.proxyBaseURL, window.location.origin).href
  const request = {
    model: access.modelName,
    messages: [{ role: 'user', content: t('kthena.singleNode.examplePrompt') }],
  }
  const curl = (stream: boolean) =>
    [
      `curl${stream ? ' -N' : ''} "${baseURL}/chat/completions" \\`,
      '  -H "Authorization: Bearer $CRATER_TOKEN" \\',
      "  -H 'Content-Type: application/json' \\",
      `  -d '${JSON.stringify({ ...request, stream }).replace(/'/g, "'\\''")}'`,
    ].join('\n')
  const python = [
    'import os',
    'from openai import OpenAI',
    '',
    'client = OpenAI(',
    `    base_url=${JSON.stringify(baseURL)},`,
    '    api_key=os.environ["CRATER_TOKEN"],',
    ')',
    'for chunk in client.chat.completions.create(',
    `    model=${JSON.stringify(request.model)},`,
    `    messages=${JSON.stringify(request.messages)},`,
    '    stream=True,',
    '):',
    '    if chunk.choices:',
    '        print(chunk.choices[0].delta.content or "", end="", flush=True)',
  ].join('\n')

  const examples = [
    { key: 'curl', label: 'curl', command: curl(false) },
    { key: 'stream', label: t('kthena.singleNode.curlStream'), command: curl(true) },
    { key: 'python', label: t('kthena.singleNode.pythonStream'), command: python },
  ]

  return (
    <div className="w-full max-w-5xl min-w-0 space-y-4 pb-4">
      <Card>
        <CardContent className="space-y-3">
          <CopyableCommand label={t('kthena.singleNode.baseURL')} command={baseURL} />
          <CopyableCommand label={t('kthena.table.model')} command={access.modelName} />
          <p className="text-muted-foreground text-sm">{t('kthena.singleNode.authHint')}</p>
        </CardContent>
      </Card>
      <Card>
        <CardContent>
          <Tabs defaultValue="curl" className="min-w-0 gap-3">
            <TabsList
              className="h-auto max-w-full flex-wrap"
              aria-label={t('kthena.detail.tabs.invoke')}
            >
              {examples.map(({ key, label }) => (
                <TabsTrigger className="h-auto" key={key} value={key}>
                  {label}
                </TabsTrigger>
              ))}
            </TabsList>
            {examples.map(({ key, command }) => (
              <TabsContent key={key} value={key}>
                <CopyableCommand command={command} />
              </TabsContent>
            ))}
          </Tabs>
        </CardContent>
      </Card>
    </div>
  )
}
