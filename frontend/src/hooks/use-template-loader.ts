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
import { useEffect, useMemo, useRef, useState } from 'react'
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

interface TemplateLoaderOptions<T extends FieldValues> {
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
  /** Search Params */
  searchParams: PublishSearch
}

interface ImageTemplateLoaderOptions<T extends FieldValues> {
  /** The form object to populate */
  form: UseFormReturn<T>
  /** Metadata configuration for import/export */
  metadata: MetadataFormType
  /** Optional UI state updaters for accordions, tabs, etc. */
  uiStateUpdaters?: UIStateUpdater<T>[]
  /** Optional callback when template loaded successfully */
  onSuccess?: (data: T) => void
  /** Required ImagePackName */
  imagePackName: string
  /** Required set ImagePackName func */
  setImagePackName: (imagePackName: string) => void
  /** Optional additional data processing */
  dataProcessor?: (data: T) => T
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
  const sameScope = () =>
    active.current === request &&
    store.get(atomUserInfo)?.id === request.userId &&
    store.get(atomUserContext)?.queue === request.account

  useEffect(() => {
    if (!hasSource) {
      if (previouslyLoadedSource.current) form.reset(initialValues.current)
      previouslyLoadedSource.current = false
      return
    }
    previouslyLoadedSource.current = true
    let current = true
    const isCurrent = () =>
      current &&
      active.current === request &&
      store.get(atomUserInfo)?.id === request.userId &&
      store.get(atomUserContext)?.queue === request.account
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
        const { metadata, dataProcessor, uiStateUpdaters, onSuccess } = loader.current
        const data = importFromJsonString<T>(metadata, json)
        const values = dataProcessor ? dataProcessor(data) : data
        form.reset(values)
        uiStateUpdaters?.forEach(({ condition, setter, value }) => {
          if (condition(values)) setter(value)
        })
        onSuccess?.(values)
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
  }, [form, hasSource, request, store])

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

export function useImageTemplateLoader<T extends FieldValues>({
  form,
  metadata,
  uiStateUpdaters = [],
  onSuccess,
  imagePackName,
  setImagePackName,
}: ImageTemplateLoaderOptions<T>) {
  const { mutate: loadImageTemplate } = useMutation({
    mutationFn: (imagePackName: string) => apiUserGetImageTemplate(imagePackName),
    onSuccess: (response) => {
      try {
        // Import the template data
        const kanikoInfo = importFromJsonString<T>(metadata, response.data)

        // Reset the form with the loaded data
        form.reset(kanikoInfo)
        // toast.success(JSON.stringify(kanikoInfo));
        // Update UI states based on the loaded data
        uiStateUpdaters.forEach(({ condition, setter, value }) => {
          if (condition(kanikoInfo)) {
            setter(value)
          }
        })

        // Call the success callback
        if (onSuccess) {
          onSuccess(kanikoInfo)
        }

        // toast.success(`已加载镜像 ${imagePackName} 的模板配置`);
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
