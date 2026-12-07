import { useAtomValue } from 'jotai'
import { useTranslation } from 'react-i18next'

import { Card, CardContent } from '@/components/ui/card'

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
  const stopped = service.phase === 'Suspended'
  const stopping = service.phase === 'Stopping'
  const access = service.access
  const ready =
    (service.phase === 'Ready' || service.phase === 'Active') &&
    Boolean(access?.proxyBaseURL && access.modelName)
  const base = apiBase?.replace(/\/+$/, '') ?? ''
  if (!ready || !access) {
    const failed =
      service.phase === 'Failed' || service.phase === 'Invalid' || service.phase === 'Degraded'
    return (
      <Card className="max-w-3xl">
        <CardContent>
          <p className="text-muted-foreground text-sm">
            {t(
              stopping || stopped || service.phase === 'Deleting'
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
    `client = OpenAI(base_url=${JSON.stringify(baseURL)}, api_key=os.environ["CRATER_TOKEN"])`,
    'for chunk in client.chat.completions.create(',
    `    model=${JSON.stringify(request.model)},`,
    `    messages=${JSON.stringify(request.messages)},`,
    '    stream=True,',
    '):',
    '    if chunk.choices:',
    '        print(chunk.choices[0].delta.content or "", end="", flush=True)',
  ].join('\n')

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
        <CardContent className="space-y-4">
          <CopyableCommand label="curl" command={curl(false)} />
          <CopyableCommand label={t('kthena.singleNode.curlStream')} command={curl(true)} />
          <CopyableCommand label={t('kthena.singleNode.pythonStream')} command={python} />
        </CardContent>
      </Card>
    </div>
  )
}
