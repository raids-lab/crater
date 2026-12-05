import { HTTPError } from 'ky'
import { Pause, Upload } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import type { FileUploadSession, LargeFileUpload } from '@/services/api/approvalorder'
import {
  finishUpload,
  getUploadState,
  hashUploadFile,
  keepUploadLease,
  pauseUpload,
  uploadFileChunk,
  waitForUploadSlot,
} from '@/services/api/resumable-upload'
import { ERROR_RESOURCE_ALREADY_EXISTS, ERROR_UPLOAD_STAGING_FULL } from '@/services/error_code'
import type { IErrorResponse } from '@/services/types'

import { LargeFileUploadSessionDetails } from './large-file-upload-details'

type TransferPhase = 'checking' | 'queued' | 'sending' | 'verifying'

export function LargeFileUploadTransfer({
  session,
  upload,
}: {
  session: FileUploadSession
  upload: LargeFileUpload
}) {
  const { t } = useTranslation()
  const input = useRef<HTMLInputElement>(null)
  const inFlight = useRef<AbortController | null>(null)
  const [latestSession, setLatestSession] = useState<FileUploadSession>()
  const [phase, setPhase] = useState<TransferPhase>()
  const [hashProgress, setHashProgress] = useState(0)
  const [message, setMessage] = useState<string>()
  const [pausing, setPausing] = useState(false)
  const currentSession = phase ? (latestSession ?? session) : session
  const retryVerification =
    currentSession.status === 'Waiting' && currentSession.confirmedBytes === upload.sizeBytes
  const phaseLabels = {
    checking: t('fileActions.largeUpload.checking', { progress: hashProgress }),
    queued: t('fileActions.largeUpload.uploadQueued'),
    sending: t('fileActions.largeUpload.sending'),
    verifying: t('fileActions.largeUpload.verifying'),
  }
  const inactiveStatus =
    currentSession.status === 'Uploading' ? t('fileActions.largeUpload.resumeReady') : undefined
  const statusLabel = phase ? phaseLabels[phase] : inactiveStatus

  useEffect(() => {
    return () => {
      inFlight.current?.abort()
      inFlight.current = null
    }
  }, [])

  async function pause() {
    inFlight.current?.abort()
    if (!phase || phase === 'checking') return
    setPausing(true)
    try {
      const { data } = await pauseUpload(session.id)
      setLatestSession(data)
    } catch {
      setMessage(t('fileActions.largeUpload.interrupted'))
    } finally {
      setPausing(false)
    }
  }

  async function transfer(file?: File) {
    if (inFlight.current || !upload.sha256) return
    setMessage(undefined)
    if (file && (file.name !== upload.fileName || file.size !== upload.sizeBytes)) {
      setMessage(t('fileActions.largeUpload.fileMismatch'))
      return
    }

    const controller = new AbortController()
    const { signal } = controller
    inFlight.current = controller
    setHashProgress(0)
    setPhase('checking')
    let stopHeartbeat: (() => void) | undefined
    let verifying = false
    try {
      let { data: progress } = await getUploadState(session.id, signal)
      setLatestSession(progress)
      if (progress.status === 'Completed' || progress.status === 'Verifying') return

      if (file && (await hashUploadFile(file, setHashProgress, signal)) !== upload.sha256) {
        setMessage(t('fileActions.largeUpload.fileMismatch'))
        return
      }

      progress = await waitForUploadSlot(session.id, signal, (state) => {
        setLatestSession(state)
        if (state.status === 'Queued') setPhase('queued')
      })
      if (progress.status === 'Completed' || progress.status === 'Verifying') return
      if (!file && progress.confirmedBytes !== upload.sizeBytes) {
        await pauseUpload(session.id)
        setMessage(t('fileActions.largeUpload.integrityFailed'))
        return
      }
      stopHeartbeat = keepUploadLease(session.id)
      setPhase('sending')
      while (file && progress.confirmedBytes < file.size) {
        const offset = progress.confirmedBytes
        const chunk = file.slice(offset, offset + progress.chunkSize)
        const { data } = await uploadFileChunk(session.id, offset, chunk, signal)
        if (!chunk.size || data.confirmedBytes !== offset + chunk.size) {
          throw new Error('Invalid confirmed upload offset')
        }
        progress = data
        setLatestSession(progress)
      }
      verifying = true
      setPhase('verifying')
      const { data: completed } = await finishUpload(session.id, signal)
      setLatestSession(completed)
    } catch (error) {
      if (!signal.aborted) {
        let errorKey = 'fileActions.largeUpload.interrupted'
        if (error instanceof HTTPError) {
          const status = error.response.status
          if (status === 429) errorKey = 'fileActions.largeUpload.busy'
          if (status === 400 && verifying) errorKey = 'fileActions.largeUpload.integrityFailed'
          if (status === 409) {
            const result: IErrorResponse | undefined = await error.response
              .clone()
              .json()
              .catch(() => undefined)
            if (result?.code === ERROR_RESOURCE_ALREADY_EXISTS) {
              errorKey = 'fileActions.largeUpload.destinationExists'
            } else if (result?.code === ERROR_UPLOAD_STAGING_FULL) {
              errorKey = 'fileActions.largeUpload.stagingFull'
            }
          }
        }
        setMessage(t(errorKey))
        const updated = await getUploadState(session.id, signal).catch(() => undefined)
        if (updated) setLatestSession(updated.data)
      }
    } finally {
      stopHeartbeat?.()
      if (inFlight.current === controller) {
        inFlight.current = null
        setPhase(undefined)
      }
    }
  }

  return (
    <div className="space-y-3">
      <LargeFileUploadSessionDetails
        session={currentSession}
        totalBytes={upload.sizeBytes}
        activity={statusLabel}
      />
      {currentSession.status !== 'Completed' &&
        currentSession.status !== 'Verifying' &&
        phase !== 'verifying' && (
          <>
            <p className="text-muted-foreground text-sm">
              {t(
                phase === 'queued'
                  ? 'fileActions.largeUpload.uploadQueueHint'
                  : upload.sha256
                    ? 'fileActions.largeUpload.resumeHint'
                    : 'fileActions.largeUpload.legacyNoHash'
              )}
            </p>
            {upload.sha256 && (
              <div>
                <input
                  ref={input}
                  type="file"
                  className="sr-only"
                  tabIndex={-1}
                  aria-label={t('fileActions.largeUpload.localFile')}
                  onChange={(event) => {
                    const file = event.currentTarget.files?.[0]
                    event.currentTarget.value = ''
                    if (file) void transfer(file)
                  }}
                />
                {phase ? (
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={pausing}
                    onClick={() => void pause()}
                  >
                    <Pause />
                    {t(
                      phase === 'queued'
                        ? 'fileActions.largeUpload.leaveQueue'
                        : 'fileActions.largeUpload.pause'
                    )}
                  </Button>
                ) : (
                  <Button
                    size="sm"
                    disabled={pausing}
                    onClick={() => (retryVerification ? void transfer() : input.current?.click())}
                  >
                    <Upload />
                    {t(
                      retryVerification
                        ? 'fileActions.largeUpload.retryVerification'
                        : currentSession.confirmedBytes > 0
                          ? 'fileActions.largeUpload.resume'
                          : 'fileActions.largeUpload.start'
                    )}
                  </Button>
                )}
              </div>
            )}
            {message && (
              <p role="alert" className="text-destructive text-sm">
                {message}
              </p>
            )}
          </>
        )}
    </div>
  )
}
