import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'

import { EventTimeline } from '@/components/layout/timeline/event-timeline'
import Loading from '@/components/placeholder/loading-spinner'
import { NothingCore } from '@/components/placeholder/nothing'

import { apiKthenaEvents } from '@/services/api/inference'

import { useInferenceKeys } from '@/hooks/inference/use-inference-keys'

import { REFETCH_INTERVAL } from '@/lib/constants'

export function DeploymentEvents({ id, admin = false }: { id: string; admin?: boolean }) {
  const { t } = useTranslation()
  const keys = useInferenceKeys(admin)
  const events = useQuery({
    queryKey: [...keys.detail(id), 'events'] as const,
    queryFn: async ({ queryKey: [, admin], signal }) =>
      (await apiKthenaEvents(id, signal, admin)).data,
    refetchInterval: REFETCH_INTERVAL,
  })

  return (
    <Card className="max-w-4xl">
      <CardHeader className="flex flex-row items-center justify-between gap-3">
        <CardTitle>{t('kthena.detail.eventsTab')}</CardTitle>
        <Button
          size="sm"
          variant="outline"
          disabled={events.isFetching}
          onClick={() => void events.refetch()}
        >
          {t('common.refresh')}
        </Button>
      </CardHeader>
      <CardContent>
        {events.isError && (
          <Alert variant="destructive">
            <AlertDescription className="col-start-1 wrap-anywhere">
              {events.error.message}
            </AlertDescription>
          </Alert>
        )}
        {events.isPending && <Loading />}
        {events.isSuccess &&
          (events.data.length ? (
            <EventTimeline items={events.data} />
          ) : (
            <NothingCore title={t('kthena.detail.noEvents')} className="min-h-32 text-center" />
          ))}
      </CardContent>
    </Card>
  )
}
