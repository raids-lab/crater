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
import { t } from 'i18next'
import { HTTPError } from 'ky'
import {
  CalendarArrowDown,
  CalendarOff,
  CopyCheckIcon,
  CopyIcon,
  DownloadIcon,
  RefreshCcw,
} from 'lucide-react'
import { Pause, Play, PlayCircle, Square } from 'lucide-react'
import { memo, useEffect, useMemo, useRef, useState } from 'react'
import { toast } from 'sonner'
import { useCopyToClipboard, useResizeObserver } from 'usehooks-ts'

import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { ScrollArea, ScrollBar } from '@/components/ui/scroll-area'

import { ContainerInfo, apiGetPodContainerLog } from '@/services/api/tool'
import { apiClient } from '@/services/client'

import { logger } from '@/utils/loglevel'
import { showErrorToast } from '@/utils/toast'

import TooltipButton from '../button/tooltip-button'
import LoadingCircleIcon from '../icon/loading-circle-icon'
import { ButtonGroup } from '../ui-custom/button-group'
import {
  DEFAULT_TAIL_LINES,
  buildLogStreamUrl,
  decodeBase64ToUtf8,
  readLogStream,
} from './log-stream'
import {
  PodContainerDialog,
  PodContainerDialogProps,
  PodNamespacedName,
} from './pod-container-dialog'

const decodeBase64Safe = (base64: string): string => {
  try {
    return decodeBase64ToUtf8(base64)
  } catch (error) {
    logger.error('Base64解码失败:', error)
    return t('deployments.decodeError')
  }
}

const selectLogText = (res: { data: string }) => decodeBase64Safe(res.data)

// Keep the complete text selectable, but let the browser skip layout for
// offscreen batches. Replacing a single 2 MiB text node forces a full reflow.
const LogText = memo(function LogText({ text }: { text: string }) {
  const blocks = []
  let start = 0
  let lines = 0
  for (let end = text.indexOf('\n'); end !== -1; end = text.indexOf('\n', end + 1)) {
    lines++
    if (lines < 64 && end - start < 16384) continue
    blocks.push(
      <span
        key={blocks.length}
        style={{
          display: 'block',
          contentVisibility: 'auto',
          containIntrinsicBlockSize: `${lines}lh`,
        }}
      >
        {text.slice(start, end + 1)}
      </span>
    )
    start = end + 1
    lines = 0
  }
  return (
    <>
      {blocks}
      {text.slice(start)}
    </>
  )
})

interface LogCardProps {
  namespacedName: PodNamespacedName
  selectedContainer: ContainerInfo
}

export function LogCard(props: LogCardProps) {
  const {
    namespacedName: { namespace, name },
    selectedContainer,
  } = props
  return <ContainerLog key={[namespace, name, selectedContainer.name].join('/')} {...props} />
}

