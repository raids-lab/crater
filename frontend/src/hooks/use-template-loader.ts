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
import { useMutation } from '@tanstack/react-query'
import { useAtomValue, useStore } from 'jotai'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { FieldValues, UseFormReturn } from 'react-hook-form'
import { toast } from 'sonner'

import { MetadataFormType } from '@/components/form/types'
import { PublishSearch } from '@/components/job/publish'

import { apiUserGetImageTemplate } from '@/services/api/imagepack'
import { getJobTemplate } from '@/services/api/jobtemplate'
import type { JobTemplate } from '@/services/api/jobtemplate'
import { apiJobTemplate } from '@/services/api/vcjob'

import { importFromJsonString } from '@/utils/form'
import { atomUserContext, atomUserInfo } from '@/utils/store'
import { showErrorToast } from '@/utils/toast'

export interface UIStateUpdater<T> {
  /** Condition to determine if this state should be updated */
  condition: (data: T) => boolean
  /** State setter function */
  setter: (value: boolean) => void
  /** Value to set if condition is true */
  value: boolean
}

interface TemplateFormOptions<T extends FieldValues> {
  /** The form object to populate */
  form: UseFormReturn<T>
  /** Metadata configuration for import/export */
  metadata: MetadataFormType
  /** Optional UI state updaters for accordions, tabs, etc. */
  uiStateUpdaters?: UIStateUpdater<T>[]
  /** Optional callback when template loaded successfully */
  onSuccess?: (data: T) => void
  /** Optional additional data processing */
  dataProcessor?: (data: T) => T
}

interface TemplateLoaderOptions<T extends FieldValues> extends TemplateFormOptions<T> {
  searchParams: PublishSearch
}

interface ImageTemplateLoaderOptions<T extends FieldValues> extends TemplateFormOptions<T> {
  imagePackName: string
  setImagePackName: (imagePackName: string) => void
}

function applyTemplate<T extends FieldValues>(options: TemplateFormOptions<T>, json: string) {
  const data = importFromJsonString<T>(options.metadata, json)
  const values = options.dataProcessor ? options.dataProcessor(data) : data
  options.form.reset(values)
  options.uiStateUpdaters?.forEach(({ condition, setter, value }) => {
    if (condition(values)) setter(value)
  })
  options.onSuccess?.(values)
  return values
}

interface TemplateRequest {
  id: string
  fromJob?: string
  fromTemplate?: number
  username?: string
  userId?: number
  account?: string
}

interface LoadedTemplate<T> {
  request: TemplateRequest
  values?: T
  templateData?: JobTemplate
  status: 'ready' | 'error'
}

export function useTemplateLoader<T extends FieldValues>(options: TemplateLoaderOptions<T>) {
  const {
    form,
    searchParams: { fromJob, fromTemplate },
  } = options
  const username = useAtomValue(atomUserInfo)?.name
  const userId = useAtomValue(atomUserInfo)?.id
  const account = useAtomValue(atomUserContext)?.queue
  const store = useStore()
  const [attempt, setAttempt] = useState(0)
  const request = useMemo<TemplateRequest>(
    () => ({ id: crypto.randomUUID(), fromJob, fromTemplate, username, userId, account, attempt }),
    [fromJob, fromTemplate, username, userId, account, attempt]
  )
  const active = useRef(request)
  active.current = request
  const loader = useRef(options)
  loader.current = options
  const initialValues = useRef(form.getValues())
  const previouslyLoadedSource = useRef(false)
  const result = useRef<LoadedTemplate<T> | undefined>(undefined)
  const [state, setState] = useState<LoadedTemplate<T>>()
  const hasSource = Boolean(fromJob || fromTemplate)
  const sameScope = useCallback(
    () =>
      active.current === request &&
      store.get(atomUserInfo)?.id === request.userId &&
      store.get(atomUserContext)?.queue === request.account,
    [request, store]
  )

  useEffect(() => {
    if (!hasSource) {
      if (previouslyLoadedSource.current) form.reset(initialValues.current)
      previouslyLoadedSource.current = false
      return
    }
    previouslyLoadedSource.current = true
    let current = true
    const isCurrent = () => current && sameScope()
    const complete = (load: LoadedTemplate<T>) => {
      result.current = load
      setState(load)
    }
    const load = async () => {
      try {
        let templateData: JobTemplate | undefined
        let json: string
        if (request.fromJob) {
          json = (await apiJobTemplate(request.fromJob)).data
        } else {
          templateData = (await getJobTemplate(Number(request.fromTemplate))).data
          json = templateData.template
            .split('/home/${CRATER_USERNAME}')
            .join(`/home/${request.username}`)
        }
        if (!isCurrent()) return
        const values = applyTemplate(loader.current, json)
        complete({ request, values, templateData, status: 'ready' })
      } catch (error) {
        if (!isCurrent()) return
        complete({ request, status: 'error' })
        showErrorToast(error)
      }
    }
    void load()
    return () => {
      current = false
    }
  }, [form, hasSource, request, sameScope])

  return {
    fromJob,
    fromTemplate,
    requestId: request.id,
    status: !hasSource ? 'ready' : state?.request === request ? state.status : 'loading',
    templateData: hasSource && state?.request === request ? state.templateData : undefined,
    isReady: () =>
      sameScope() &&
      (hasSource
        ? result.current?.request === request && result.current.status === 'ready'
        : !previouslyLoadedSource.current),
    baseline: () => (result.current?.request === request ? result.current.values : undefined),
    retry: () => setAttempt((value) => value + 1),
  } as const
}

export function useImageTemplateLoader<T extends FieldValues>(
  options: ImageTemplateLoaderOptions<T>
) {
  const { form, imagePackName, setImagePackName } = options
  const { mutate: loadImageTemplate } = useMutation({
    mutationFn: (imagePackName: string) => apiUserGetImageTemplate(imagePackName),
    onSuccess: (response) => {
      try {
        applyTemplate(options, response.data)
      } catch (error) {
        showErrorToast(error)
      }
    },
    onError: () => {
      toast.error('获取镜像模板失败')
    },
  })

  useEffect(() => {
    if (imagePackName !== '') {
      loadImageTemplate(imagePackName)
    }

    return () => {
      setImagePackName('')
    }
  }, [form, imagePackName, loadImageTemplate, setImagePackName])
}
