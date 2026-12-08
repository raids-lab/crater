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
import { cn } from '@/lib/utils'

import { LogCard } from './log-dialog'
import {
  ContainerSelect,
  PodContainerLoadState,
  PodNamespacedName,
  TableCellForm,
} from './pod-container-dialog'
import { usePodContainerSelection } from './use-pod-container-selection'

export default function DetailPageLog({
  namespacedName,
  children,
  appendInfos,
  watchStartup = true,
}: {
  namespacedName?: PodNamespacedName
  children?: React.ReactNode
  watchStartup?: boolean
  appendInfos?: {
    title: string
    content: React.ReactNode
  }[]
}) {
  const { namespace, name: podName } = namespacedName ?? {}
  const { containers, selectedContainer, setSelectedContainer, error, isFetching, refetch } =
    usePodContainerSelection(namespace, podName, { watchStartup })

  return (
    <>
      {!containers || !selectedContainer ? (
        <PodContainerLoadState
          className="h-[calc(100vh_-_300px)]"
          error={error}
          isFetching={isFetching}
          onRefresh={namespace && podName ? () => void refetch() : undefined}
        />
      ) : (
        <div className="grid h-[calc(100vh_-_300px)] w-full gap-6 md:grid-cols-3 xl:grid-cols-4">
          {namespacedName && selectedContainer && (
            <LogCard
              namespacedName={namespacedName}
              selectedContainer={selectedContainer}
              watchStartup={watchStartup}
              containerError={error}
            />
          )}
          <div className="space-y-4">
            {children ?? (
              <ContainerSelect
                currentContainer={selectedContainer}
                setCurrentContainer={setSelectedContainer}
                containers={containers}
              />
            )}
            <fieldset
              className={cn(
                'border-input hidden h-[calc(100vh_-374px)] max-h-full gap-6 overflow-y-auto rounded-lg border p-4 shadow-xs md:grid',
                {
                  'h-[calc(100vh_-350px)]': !!children,
                }
              )}
            >
              <legend className="-ml-1 px-2 text-sm font-medium">
                {selectedContainer.isInitContainer ? '初始化容器' : '容器信息'}
              </legend>
              <TableCellForm
                namespace={namespace}
                podName={podName}
                selectedContainer={selectedContainer}
                appendInfos={appendInfos}
              />
            </fieldset>
          </div>
        </div>
      )}
    </>
  )
}