function ContainerLog({ namespacedName, selectedContainer }: LogCardProps) {
  const { namespace, name: pod } = namespacedName
  const container = selectedContainer.name
  const queryClient = useQueryClient()
  const [tailLines, setTailLines] = useState(DEFAULT_TAIL_LINES)
  const [timestamps, setTimestamps] = useState(false)
  const [copied, setCopied] = useState(false)
  const [, copy] = useCopyToClipboard()
  const refRoot = useRef<HTMLDivElement | null>(null)
  // usehooks-ts expects a RefObject<HTMLElement>, cast is safe for HTMLDivElement
  const { width = 0, height = 0 } = useResizeObserver({
    ref: refRoot as React.RefObject<HTMLElement>,
  })
  const scrollViewportRef = useRef<HTMLDivElement>(null)

  const [streaming, setStreaming] = useState(false)
  const [streamedText, setStreamedText] = useState<string | null>(null)
  const [pausedText, setPausedText] = useState<string | null>(null)

  const { data: logText, isLoading } = useQuery({
    queryKey: ['logtext', namespace, pod, container, 'log', tailLines, timestamps],
    queryFn: () =>
      apiGetPodContainerLog(namespace, pod, container, {
        tailLines,
        timestamps,
        follow: false,
        previous: false,
      }),
    select: selectLogText,
    enabled:
      !streaming &&
      streamedText === null &&
      !selectedContainer.state.waiting &&
      !!namespace &&
      !!pod &&
      !!container &&
      !!tailLines,
  })

  const { mutate: downloadAllLog } = useMutation({
    mutationFn: () =>
      apiGetPodContainerLog(namespace, pod, container, {
        timestamps,
        follow: false,
        previous: false,
      }),
    onSuccess: (res) => {
      const fullLogText = decodeBase64Safe(res.data)
      const blob = new Blob([fullLogText], {
        type: 'text/plain;charset=utf-8',
      })
      const filename = container || 'log'
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = filename
      a.click()
      window.setTimeout(() => URL.revokeObjectURL(url), 1000)
    },
  })

  const content = pausedText ?? streamedText ?? logText
  const showingStream = streamedText !== null
  const paused = pausedText !== null

  // Scroll after React commits the text. A pending frame is cancelled on pause or unmount.
  useEffect(() => {
    if (paused || content === undefined || (!showingStream && tailLines !== DEFAULT_TAIL_LINES))
      return
    const frame = requestAnimationFrame(() => {
      const viewport = scrollViewportRef.current
      if (viewport) viewport.scrollTop = viewport.scrollHeight
    })
    return () => cancelAnimationFrame(frame)
  }, [content, paused, showingStream, tailLines])

  useEffect(() => {
    if (!streaming) return
    const controller = new AbortController()
    const { signal } = controller
    const follow = async () => {
      const url = buildLogStreamUrl(namespace, pod, container, { timestamps, tailLines })
      const response = await apiClient.get(url, {
        headers: { Accept: 'application/octet-stream' },
        signal,
        timeout: false,
      })
      if (signal.aborted) {
        void response.body?.cancel().catch(() => {})
        return
      }
      if (!response.body) throw new Error(t('deployments.streamError'))
      toast.info(t('deployments.streamReady'))
      let warned = false
      await readLogStream(response.body.getReader(), signal, setStreamedText, (error) => {
        if (warned) return
        warned = true
        logger.error('Log frame decoding failed', error)
        toast.warning(t('deployments.decodeError'))
      })
    }
    void follow()
      .catch(async (error: unknown) => {
        if (signal.aborted) return
        if (error instanceof HTTPError) {
          const data = await error.response.json().catch(() => undefined)
          if (!signal.aborted) showErrorToast(Object.assign(error, { data }))
        } else if (!(error instanceof Error && error.name === 'AbortError')) {
          toast.error(t('deployments.streamError'))
        }
        if (!signal.aborted) setStreamedText(null)
      })
      .finally(() => {
        if (!signal.aborted) {
          setStreaming(false)
          setPausedText(null)
          setStreamedText((text) => text || null)
        }
      })
    return () => controller.abort()
  }, [streaming, namespace, pod, container, timestamps, tailLines])

  const changeStreaming = (active: boolean) => {
    setStreaming(active)
    setPausedText(null)
    setStreamedText(active ? '' : null)
    setCopied(false)
  }

  const copyCode = () => {
    if (!content) {
      toast.warning(t('deployments.noLog'))
      return
    }
    copy(content)
      .then((success) => {
        setCopied(success)
        if (!success) {
          toast.error(t('deployments.copyFailed'))
          return
        }
        toast.success(t('deployments.copied'))
      })
      .catch(() => {
        toast.error(t('deployments.copyFailed'))
      })
  }

  const handleDownload = () => {
    if (!content) {
      toast.warning(t('deployments.noLog'))
      return
    }
    downloadAllLog()
  }

  const handleRefresh = () => {
    changeStreaming(false)
    setTailLines(DEFAULT_TAIL_LINES)
    setTimestamps(false)
    void queryClient.invalidateQueries({
      queryKey: ['logtext', namespace, pod, container, 'log', DEFAULT_TAIL_LINES, false],
    })
  }

  const visibleLines = useMemo(() => {
    if (streaming || !content) return 0
    return content.split('\n').length - Number(content.endsWith('\n'))
  }, [content, streaming])

  const handleShowMore = () => {
    setStreamedText(null)
    setTailLines(visibleLines + DEFAULT_TAIL_LINES)
  }

  const handleToggleTimestamps = () => {
    changeStreaming(streaming)
    setTimestamps((previous) => !previous)
  }

  const handleToggleStreaming = () => {
    if (streaming) toast.info(t('deployments.streamEnd'))
    changeStreaming(!streaming)
  }

  return (
    <Card
      className="dark:bg-muted/30 bg-sidebar relative h-full overflow-hidden rounded-md p-1 md:col-span-2 xl:col-span-3 dark:border"
      ref={refRoot}
    >
      {!isLoading || streaming ? (
        <>
          <ScrollArea style={{ width, height }} viewportRef={scrollViewportRef}>
            <div>
              {visibleLines >= tailLines && (
                <div className="flex justify-center pt-5 select-none">
                  <Button size="sm" onClick={handleShowMore}>
                    {t('deployments.more')}
                  </Button>
                </div>
              )}
              <pre className="px-3 py-3 text-sm break-words whitespace-pre-wrap dark:text-blue-300">
                {showingStream && content ? <LogText text={content} /> : content}
              </pre>
            </div>
            <ScrollBar orientation="horizontal" />
          </ScrollArea>
          <ButtonGroup className="border-input bg-background text-foreground absolute top-5 right-5 rounded-md border">
            <TooltipButton
              tooltipContent={t('deployments.refresh')}
              onClick={handleRefresh}
              className="hover:text-primary border-0 border-r focus-visible:ring-0"
              variant="ghost"
              size="icon"
              title={t('deployments.refresh')}
            >
              <RefreshCcw className="size-4" />
            </TooltipButton>
            <TooltipButton
              onClick={handleToggleTimestamps}
              className="hover:text-primary border-0 border-r focus-visible:ring-0"
              variant="ghost"
              size="icon"
              tooltipContent={timestamps ? t('deployments.hideTime') : t('deployments.showTime')}
            >
              {timestamps ? (
                <CalendarOff className="size-4" />
              ) : (
                <CalendarArrowDown className="size-4" />
              )}
            </TooltipButton>
            <TooltipButton
              onClick={copyCode}
              className="hover:text-primary border-0 border-r focus-visible:ring-0"
              variant="ghost"
              size="icon"
              tooltipContent={t('deployments.copy')}
            >
              {copied ? <CopyCheckIcon className="size-4" /> : <CopyIcon className="size-4" />}
            </TooltipButton>
            <TooltipButton
              onClick={handleDownload}
              className="hover:text-primary border-0 border-r focus-visible:ring-0"
              variant="ghost"
              size="icon"
              tooltipContent={t('deployments.download')}
            >
              <DownloadIcon className="size-4" />
            </TooltipButton>
            <TooltipButton
              onClick={() => setPausedText(paused ? null : streamedText)}
              className="hover:text-primary border-0 border-r focus-visible:ring-0"
              variant="ghost"
              size="icon"
              tooltipContent={paused ? t('deployments.scroll') : t('deployments.stopScroll')}
              hidden={!streaming}
            >
              {paused ? <Play className="size-4" /> : <Pause className="size-4" />}
            </TooltipButton>
            <TooltipButton
              onClick={handleToggleStreaming}
              className="hover:text-primary border-0 focus-visible:ring-0"
              variant="ghost"
              size="icon"
              tooltipContent={streaming ? t('deployments.stopLog') : t('deployments.startLog')}
            >
              {streaming ? <Square className="size-4" /> : <PlayCircle className="size-4" />}
            </TooltipButton>
          </ButtonGroup>
        </>
      ) : (
        <LoadingCircleIcon />
      )}
    </Card>
  )
}

export default function LogDialog({ namespacedName, setNamespacedName }: PodContainerDialogProps) {
  return (
    <PodContainerDialog
      namespacedName={namespacedName}
      setNamespacedName={setNamespacedName}
      ActionComponent={LogCard}
      type="log"
    />
  )
}
