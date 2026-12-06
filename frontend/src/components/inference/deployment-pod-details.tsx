import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'

import NodeBadges from '@/components/badge/node-badges'
import PodPhaseLabel from '@/components/badge/pod-phase-badge'
import ResourceBadges from '@/components/badge/resource-badges'
import { PodDetailFields } from '@/components/codeblock/pod-container-dialog'
import { TimeDistance } from '@/components/custom/time-distance'
import TooltipCopy from '@/components/label/tooltop-copy'

import type { KthenaPod } from '@/services/api/inference'

export function DeploymentPodStage({ stage }: { stage: KthenaPod['stage'] }) {
  const { t } = useTranslation()
  const label = t(`kthena.runtime.stage.${stage}`, { defaultValue: stage })
  return stage === 'terminating' ? (
    <Badge variant="secondary" className="bg-highlight-orange/20 text-highlight-orange">
      {label}
    </Badge>
  ) : (
    <span>{label}</span>
  )
}

export function DeploymentPodDetails({ pod }: { pod: KthenaPod }) {
  const { t } = useTranslation()
  const containers = pod.containers.filter((container) => !container.isInitContainer)
  const readyContainers = containers.filter((container) => container.ready).length

  return (
    <fieldset className="border-input min-w-0 space-y-3 rounded-lg border p-4 shadow-xs">
      <legend className="-ml-1 px-2 text-sm font-medium">{t('kthena.runtime.podInfo')}</legend>
      <PodDetailFields
        fields={[
          {
            title: t('kthena.runtime.readiness'),
            content: <DeploymentPodStage stage={pod.stage} />,
          },
          {
            title: t('kthena.runtime.column.phase'),
            content: <PodPhaseLabel podPhase={pod.phase} />,
          },
          {
            title: t('podLogs.name'),
            content: (
              <Popover>
                <PopoverTrigger asChild>
                  <button
                    type="button"
                    className="hover:text-primary block max-w-full cursor-pointer truncate text-left font-mono underline decoration-dotted underline-offset-2"
                  >
                    {pod.name}
                  </button>
                </PopoverTrigger>
                <PopoverContent align="end" className="w-[min(24rem,calc(100vw-2rem))] p-3">
                  <TooltipCopy
                    name={pod.name}
                    showIcon
                    className="max-w-full text-left font-mono text-sm wrap-anywhere [&>svg]:shrink-0"
                  />
                </PopoverContent>
              </Popover>
            ),
          },
          { title: t('kthena.runtime.namespace'), content: pod.namespace },
          {
            title: t('kthena.runtime.column.nodename'),
            content: pod.nodeName ? <NodeBadges nodes={[pod.nodeName]} /> : '—',
          },
          {
            title: t('kthena.runtime.column.ip'),
            content: pod.ip ? <TooltipCopy name={pod.ip} className="font-mono" /> : '—',
          },
          { title: t('kthena.table.createdAt'), content: <TimeDistance date={pod.createdAt} /> },
          {
            title: t('kthena.runtime.instance'),
            content: [pod.role, pod.instance].filter(Boolean).join(' · ') || '—',
          },
          {
            title: t('kthena.runtime.readyContainers'),
            content: `${readyContainers}/${containers.length}`,
          },
          {
            title: t('kthena.detail.requestedResources'),
            content: <ResourceBadges resources={pod.resources} />,
          },
        ]}
      />
      {pod.stage !== 'blocked' && (pod.reason || pod.message) && (
        <p role="status" className="text-muted-foreground px-1 text-sm wrap-anywhere">
          {[pod.reason, pod.message].filter(Boolean).join(' · ')}
        </p>
      )}
    </fieldset>
  )
}
