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
import type { ContainerInfo } from '@/services/api/tool'

import { LogCard, type PodLogSource } from './log-dialog'
import { PodContainerPanel, type PodContainerPanelProps } from './pod-container-dialog'

export default function DetailPageLog({
  source,
  ...props
}: Omit<PodContainerPanelProps, 'renderContainer' | 'suppliedContainers'> & {
  source?: PodLogSource & { containers: ContainerInfo[] }
}) {
  return (
    <PodContainerPanel
      {...props}
      suppliedContainers={source?.containers}
      renderContainer={({ namespacedName, selectedContainer }) => (
        <LogCard
          namespacedName={namespacedName}
          selectedContainer={selectedContainer}
          source={source}
        />
      )}
    />
  )
}
