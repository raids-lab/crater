/**
 * Copyright 2026 The Crater Project Team, RAIDS-Lab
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
import i18n from '@/i18n'
import type { FieldPath, FieldValues, UseFormReturn } from 'react-hook-form'
import { toast } from 'sonner'

import { handleApiErrorByCode } from '@/services/client'
import { ERROR_RESOURCE_ALREADY_EXISTS } from '@/services/error_code'

import { showErrorToast } from '@/utils/toast'

export function handleImageBuildSubmitError<T extends FieldValues>(
  error: unknown,
  form: UseFormReturn<T>,
  imageTagPath: FieldPath<T>
) {
  const handled = handleApiErrorByCode(error, {
    [ERROR_RESOURCE_ALREADY_EXISTS]: (errorResponse) => {
      const fieldMessage = i18n.t('imageBuild.errors.nameTagConflictField')
      form.setError(imageTagPath, {
        type: 'server',
        message: fieldMessage,
      })
      toast.error(i18n.t('imageBuild.errors.nameTagConflictTitle'), {
        description: errorResponse.msg || fieldMessage,
      })
    },
  })

  if (!handled) {
    showErrorToast(error)
  }
}

export function handleImageUploadSubmitError<T extends FieldValues>(
  error: unknown,
  form: UseFormReturn<T>,
  imageLinkPath: FieldPath<T>
) {
  const handled = handleApiErrorByCode(error, {
    [ERROR_RESOURCE_ALREADY_EXISTS]: (errorResponse) => {
      const fieldMessage = i18n.t('imageUpload.errors.builtImageConflictField')
      form.setError(imageLinkPath, {
        type: 'server',
        message: fieldMessage,
      })
      toast.error(i18n.t('imageUpload.errors.builtImageConflictTitle'), {
        description: errorResponse.msg || fieldMessage,
      })
    },
  })

  if (!handled) {
    showErrorToast(error)
  }
}
