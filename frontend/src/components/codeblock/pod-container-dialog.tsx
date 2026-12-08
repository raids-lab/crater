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
// Reference: https://github.com/kubesphere/console/blob/master/packages/shared/src/stores/pod.ts#L187
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'

import type { PodNamespacedName } from '@/services/query/pod'

import useNamespacedState from '@/hooks/use-namespaced-state'

import TipBadge from '../badge/tip-badge'
import { type PodContainerActionProps, PodContainerPanel } from './pod-container-panel'

export type { PodNamespacedName } from '@/services/query/pod'

export type NamespacedName = PodNamespacedName | undefined

export interface PodContainerDialogProps {
  namespacedName: NamespacedName
  setNamespacedName: (namespacedName: NamespacedName) => void
}

export interface PodIngressDialogProps {
  namespacedName: NamespacedName
  setNamespacedName: (namespacedName: NamespacedName) => void
  userName: string
  jobType?: string
}

export function PodContainerDialog({
  // props
  namespacedName,
  setNamespacedName,
  ActionComponent,
  type,
  terminal = false,
}: PodContainerDialogProps & {
  ActionComponent: React.ComponentType<PodContainerActionProps>
  type: 'shell' | 'log'
  terminal?: boolean
}) {
  const [isOpen, setIsOpen] = useNamespacedState(namespacedName, setNamespacedName)

  return (
    <Dialog open={isOpen} onOpenChange={setIsOpen} modal={true}>
      <DialogContent
        className="h-[calc(100vh_-2rem)] w-[calc(100vw_-2rem)] max-w-[calc(100vw_-2rem)] gap-5 sm:h-[calc(100vh_-104px)] sm:w-[calc(100vw_-104px)] sm:max-w-full"
        onOpenAutoFocus={(e) => e.preventDefault()}
        onEscapeKeyDown={(e) => {
          // 当类型为 shell 时，阻止 ESC 关闭对话框
          if (type === 'shell') {
            e.preventDefault()
          }
        }}
      >
        <DialogHeader>
          <DialogTitle className="flex flex-row items-center gap-1.5 font-semibold">
            <span className="font-mono">{namespacedName?.name}</span>
            <TipBadge title={type} className="uppercase" />
          </DialogTitle>
        </DialogHeader>
        <PodContainerPanel
          namespacedName={namespacedName}
          ActionComponent={ActionComponent}
          type={type}
          terminal={terminal}
          className="h-[calc(100vh_-190px)]"
          infoClassName="h-[calc(100vh_-264px)]"
        />
      </DialogContent>
    </Dialog>
  )
}
