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

// 辅助函数：正确解码包含UTF-8字符的base64字符串
const decodeBase64ToUtf8 = (base64: string): string => {
  try {
    // 将base64转换为二进制字符串
    const binaryString = atob(base64)
    // 创建一个Uint8Array来存储二进制数据
    const bytes = new Uint8Array(binaryString.length)
    // 将二进制字符串的每个字符转换为其对应的字节值
    for (let i = 0; i < binaryString.length; i++) {
      bytes[i] = binaryString.charCodeAt(i)
    }
    // 使用TextDecoder将字节数组解码为UTF-8字符串
    return new TextDecoder('utf-8').decode(bytes)
  } catch (error) {
    logger.error('Base64解码失败:', error)
    throw new Error('invalid log encoding')
  }
}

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
  const queryClient = useQueryClient()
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
  const [streamedLogs, setStreamedLogs] = useState<string[]>([]) // 新增：存储流式日志
  const pauseAutoScroll = useRef(false)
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
    void queryClient.invalidateQueries({ queryKey: ['logtext', ...identity] })
  }

  // scroll to bottom when init
  useEffect(() => {
    if (tailLines === DEFAULT_TAIL_LINES) {
      scrollLogToEnd(logAreaRef.current)
    }
  }, [logText, tailLines])

  useEffect(() => {
    if (streaming && !pauseAutoScroll.current) scrollLogToEnd(logAreaRef.current)
  }, [streamedLogs, streaming])

  const showMore = useMemo(() => {
    if (logText) {
      const lines = logText.split('\n').length
      return lines > tailLines
    }
    return false
  }, [logText, tailLines])

  const handleShowMore = () => {
    setTailLines((prev) => prev + DEFAULT_TAIL_LINES)
  }

  // 添加启动和停止流式日志的函数
  const startStreaming = async () => {
    if (streamAbortController.current) {
      stopStreaming()
    }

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

      setStreamedLogs([])
      setStreaming(true)
      toast.info(t('podLogs.liveConnected'))

      // 读取流数据
      const decoder = new TextDecoder()
      let buffer = '' // 用于处理不完整的行

      while (true) {
        const { done, value } = await reader.read()

        if (done || abortController.signal.aborted) {
          break
        }

        // 解码数据并添加到缓冲区
        buffer += decoder.decode(value, { stream: true })

        // 按行分割数据
        const lines = buffer.split('\n')
        // 保留最后一个可能不完整的行
        buffer = lines.pop() || ''

        // 处理完整的行
        for (const line of lines) {
          if (line.trim()) {
            try {
              // 后端发送的是 base64 编码的数据，直接解码
              const logLine = decodeBase64ToUtf8(line.trim())
              setStreamedLogs((prev) => [...prev, logLine])
            } catch (error) {
              logger.error('处理流式日志失败:', error, 'Line:', line)
            }
          }
        }
      }

      // 处理最后可能剩余的数据
      if (buffer.trim()) {
        try {
          const logLine = decodeBase64ToUtf8(buffer.trim())
          setStreamedLogs((prev) => [...prev, logLine])
        } catch (error) {
          logger.error('处理最后一行日志失败:', error)
        }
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
    setStreamedLogs([]) // 清空之前的日志
    pauseAutoScroll.current = false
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
                  <Button size="sm" onClick={handleShowMore}>
                    {t('podLogs.showMore')}
                  </Button>
                </div>
              )}
              <pre className="px-3 py-3 text-sm break-words whitespace-pre-wrap dark:text-blue-300">
                {streaming
                  ? displayLog(streamedLogs.join(''))
                  : (logText && displayLog(logText)) ||
                    (logQuery.error?.message ??
                      t(selectedContainer.state.waiting ? 'podLogs.waiting' : 'podLogs.empty'))}
              </pre>
            </div>
            <ScrollBar orientation="horizontal" />
          </ScrollArea>
          <ButtonGroup className="border-input bg-background text-foreground absolute top-5 right-5 rounded-md border">
            <TooltipButton
              tooltipContent={t('common.refresh')}
              onClick={handleRefresh}
              className="hover:text-primary border-0 border-r focus-visible:ring-0"
              variant="ghost"
              size="icon"
              title={t('common.refresh')}
            >
              <RefreshCcw className="size-4" />
            </TooltipButton>
            <TooltipButton
              onClick={() => setTimestamps((prev) => !prev)}
              className="hover:text-primary border-0 border-r focus-visible:ring-0"
              variant="ghost"
              size="icon"
              tooltipContent={
                timestamps ? t('podLogs.hideTimestamps') : t('podLogs.showTimestamps')
              }
            >
              {timestamps ? (
                <CalendarOff className="size-4" />
              ) : (
                <CalendarArrowDown className="size-4" />
              )}
            </TooltipButton>
            {restarted && !selectedContainer.state.waiting && (
              <TooltipButton
                onClick={() => {
                  if (streamAbortController.current) stopStreaming()
                  setShowPrevious((value) => !value)
                }}
                aria-pressed={previous}
                className="border-0 border-r"
                variant="ghost"
                size="sm"
                tooltipContent={t(previous ? 'podLogs.current' : 'podLogs.previous')}
              >
                {t(previous ? 'podLogs.current' : 'podLogs.previous')}
              </TooltipButton>
            )}
            <TooltipButton
              onClick={copyCode}
              className="hover:text-primary border-0 border-r focus-visible:ring-0"
              variant="ghost"
              size="icon"
              tooltipContent={t('podLogs.copy')}
            >
              {copied ? <CopyCheckIcon className="size-4" /> : <CopyIcon className="size-4" />}
            </TooltipButton>
            <TooltipButton
              onClick={handleDownload}
              className="hover:text-primary border-0 border-r focus-visible:ring-0"
              variant="ghost"
              size="icon"
              tooltipContent={t('podLogs.download')}
            >
              <DownloadIcon className="size-4" />
            </TooltipButton>
            <TooltipButton
              onClick={() => {
                pauseAutoScroll.current = !pauseAutoScroll.current
                setStreamingPaused(pauseAutoScroll.current)
              }}
              className="hover:text-primary border-0 border-r focus-visible:ring-0"
              variant="ghost"
              size="icon"
              tooltipContent={
                streamingPaused ? t('podLogs.resumeScroll') : t('podLogs.pauseScroll')
              }
              hidden={!streaming}
            >
              {streamingPaused ? <Play className="size-4" /> : <Pause className="size-4" />}
            </TooltipButton>
            <TooltipButton
              onClick={() => (streaming ? stopStreaming() : startStreaming())}
              className="hover:text-primary border-0 focus-visible:ring-0"
              variant="ghost"
              size="icon"
              tooltipContent={streaming ? t('podLogs.stopLive') : t('podLogs.startLive')}
              aria-label={streaming ? t('podLogs.stopLive') : t('podLogs.startLive')}
              disabled={previous || !!selectedContainer.state.waiting}
            >
              {streaming ? (
                <Square className="size-4" /> // 停止图标
              ) : (
                <PlayCircle className="size-4" /> // 播放图标
              )}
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
