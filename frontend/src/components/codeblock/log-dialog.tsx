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
import { useMutation, useQuery } from '@tanstack/react-query'
import {
  CalendarArrowDown,
  CalendarOff,
  CopyCheckIcon,
  CopyIcon,
  DownloadIcon,
  type LucideIcon,
  Pause,
  Play,
  PlayCircle,
  RefreshCcw,
  Square,
} from 'lucide-react'
import { type ComponentProps, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { useCopyToClipboard } from 'usehooks-ts'

import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { ScrollArea, ScrollBar } from '@/components/ui/scroll-area'

import { ContainerInfo, apiGetPodContainerLog } from '@/services/api/tool'
import { apiClient, apiV1Get } from '@/services/client'
import type { IResponse } from '@/services/types'

import { logger } from '@/utils/loglevel'
import { showErrorToast } from '@/utils/toast'

import TooltipButton from '../button/tooltip-button'
import LoadingCircleIcon from '../icon/loading-circle-icon'
import { ButtonGroup } from '../ui-custom/button-group'
import {
  PodContainerDialog,
  PodContainerDialogProps,
  PodNamespacedName,
} from './pod-container-dialog'

const DEFAULT_TAIL_LINES = 500
// Terminal logs use ESC to introduce ANSI formatting codes.
// eslint-disable-next-line no-control-regex
const terminalStyles = new RegExp('\\u001B\\[[0-?]*[ -/]*[@-~]', 'g')
const displayLog = (log: string) => log.replace(terminalStyles, '')

function scrollLogToEnd(content: HTMLDivElement | null) {
  const viewport = content?.closest<HTMLElement>('[data-slot="scroll-area-viewport"]')
  if (viewport) viewport.scrollTop = viewport.scrollHeight
}

export interface PodLogSource {
  path: string
  uid: string
  queryScope: readonly unknown[]
}

const decoder = new TextDecoder()
const decodeBase64ToUtf8 = (base64: string) =>
  decoder.decode(Uint8Array.from(atob(base64), (byte) => byte.charCodeAt(0)))

function LogAction({
  icon: Icon,
  'aria-label': label,
  ...props
}: Pick<ComponentProps<'button'>, 'disabled' | 'onClick' | 'aria-pressed'> & {
  icon?: LucideIcon
  'aria-label': string
}) {
  return (
    <TooltipButton
      {...props}
      tooltipContent={label}
      aria-label={label}
      title={label}
      variant="ghost"
      size={Icon ? 'icon' : 'sm'}
      className="hover:text-primary aria-pressed:bg-muted h-8 border-0 px-2"
    >
      {Icon ? <Icon className="size-4" /> : label}
    </TooltipButton>
  )
}

// Stream chunks can split a base64 line, and the last line can end without a newline.
async function* readLogChunks(
  reader: ReadableStreamDefaultReader<Uint8Array>,
  signal: AbortSignal
) {
  const text = new TextDecoder()
  let remainder = ''
  while (!signal.aborted) {
    const { done, value } = await reader.read()
    if (signal.aborted) return
    const lines = (remainder + text.decode(value, { stream: !done })).split('\n')
    if (!done) remainder = lines.pop() ?? ''
    let decoded = ''
    for (const line of lines) {
      if (!line.trim()) continue
      try {
        decoded += decodeBase64ToUtf8(line.trim())
      } catch (error) {
        logger.error('Failed to decode log line', error)
      }
    }
    if (decoded) yield decoded
    if (done) return
  }
}

interface LogCardProps {
  namespacedName: PodNamespacedName
  selectedContainer: ContainerInfo
  source?: PodLogSource
}

export function LogCard(props: LogCardProps) {
  const { name, restartCount, state } = props.selectedContainer
  // Pod replacements and container restarts must both discard the old stream.
  const instance = [
    props.source?.uid,
    name,
    restartCount,
    !!state.waiting,
    !!state.terminated,
  ].join(':')
  return <ContainerLog key={instance} {...props} />
}

function ContainerLog({ namespacedName, selectedContainer, source }: LogCardProps) {
  const { t } = useTranslation()
  const [tailLines, setTailLines] = useState(DEFAULT_TAIL_LINES)
  const [timestamps, setTimestamps] = useState(false)
  const [showPrevious, setShowPrevious] = useState(false)
  const [copied, setCopied] = useState(false)
  const [, copy] = useCopyToClipboard()
  const logAreaRef = useRef<HTMLDivElement>(null)
  const [streaming, setStreaming] = useState(false)
  const [streamingPaused, setStreamingPaused] = useState(false)
  const [streamedLogs, setStreamedLogs] = useState('')
  const streamAbortController = useRef<AbortController | null>(null)

  const logPath = source
    ? `${source.path}/containers/${encodeURIComponent(selectedContainer.name)}/log`
    : `namespaces/${namespacedName.namespace}/pods/${namespacedName.name}/containers/${selectedContainer.name}/log`
  const identity = source
    ? [...source.queryScope, source.path, source.uid]
    : [namespacedName.namespace, namespacedName.name]
  const restarted = selectedContainer.restartCount > 0
  const previous = restarted && (!!selectedContainer.state.waiting || showPrevious)
  const fetchLog = (range: { tailLines?: number } = {}) => {
    const options = { timestamps, previous, follow: false, ...range }
    return source
      ? apiV1Get<IResponse<string>>(logPath, { searchParams: { uid: source.uid, ...options } })
      : apiGetPodContainerLog(
          namespacedName.namespace,
          namespacedName.name,
          selectedContainer.name,
          options
        )
  }
  const logQuery = useQuery({
    queryKey: [
      'logtext',
      ...identity,
      selectedContainer.name,
      selectedContainer.restartCount,
      !!selectedContainer.state.terminated,
      'log',
      tailLines,
      timestamps,
      previous,
    ],
    queryFn: () => fetchLog({ tailLines }),
    select: (res) => {
      try {
        return decodeBase64ToUtf8(res.data)
      } catch {
        throw new Error(t('podLogs.decodeFailed'))
      }
    },
    enabled:
      (!selectedContainer.state.waiting || previous) &&
      !!namespacedName.namespace &&
      !!namespacedName.name &&
      !!selectedContainer.name &&
      !!tailLines,
  })
  const { data: logText, refetch } = logQuery
  // EOF ends the connection. Keep the last received output until the user refreshes or switches logs.
  const visibleLog = displayLog(streamedLogs || logText || '')

  const { mutate: downloadAllLog } = useMutation({
    mutationFn: () => fetchLog(),
    onError: showErrorToast,
    onSuccess: (res) => {
      const blob = new Blob([decodeBase64ToUtf8(res.data)], { type: 'text/plain;charset=utf-8' })
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = selectedContainer.name
      a.click()
      URL.revokeObjectURL(url)
    },
  })

  const copyCode = async () => {
    if (!visibleLog) {
      toast.warning(t('podLogs.empty'))
      return
    }
    const ok = await copy(visibleLog)
    setCopied(ok)
    if (ok) toast.success(t('podLogs.copied'))
    else toast.error(t('podLogs.copyFailed'))
  }

  const handleDownload = () => {
    if (!visibleLog) {
      toast.warning(t('podLogs.empty'))
      return
    }
    downloadAllLog()
  }

  const stopStreaming = () => {
    streamAbortController.current?.abort()
    streamAbortController.current = null
    setStreaming(false)
    setStreamingPaused(false)
  }

  const resetOutput = () => {
    stopStreaming()
    setStreamedLogs('')
    setCopied(false)
  }

  const handleRefresh = () => {
    resetOutput()
    setTailLines(DEFAULT_TAIL_LINES)
    setTimestamps(false)
    if (tailLines === DEFAULT_TAIL_LINES && !timestamps) void refetch()
  }

  useEffect(() => {
    if (!streamingPaused && (streamedLogs || tailLines === DEFAULT_TAIL_LINES)) {
      scrollLogToEnd(logAreaRef.current)
    }
  }, [logText, streamedLogs, streamingPaused, tailLines])

  const showMore = useMemo(
    () => !streamedLogs && !streaming && !!logText && logText.split('\n').length > tailLines,
    [streamedLogs, streaming, logText, tailLines]
  )

  const startStreaming = async () => {
    if (streamAbortController.current) return

    const abortController = new AbortController()
    try {
      streamAbortController.current = abortController
      setStreaming(true)
      setCopied(false)

      const params = new URLSearchParams({
        timestamps: timestamps.toString(),
      })
      if (source) {
        params.set('uid', source.uid)
        params.set('tailLines', String(tailLines))
      }
      const url = `v1/${logPath}/stream?${params}`

      // Keep streaming responses while sharing normal access-token renewal.
      const response = await apiClient.get(url, {
        headers: {
          Accept: 'application/octet-stream',
        },
        signal: abortController.signal,
        timeout: false,
      })

      if (abortController.signal.aborted) return
      if (!response.ok) {
        throw new Error(`HTTP ${response.status}: ${response.statusText}`)
      }

      const reader = response.body?.getReader()
      if (!reader) {
        throw new Error(t('podLogs.streamMissing'))
      }

      toast.info(t('podLogs.liveConnected'))

      let first = true
      for await (const chunk of readLogChunks(reader, abortController.signal)) {
        if (first) setStreamedLogs(chunk)
        else setStreamedLogs((current) => current + chunk)
        first = false
      }
    } catch (error) {
      if (!abortController.signal.aborted) {
        showErrorToast(error)
        void refetch()
      }
    } finally {
      if (streamAbortController.current === abortController) {
        setStreaming(false)
        setStreamingPaused(false)
        streamAbortController.current = null
      }
    }
  }

  useEffect(() => {
    return () => {
      streamAbortController.current?.abort()
    }
  }, [])

  return (
    <Card className="dark:bg-muted/30 bg-sidebar h-full min-h-0 min-w-0 gap-0 overflow-hidden rounded-lg p-0 md:col-span-2 xl:col-span-3">
      {!logQuery.isLoading ? (
        <>
          <div className="bg-background flex flex-wrap items-center justify-end gap-x-3 border-b px-2 py-1.5">
            <span className="text-muted-foreground mr-auto hidden truncate pl-2 font-mono text-xs sm:block">
              {selectedContainer.name}
            </span>
            <ButtonGroup className="max-w-full flex-wrap [&>button:has(svg)]:size-8">
              <LogAction
                aria-label={t('common.refresh')}
                onClick={handleRefresh}
                icon={RefreshCcw}
              />
              <LogAction
                aria-label={t(timestamps ? 'podLogs.hideTimestamps' : 'podLogs.showTimestamps')}
                icon={timestamps ? CalendarOff : CalendarArrowDown}
                onClick={() => {
                  resetOutput()
                  setTimestamps(!timestamps)
                }}
              />
              {restarted && !selectedContainer.state.waiting && (
                <LogAction
                  aria-label={t(previous ? 'podLogs.current' : 'podLogs.previous')}
                  aria-pressed={previous}
                  onClick={() => {
                    resetOutput()
                    setShowPrevious(!showPrevious)
                  }}
                />
              )}
              <LogAction
                aria-label={t('podLogs.copy')}
                icon={copied ? CopyCheckIcon : CopyIcon}
                onClick={copyCode}
              />
              <LogAction
                aria-label={t('podLogs.download')}
                icon={DownloadIcon}
                onClick={handleDownload}
              />
              {streaming && (
                <LogAction
                  aria-label={t(streamingPaused ? 'podLogs.resumeScroll' : 'podLogs.pauseScroll')}
                  icon={streamingPaused ? Play : Pause}
                  onClick={() => setStreamingPaused(!streamingPaused)}
                />
              )}
              <LogAction
                aria-label={t(streaming ? 'podLogs.stopLive' : 'podLogs.startLive')}
                icon={streaming ? Square : PlayCircle}
                onClick={
                  streaming
                    ? () => {
                        stopStreaming()
                        toast.info(t('podLogs.liveStopped'))
                      }
                    : startStreaming
                }
                disabled={previous || !!selectedContainer.state.waiting}
              />
            </ButtonGroup>
          </div>
          <ScrollArea className="min-h-0 flex-1 overflow-hidden [&_[data-slot=scroll-area-viewport]>div]:!block">
            <div ref={logAreaRef}>
              {showMore && (
                <div className="flex justify-center pt-5 select-none">
                  <Button
                    size="sm"
                    onClick={() => setTailLines((prev) => prev + DEFAULT_TAIL_LINES)}
                  >
                    {t('podLogs.showMore')}
                  </Button>
                </div>
              )}
              <pre className="p-4 font-mono text-[13px] leading-6 wrap-anywhere whitespace-pre-wrap">
                {visibleLog ||
                  (logQuery.error?.message ??
                    t(selectedContainer.state.waiting ? 'podLogs.waiting' : 'podLogs.empty'))}
              </pre>
            </div>
            <ScrollBar orientation="horizontal" />
          </ScrollArea>
        </>
      ) : (
        <LoadingCircleIcon />
      )}
    </Card>
  )
}

export default function LogDialog({
  namespacedName,
  setNamespacedName,
  allowResourceEdit,
}: PodContainerDialogProps) {
  return (
    <PodContainerDialog
      namespacedName={namespacedName}
      setNamespacedName={setNamespacedName}
      allowResourceEdit={allowResourceEdit}
      ActionComponent={LogCard}
      type="log"
    />
  )
}
