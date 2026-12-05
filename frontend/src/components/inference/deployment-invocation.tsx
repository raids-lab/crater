import { useAtomValue } from 'jotai'
import { useTranslation } from 'react-i18next'

import { Card, CardContent } from '@/components/ui/card'

import { CopyableCommand } from '@/components/codeblock/copyable-command'

import type { KthenaService } from '@/services/api/inference'

import { configAPIBaseAtom } from '@/utils/store/config'

export function DeploymentInvocation({ service }: { service: KthenaService }) {
  const { t } = useTranslation()
  const apiBase = useAtomValue(configAPIBaseAtom)
  const stopped = service.phase === 'Suspended'
  const stopping = service.phase === 'Stopping'
  const ready = (service.phase === 'Ready' || service.phase === 'Active') && !!service.access
  const base = apiBase?.replace(/\/+$/, '') ?? ''
  const url =
    ready && service.access
      ? new URL(
          base + '/api' + service.access.proxyBaseURL + '/chat/completions',
          window.location.origin
        ).href
      : ''
  const body = JSON.stringify({
    model: service.access?.modelName ?? service.name,
    messages: [{ role: 'user', content: t('kthena.singleNode.examplePrompt') }],
  }).replace(/'/g, "'\\''")
  const command = [
    'curl ' + JSON.stringify(url) + ' \\',
    "  -H 'Authorization: Bearer <CRATER_TOKEN>' \\",
    "  -H 'Content-Type: application/json' \\",
    "  -d '" + body + "'",
  ].join('\n')

  return (
    <Card>
      <CardContent className="space-y-3">
        {ready ? (
          <>
            <p className="text-muted-foreground text-sm">{t('kthena.singleNode.authHint')}</p>
            <CopyableCommand label={t('kthena.singleNode.endpoint')} command={url} />
            <CopyableCommand label="curl" command={command} />
          </>
        ) : (
          <p className="text-muted-foreground text-sm">
            {t(
              stopping || stopped
                ? 'kthena.stop.invokeUnavailable'
                : 'kthena.singleNode.waitingForServing'
            )}
          </p>
        )}
      </CardContent>
    </Card>
  )
}
