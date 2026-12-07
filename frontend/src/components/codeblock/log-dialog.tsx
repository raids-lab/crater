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
  RefreshCcw,
} from 'lucide-react'
import { Pause, Play, PlayCircle, Square } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { useResizeObserver } from 'usehooks-ts'
import { useCopyToClipboard } from 'usehooks-ts'

import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { ScrollArea, ScrollBar } from '@/components/ui/scroll-area'

import {
  ContainerInfo,
  type PodContainerLogQueryReq,
  apiGetPodContainerLog,
} from '@/services/api/tool'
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

export function LogCard({
  namespacedName,
  selectedContainer,
  source,
}: {
  namespacedName: PodNamespacedName
  selectedContainer: ContainerInfo
  source?: PodLogSource
}) {
  const { t } = useTranslation()
  const [tailLines, setTailLines] = useState(DEFAULT_TAIL_LINES)
  const [timestamps, setTimestamps] = useState(false)
  const [showPrevious, setShowPrevious] = useState(false)
  const [copied, setCopied] = useState(false)
  const [, copy] = useCopyToClipboard()
  const refRoot = useRef<HTMLDivElement | null>(null)
  // usehooks-ts expects a RefObject<HTMLElement>, cast is safe for HTMLDivElement
  const { width = 0, height = 0 } = useResizeObserver({
    ref: refRoot as React.RefObject<HTMLElement>,
  })
  const logAreaRef = useRef<HTMLDivElement>(null)

  const [streaming, setStreaming] = useState(false) // 新增：控制是否处于流式模式
  const [streamingPaused, setStreamingPaused] = useState(false) // 新增：控制流是否暂停
  const [streamedLogs, setStreamedLogs] = useState('')
  const streamAbortController = useRef<AbortController | null>(null) // 新增：用于取消 fetch 请求

  const logPath = source
    ? `${source.path}/containers/${encodeURIComponent(selectedContainer.name)}/log`
    : `namespaces/${namespacedName.namespace}/pods/${namespacedName.name}/containers/${selectedContainer.name}/log`
  const identity = source
    ? [...source.queryScope, source.path, source.uid]
    : [namespacedName.namespace, namespacedName.name]
  const restarted = selectedContainer.restartCount > 0
  const previous = restarted && (!!selectedContainer.state.waiting || showPrevious)
  const fetchLog = (options: PodContainerLogQueryReq) =>
    source
      ? apiV1Get<IResponse<string>>(logPath, { searchParams: { uid: source.uid, ...options } })
      : apiGetPodContainerLog(
          namespacedName.namespace,
          namespacedName.name,
          selectedContainer.name,
          options
        )
  const logQuery = useQuery({
    queryKey: [
      'logtext',
      ...identity,
      selectedContainer.name,
      'log',
      tailLines,
      timestamps,
      previous,
    ],
    queryFn: () =>
      fetchLog({
        tailLines: tailLines,
        timestamps: timestamps,
        follow: false,
        previous,
      }),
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
      !!selectedContainer?.name &&
      !!tailLines,
  })
  const { data: logText, refetch } = logQuery

  const { mutate: downloadAllLog } = useMutation({
    mutationFn: () =>
      fetchLog({
        timestamps: timestamps,
        follow: false,
        previous,
      }),
    onError: showErrorToast,
    onSuccess: (res) => {
      // 使用改进的方法解码base64字符串为UTF-8文本
      const logText = decodeBase64ToUtf8(res.data)
      const blob = new Blob([logText], {
        type: 'text/plain;charset=utf-8',
      })
      const filename = selectedContainer?.name ?? 'log'
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = filename
      a.click()
      URL.revokeObjectURL(url)
    },
  })

  const copyCode = () => {
    if (!logText) {
      toast.warning(t('podLogs.empty'))
      return
    }
    copy(logText)
      .then(() => {
        setCopied(true)
        toast.success(t('podLogs.copied'))
      })
      .catch(() => {
        toast.error(t('podLogs.copyFailed'))
      })
  }

  const handleDownload = () => {
    if (!logText) {
      toast.warning(t('podLogs.empty'))
      return
    }
    downloadAllLog()
  }

  const handleRefresh = () => {
    setTailLines(DEFAULT_TAIL_LINES)
    setCopied(false)
    setTimestamps(false)
    if (tailLines === DEFAULT_TAIL_LINES && !timestamps) void refetch()
  }

  // scroll to bottom when init
  useEffect(() => {
    if (tailLines === DEFAULT_TAIL_LINES) {
      scrollLogToEnd(logAreaRef.current)
    }
  }, [logText, tailLines])

  useEffect(() => {
    if (streaming && !streamingPaused) scrollLogToEnd(logAreaRef.current)
  }, [streamedLogs, streaming, streamingPaused])

  const showMore = useMemo(
    () => !!logText && logText.split('\n').length > tailLines,
    [logText, tailLines]
  )

  const startStreaming = async () => {
    if (streamAbortController.current) return

    const abortController = new AbortController()
    try {
      streamAbortController.current = abortController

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

      if (!response.ok) {
        throw new Error(`HTTP ${response.status}: ${response.statusText}`)
      }

      const reader = response.body?.getReader()
      if (!reader) {
        throw new Error(t('podLogs.streamMissing'))
      }

      setStreamedLogs('')
      setStreaming(true)
      toast.info(t('podLogs.liveConnected'))

      const text = new TextDecoder()
      let remainder = ''
      for (;;) {
        const { done, value } = await reader.read()
        if (abortController.signal.aborted) break
        const lines = (remainder + text.decode(value, { stream: !done })).split('\n')
        remainder = done ? '' : (lines.pop() ?? '')
        const decoded = lines
          .flatMap((line) => {
            if (!line.trim()) return []
            try {
              return [decodeBase64ToUtf8(line.trim())]
            } catch (error) {
              logger.error('处理流式日志失败:', error)
              return []
            }
          })
          .join('')
        if (decoded) setStreamedLogs((current) => current + decoded)
        if (done) break
      }
    } catch (error) {
      if (!abortController.signal.aborted) {
        showErrorToast(error)
        void refetch()
      }
    } finally {
      if (streamAbortController.current === abortController) {
        setStreaming(false)
        streamAbortController.current = null
      }
    }
  }

  const stopStreaming = () => {
    if (streamAbortController.current) {
      streamAbortController.current.abort()
      streamAbortController.current = null
      toast.info(t('podLogs.liveStopped'))
    }
    setStreaming(false)
    setStreamedLogs('')
    setStreamingPaused(false)
  }

  // 组件卸载时清理资源
  useEffect(() => {
    return () => {
      streamAbortController.current?.abort()
    }
  }, [])

  return (
    <Card
      className="dark:bg-muted/30 bg-sidebar relative h-full overflow-hidden rounded-md p-1 md:col-span-2 xl:col-span-3 dark:border"
      ref={refRoot}
    >
      {!logQuery.isLoading ? (
        <>
          <ScrollArea style={{ width, height }}>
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
              <pre className="px-3 py-3 text-sm break-words whitespace-pre-wrap dark:text-blue-300">
                {streaming
                  ? displayLog(streamedLogs)
                  : (logText && displayLog(logText)) ||
                    (logQuery.error?.message ??
                      t(selectedContainer.state.waiting ? 'podLogs.waiting' : 'podLogs.empty'))}
              </pre>
            </div>
            <ScrollBar orientation="horizontal" />
          </ScrollArea>
          <ButtonGroup className="border-input bg-background text-foreground absolute top-5 right-5 rounded-md border">
            {[
              {
                key: 'refresh',
                label: t('common.refresh'),
                onClick: handleRefresh,
                icon: RefreshCcw,
              },
              {
                key: 'timestamps',
                label: t(timestamps ? 'podLogs.hideTimestamps' : 'podLogs.showTimestamps'),
                onClick: () => setTimestamps((value) => !value),
                icon: timestamps ? CalendarOff : CalendarArrowDown,
              },
              ...(restarted && !selectedContainer.state.waiting
                ? [
                    {
                      key: 'previous',
                      label: t(previous ? 'podLogs.current' : 'podLogs.previous'),
                      pressed: previous,
                      onClick: () => {
                        if (streamAbortController.current) stopStreaming()
                        setShowPrevious((value) => !value)
                      },
                    },
                  ]
                : []),
              {
                key: 'copy',
                label: t('podLogs.copy'),
                onClick: copyCode,
                icon: copied ? CopyCheckIcon : CopyIcon,
              },
              {
                key: 'download',
                label: t('podLogs.download'),
                onClick: handleDownload,
                icon: DownloadIcon,
              },
              ...(streaming
                ? [
                    {
                      key: 'pause',
                      label: t(streamingPaused ? 'podLogs.resumeScroll' : 'podLogs.pauseScroll'),
                      onClick: () => setStreamingPaused((value) => !value),
                      icon: streamingPaused ? Play : Pause,
                    },
                  ]
                : []),
              {
                key: 'live',
                label: t(streaming ? 'podLogs.stopLive' : 'podLogs.startLive'),
                icon: streaming ? Square : PlayCircle,
                onClick: streaming ? stopStreaming : startStreaming,
                disabled: previous || !!selectedContainer.state.waiting,
              },
            ].map(({ key, label, icon: Icon, pressed, disabled, onClick }) => (
              <TooltipButton
                key={key}
                tooltipContent={label}
                aria-label={label}
                title={label}
                variant="ghost"
                size={Icon ? 'icon' : 'sm'}
                aria-pressed={pressed}
                disabled={disabled}
                className="hover:text-primary border-0 border-r last:border-r-0 focus-visible:ring-0"
                onClick={onClick}
              >
                {Icon ? <Icon className="size-4" /> : label}
              </TooltipButton>
            ))}
          </ButtonGroup>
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
