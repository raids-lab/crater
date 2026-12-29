// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { ChevronDownIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuPortal,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'

const operationTypeGroups = [
  {
    labelKey: 'operationLog.typeGroups.users',
    types: ['ApproveUser', 'AutoActivateUser', 'UpdateUserApprovalConfig', 'restore_user'],
  },
  {
    labelKey: 'operationLog.typeGroups.jobs',
    types: ['AdminJobExec', 'DeleteJob', 'UpdateVPA'],
  },
  {
    labelKey: 'operationLog.typeGroups.nodes',
    types: [
      'SetExclusive',
      'CancelExclusive',
      'SetUnschedulable',
      'CancelUnschedulable',
      'DrainNode',
    ],
  },
  {
    labelKey: 'operationLog.typeGroups.agent',
    types: ['UpdateLLMConfig', 'ResetLLMConfig', 'UpdateAgentExecutionPolicy'],
  },
  {
    labelKey: 'operationLog.typeGroups.approvalOrders',
    types: ['SubmitApprovalOrder', 'EditApprovalOrder', 'WithdrawApprovalOrder'],
  },
  {
    labelKey: 'operationLog.typeGroups.notices',
    types: ['PublishNotice', 'UpdateNotice', 'WithdrawNotice'],
  },
  {
    labelKey: 'idleData.title',
    types: ['DataReclaim'],
  },
] as const

interface OperationTypeFilterProps {
  value: string
  labels: Record<string, string>
  onValueChange: (value: string) => void
}

export function OperationTypeFilter({ value, labels, onValueChange }: OperationTypeFilterProps) {
  const { t } = useTranslation()
  const allTypes = t('operationLog.filters.allTypes')

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="outline"
          className="h-9 w-full justify-between font-normal"
          aria-label={t('operationLog.column.type')}
        >
          <span className="truncate">{value === 'all' ? allTypes : (labels[value] ?? value)}</span>
          <ChevronDownIcon className="size-4 shrink-0 opacity-50" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        align="start"
        className="w-44 sm:w-(--radix-dropdown-menu-trigger-width)"
      >
        <DropdownMenuRadioGroup value={value} onValueChange={onValueChange}>
          <DropdownMenuRadioItem value="all">{allTypes}</DropdownMenuRadioItem>
          {operationTypeGroups.map((group) => (
            <DropdownMenuSub key={group.labelKey}>
              <DropdownMenuSubTrigger className="pl-8">{t(group.labelKey)}</DropdownMenuSubTrigger>
              <DropdownMenuPortal>
                <DropdownMenuSubContent
                  collisionPadding={8}
                  className="max-h-(--radix-dropdown-menu-content-available-height) max-w-(--radix-dropdown-menu-content-available-width) min-w-[min(11rem,var(--radix-dropdown-menu-content-available-width))] overflow-y-auto"
                >
                  {group.types.map((type) => (
                    <DropdownMenuRadioItem key={type} value={type}>
                      {labels[type] ?? type}
                    </DropdownMenuRadioItem>
                  ))}
                </DropdownMenuSubContent>
              </DropdownMenuPortal>
            </DropdownMenuSub>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
