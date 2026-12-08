/**
 * Copyright 2025 RAIDS Lab
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  CalendarArrowDown,
  CalendarOff,
  CopyCheckIcon,
  CopyIcon,
  DownloadIcon,
  Pause,
  Play,
  PlayCircle,
  RefreshCcw,
  Square,
} from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { useCopyToClipboard, useResizeObserver } from 'usehooks-ts'

import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { ScrollArea, ScrollBar } from '@/components/ui/scroll-area'

import { apiGetPodContainerLog } from '@/services/api/tool'
import { apiClient, getApiErrorData } from '@/services/client'
import {
  type PodLogSnapshot,
  canReadContainerLogs,
  isWaitingToRestart,
  podContainersQueryOptions,
  podLogQueryOptions,
} from '@/services/query/pod'

import TooltipButton from '../button/tooltip-button'
import { ButtonGroup } from '../ui-custom/button-group'
import {
  type PodContainerActionProps,
  PodContainerDialog,
  type PodContainerDialogProps,
} from './pod-container-dialog'

const DEFAULT_TAIL_LINES = 500

function decodeLog(encoded: string) {
  return new TextDecoder().decode(Uint8Array.from(atob(encoded), (byte) => byte.charCodeAt(0)))
}

function selectLog({ encoded, fromFinalRead }: PodLogSnapshot) {
  return { text: decodeLog(encoded), fromFinalRead }
}

export function LogCard(props: PodContainerActionProps) {
  const { namespacedName, selectedContainer, account } = props
  const key = JSON.stringify([
    account?.scope,
    namespacedName.namespace,
    namespacedName.name,
    selectedContainer.name,
  ])
  return <ContainerLogCard key={key} {...props} />
}

function ContainerLogCard({
  namespacedName,
  selectedContainer,
  terminal,
  containerError,
  account,
}: PodContainerActionProps) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const { namespace, name: podName } = namespacedName
  const containerName = selectedContainer.name
  const [tailLines, setTailLines] = useState(DEFAULT_TAIL_LINES)
  const [timestamps, setTimestamps] = useState(false)
  const [copied, setCopied] = useState(false)
  const [, copy] = useCopyToClipboard()
  const root = useRef<HTMLDivElement>(null)
  const logArea = useRef<HTMLDivElement>(null)
  const { width = 0, height = 0 } = useResizeObserver({ ref: root as React.RefObject<HTMLElement> })

  const [streaming, setStreaming] = useState(false)
  const [paused, setPaused] = useState(false)
  const [streamText, setStreamText] = useState<string | null>(null)
  const connection = useRef<AbortController | null>(null)

  const { data, error, isPending, isFetching, refetch } = useQuery({
    ...podLogQueryOptions(client, namespacedName, selectedContainer, {
      tailLines,
      timestamps,
      streaming,
      terminal,
      account,
    }),
    select: selectLog,
  })
  // Keep the full stream if it already contains the final snapshot.
  const showStream =
    streaming || (!!streamText && (!data?.fromFinalRead || streamText.includes(data.text)))
  const logText = (showStream ? streamText : data?.text) ?? ''
  const finished = terminal || !!selectedContainer.state.terminated
  const loadError = !streaming && (!showStream || finished) ? error || containerError : undefined
  const errorMessage = getApiErrorData(loadError)?.msg

  useEffect(() => {
    if (!paused && (showStream || tailLines === DEFAULT_TAIL_LINES)) {
      logArea.current?.scrollIntoView(false)
    }
  }, [logText, paused, showStream, tailLines])

  useEffect(
    () => () => {
      connection.current?.abort()
      connection.current = null
    },
    []
  )

  function stopStreaming() {
    connection.current?.abort()
    connection.current = null
    setStreaming(false)
    setPaused(false)
  }

  async function startStreaming(withTimestamps: boolean) {
    connection.current?.abort()
    const controller = new AbortController()
    connection.current = controller
    setStreaming(true)
    setStreamText('')
    setCopied(false)
    setPaused(false)
    try {
      const path = `v1/namespaces/${namespace}/pods/${podName}/containers/${containerName}/log/stream`
      const response = await apiClient.get(path, {
        headers: { Accept: 'application/octet-stream' },
        searchParams: {
          timestamps: String(withTimestamps),
          previous: String(isWaitingToRestart(selectedContainer)),
        },
        signal: controller.signal,
        timeout: false,
      })
      controller.signal.throwIfAborted()
      const reader = response.body?.getReader()
      if (!reader) throw new Error('Missing log stream')
      const decoder = new TextDecoder()
      let buffer = ''
      try {
        while (!controller.signal.aborted) {
          const { done, value } = await reader.read()
          if (controller.signal.aborted) break
          buffer += done ? decoder.decode() : decoder.decode(value, { stream: true })
          const frames = buffer.split('\n')
          buffer = done ? '' : (frames.pop() ?? '')
          const batch = frames
            .filter((frame) => frame.trim())
            .map((frame) => decodeLog(frame.trim()))
            .join('')
          if (batch) setStreamText((text) => (text ?? '') + batch)
          if (done) break
        }
      } finally {
        reader.releaseLock()
      }
    } catch {
      if (!controller.signal.aborted) {
        toast.error(t('jobs.logs.streamError'))
        setStreamText((text) => text || null)
      }
    } finally {
      if (connection.current === controller) {
        connection.current = null
        setStreaming(false)
      }
    }
  }

  async function handleRefresh() {
    stopStreaming()
    setStreamText(null)
    setCopied(false)
    // The log query owns the refresh. Invalidating only marks container state stale.
    await client.invalidateQueries({
      queryKey: podContainersQueryOptions(namespace, podName, account).queryKey,
      exact: true,
      refetchType: 'none',
    })
    await refetch({ cancelRefetch: false })
  }

  function toggleTimestamps() {
    const next = !timestamps
    setTimestamps(next)
    if (streaming) void startStreaming(next)
    else setStreamText(null)
  }

  const download = useMutation({
    mutationFn: async () => {
      if (showStream) return streamText ?? ''
      const response = await apiGetPodContainerLog(namespace, podName, containerName, {
        timestamps,
        follow: false,
        previous: isWaitingToRestart(selectedContainer),
      })
      return decodeLog(response.data)
    },
    onSuccess: (text) => {
      const url = URL.createObjectURL(new Blob([text], { type: 'text/plain;charset=utf-8' }))
      const link = document.createElement('a')
      link.href = url
      link.download = containerName
      link.click()
      URL.revokeObjectURL(url)
    },
  })

  const emptyMessage =
    !terminal && !canReadContainerLogs(selectedContainer)
      ? 'jobs.logs.waiting'
      : isPending || isFetching || streaming
        ? 'jobs.logs.loading'
        : 'jobs.logs.empty'
  const showMore = !showStream && logText.split('\n').length > tailLines
  const streamAction = t(streaming ? 'jobs.logs.stopStream' : 'jobs.logs.startStream')

  return (
    <Card
      ref={root}
      className="dark:bg-muted/30 bg-sidebar relative h-full overflow-hidden rounded-md p-1 md:col-span-2 xl:col-span-3 dark:border"
    >
      <ScrollArea style={{ width, height }}>
        <div ref={logArea}>
          {loadError && (
            <p className="text-muted-foreground px-3 py-3 text-sm" role="alert">
              {t(error ? 'jobs.logs.loadError' : 'jobs.logs.containerLoadError')}
              {errorMessage && <span className="block">{errorMessage}</span>}
            </p>
          )}
          {showMore && (
            <div className="flex justify-center pt-5 select-none">
              <Button size="sm" onClick={() => setTailLines((lines) => lines + DEFAULT_TAIL_LINES)}>
                {t('jobs.logs.showMore')}
              </Button>
            </div>
          )}
          {logText ? (
            <pre className="px-3 py-3 text-sm break-words whitespace-pre-wrap dark:text-blue-300">
              {logText}
            </pre>
          ) : (
            !loadError && (
              <p className="text-muted-foreground px-3 py-3 text-sm" role="status">
                {t(emptyMessage)}
              </p>
            )
          )}
        </div>
        <ScrollBar orientation="horizontal" />
      </ScrollArea>
      <ButtonGroup className="border-input bg-background text-foreground absolute top-5 right-5 rounded-md border">
        <TooltipButton
          tooltipContent={t('jobs.logs.refresh')}
          aria-label={t('jobs.logs.refresh')}
          onClick={handleRefresh}
          variant="ghost"
          size="icon"
        >
          <RefreshCcw className="size-4" />
        </TooltipButton>
        <TooltipButton
          tooltipContent={t(timestamps ? 'jobs.logs.hideTimestamps' : 'jobs.logs.showTimestamps')}
          onClick={toggleTimestamps}
          variant="ghost"
          size="icon"
        >
          {timestamps ? (
            <CalendarOff className="size-4" />
          ) : (
            <CalendarArrowDown className="size-4" />
          )}
        </TooltipButton>
        <TooltipButton
          tooltipContent={t('jobs.logs.copy')}
          disabled={!logText}
          onClick={() => {
            void copy(logText).then((ok) => {
              if (ok) setCopied(true)
              else toast.error(t('jobs.logs.copyError'))
            })
          }}
          variant="ghost"
          size="icon"
        >
          {copied ? <CopyCheckIcon className="size-4" /> : <CopyIcon className="size-4" />}
        </TooltipButton>
        <TooltipButton
          tooltipContent={t('jobs.logs.download')}
          disabled={!logText || download.isPending}
          onClick={() => download.mutate()}
          variant="ghost"
          size="icon"
        >
          <DownloadIcon className="size-4" />
        </TooltipButton>
        <TooltipButton
          tooltipContent={t(paused ? 'jobs.logs.resumeScroll' : 'jobs.logs.pauseScroll')}
          hidden={!streaming}
          onClick={() => setPaused((value) => !value)}
          variant="ghost"
          size="icon"
        >
          {paused ? <Play className="size-4" /> : <Pause className="size-4" />}
        </TooltipButton>
        <TooltipButton
          tooltipContent={streamAction}
          aria-label={streamAction}
          disabled={!streaming && !canReadContainerLogs(selectedContainer)}
          onClick={() => (streaming ? stopStreaming() : startStreaming(timestamps))}
          variant="ghost"
          size="icon"
        >
          {streaming ? <Square className="size-4" /> : <PlayCircle className="size-4" />}
        </TooltipButton>
      </ButtonGroup>
    </Card>
  )
}

export default function LogDialog({
  namespacedName,
  setNamespacedName,
  terminal,
}: PodContainerDialogProps & { terminal?: boolean }) {
  return (
    <PodContainerDialog
      namespacedName={namespacedName}
      setNamespacedName={setNamespacedName}
      ActionComponent={LogCard}
      type="log"
      terminal={terminal}
    />
  )
}
