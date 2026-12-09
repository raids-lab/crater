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
import type { PodNamespacedName } from '@/services/query/pod'

import { LogCard } from './log-dialog'
import { PodContainerPanel } from './pod-container-dialog'

export default function DetailPageLog({
  namespacedName,
  children,
  appendInfos,
  terminal,
}: {
  namespacedName?: PodNamespacedName
  children?: React.ReactNode
  terminal?: boolean
  appendInfos?: React.ComponentProps<typeof PodContainerPanel>['appendInfos']
}) {
  return (
    <PodContainerPanel
      namespacedName={namespacedName}
      ActionComponent={LogCard}
      terminal={terminal}
      appendInfos={appendInfos}
      className="h-[calc(100vh_-_300px)]"
      infoClassName={children ? 'h-[calc(100vh_-350px)]' : 'h-[calc(100vh_-374px)]'}
    >
      {children}
    </PodContainerPanel>
  )
}
