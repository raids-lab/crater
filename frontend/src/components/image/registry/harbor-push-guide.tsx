import { useQuery } from '@tanstack/react-query'
import {
  BotIcon,
  CopyIcon,
  KeyRoundIcon,
  RefreshCwIcon,
  SendIcon,
  SparklesIcon,
} from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'

import { CopyableCommand } from '@/components/codeblock/copyable-command'

import { apiGetHarborIP } from '@/services/api/imagepack'

import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'

import { UserHarborCredentialsDialog } from './user-harbor-credentials-dialog'

interface HarborPushGuideProps {
  registry?: string
  project?: string
  username?: string
}

const agentBuildGuideURL =
  'https://github.com/raids-lab/crater/blob/main/cli/skills/crater-cli-local-image/SKILL.md'

/** Prominent entry that hands the local build-and-push workflow to the user's own coding agent. */
export function HarborPushGuide({ registry, project, username }: HarborPushGuideProps) {
  const { t } = useTranslation()
  const [isGuideOpen, setIsGuideOpen] = useState(false)
  const [isCredentialsOpen, setIsCredentialsOpen] = useState(false)
  const { data: harborHost } = useQuery({
    queryKey: ['harbor', 'ip'],
    queryFn: apiGetHarborIP,
    enabled: !registry,
    select: (response) => response.data.ip.replace(/^https?:\/\//, ''),
  })
  const host = registry ?? harborHost
  const projectName = project ?? `user-${username}`
  const guide = t('imageBuild.harbor.pushGuide', {
    registry: host,
    project: projectName,
    username,
    guideURL: agentBuildGuideURL,
    interpolation: { escapeValue: false },
  })
  const { handleCopy } = useCopyToClipboard({
    text: guide,
    copyMessage: t('imageBuild.harbor.pushGuideCopied'),
  })
  const isReady = !!host && !!username

  const steps = [
    { icon: KeyRoundIcon, text: t('imageBuild.harbor.agentPush.step1') },
    { icon: SendIcon, text: t('imageBuild.harbor.agentPush.step2') },
    { icon: RefreshCwIcon, text: t('imageBuild.harbor.agentPush.step3') },
  ]

  return (
    <>
      <div className="border-primary/20 from-primary/10 via-primary/5 flex flex-col gap-4 rounded-lg border bg-gradient-to-r to-transparent p-4 sm:flex-row sm:items-center">
        <span className="bg-primary text-primary-foreground flex size-10 shrink-0 items-center justify-center rounded-lg shadow-xs">
          <BotIcon className="size-5" />
        </span>
        <div className="min-w-0 flex-1 space-y-1">
          <p className="flex flex-wrap items-center gap-2 font-semibold">
            {t('imageBuild.harbor.agentPush.title')}
            <Badge className="text-highlight-amber bg-highlight-amber/20 gap-1 border-none">
              <SparklesIcon className="size-3" />
              {t('imageBuild.harbor.agentPush.recommended')}
            </Badge>
          </p>
          <p className="text-muted-foreground text-sm">
            {t('imageBuild.harbor.agentPush.description')}
          </p>
        </div>
        <div className="flex shrink-0 flex-wrap gap-2">
          <Button type="button" variant="outline" onClick={handleCopy} disabled={!isReady}>
            <CopyIcon />
            {t('imageBuild.harbor.copyPushGuide')}
          </Button>
          <Button type="button" onClick={() => setIsGuideOpen(true)} disabled={!isReady}>
            {t('imageBuild.harbor.agentPush.open')}
          </Button>
        </div>
      </div>

      <Dialog open={isGuideOpen} onOpenChange={setIsGuideOpen}>
        <DialogContent className="sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <BotIcon className="text-primary size-5" />
              {t('imageBuild.harbor.agentPush.title')}
            </DialogTitle>
            <DialogDescription>
              {t('imageBuild.harbor.agentPush.dialogDescription')}
            </DialogDescription>
          </DialogHeader>
          <ol className="grid gap-2 sm:grid-cols-3">
            {steps.map(({ icon: Icon, text }, index) => (
              <li key={text} className="bg-muted/50 flex items-start gap-2 rounded-md p-3 text-sm">
                <span className="bg-primary/15 text-primary flex size-6 shrink-0 items-center justify-center rounded-full text-xs font-semibold">
                  {index + 1}
                </span>
                <span className="flex-1">{text}</span>
                <Icon className="text-muted-foreground mt-0.5 size-4 shrink-0" />
              </li>
            ))}
          </ol>
          <CopyableCommand
            label={t('imageBuild.harbor.agentPush.target')}
            command={`${host}/${projectName}/<image>:<tag>`}
          />
          <div className="space-y-1.5">
            <p className="text-muted-foreground text-xs">
              {t('imageBuild.harbor.agentPush.preview')}
            </p>
            <pre className="bg-muted/50 max-h-64 overflow-y-auto rounded-md border p-3 font-mono text-xs leading-relaxed wrap-anywhere whitespace-pre-wrap">
              {guide}
            </pre>
          </div>
          <DialogFooter className="gap-2 sm:justify-between">
            <Button type="button" variant="ghost" onClick={() => setIsCredentialsOpen(true)}>
              <KeyRoundIcon />
              {t('imageBuild.harbor.agentPush.credentials')}
            </Button>
            <Button type="button" onClick={handleCopy}>
              <CopyIcon />
              {t('imageBuild.harbor.copyPushGuide')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <UserHarborCredentialsDialog
        isDialogOpen={isCredentialsOpen}
        setIsDialogOpen={setIsCredentialsOpen}
      />
    </>
  )
}
