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
// i18n-processed-v1.1.0
// Modified code
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { LinkIcon } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'

import { ApprovalOrderDataTable } from '@/components/approval-order/approval-order-data-table'
import { ApprovalOrderDraft } from '@/components/approval-order/approval-order-draft'
import {
  ApprovalOrderOperations,
  createViewOnlyConfig,
} from '@/components/approval-order/approval-order-operations'
import { CopyButton } from '@/components/button/copy-button'
import { buildRemoteQueryKey } from '@/components/query-table/remote-state'

import {
  type ApprovalOrder,
  apiGetApprovalOrderPage,
  isLiveUploadOrder,
} from '@/services/api/approvalorder'
import type { IPage } from '@/services/types'

import useRemoteTableState from '@/hooks/use-remote-table-state'

import {
  approvalOrderListDefaults,
  approvalOrderTableKeys,
  migrateApprovalOrderSorting,
} from '@/utils/approval-order-list'

export const Route = createFileRoute('/portal/more/orders/')({
  beforeLoad: () => migrateApprovalOrderSorting('portal'),
  component: RouteComponent,
  validateSearch: (search: Record<string, unknown>): { requestLock?: boolean } => ({
    requestLock: search.requestLock === true ? true : undefined,
  }),
})

function RouteComponent() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { requestLock } = Route.useSearch()
  const [urgentApprovalOrder, setUrgentApprovalOrder] = useState<ApprovalOrder | null>(null)
  const tableState = useRemoteTableState(approvalOrderTableKeys.portal, approvalOrderListDefaults)

  const query = useQuery<IPage<ApprovalOrder>, Error>({
    queryKey: buildRemoteQueryKey('approval-orders-me', tableState.params),
    queryFn: ({ signal }) =>
      apiGetApprovalOrderPage(tableState.params, false, signal).then((res) => res.data),
    refetchInterval: ({ state }) => (state.data?.items.some(isLiveUploadOrder) ? 2_000 : false),
    placeholderData: keepPreviousData,
  })

  const handleViewOrder = (order: ApprovalOrder) => {
    navigate({
      to: '/portal/more/orders/$id',
      params: { id: String(order.id) },
    })
  }

  const handleGenerateLink = (order: ApprovalOrder) => {
    setUrgentApprovalOrder(order)
  }

  const actionConfig = createViewOnlyConfig(handleViewOrder)
  if (actionConfig.custom) {
    actionConfig.custom.push({
      key: 'generate-link',
      label: t('common.copyLink'),
      icon: <LinkIcon className="size-4" />,
      onClick: handleGenerateLink,
      disabled: (order) => order.status !== 'Pending',
      separator: true,
    })
  } else {
    actionConfig.custom = [
      {
        key: 'generate-link',
        label: t('common.copyLink'),
        icon: <LinkIcon className="size-4" />,
        onClick: handleGenerateLink,
        disabled: (order) => order.status !== 'Pending',
        separator: true,
      },
    ]
  }

  const getHeader = (key: string): string => {
    switch (key) {
      case 'name':
        return t('ApprovalOrderTable.column.name')
      case 'type':
        return t('ApprovalOrderTable.column.type')
      case 'status':
        return t('ApprovalOrderTable.column.status')
      case 'creator':
      case 'nickname':
        return t('ApprovalOrderTable.column.creator')
      case 'reviewer':
        return t('ApprovalOrderTable.column.reviewer')
      case 'createdAt':
        return t('ApprovalOrderTable.column.createdAt')
      case 'actions':
        return t('ApprovalOrderTable.column.actions')
      default:
        return key
    }
  }

  return (
    <>
      {requestLock ? (
        <ApprovalOrderDraft
          onClose={() => void navigate({ to: '/portal/more/orders', search: {} })}
        />
      ) : (
        <div className="mb-3 flex justify-end">
          <Button
            onClick={() =>
              void navigate({ to: '/portal/more/orders', search: { requestLock: true } })
            }
          >
            {t('craterAgent.approval.new')}
          </Button>
        </div>
      )}
      <ApprovalOrderDataTable
        query={query}
        remoteState={tableState}
        storageKey={approvalOrderTableKeys.portal}
        info={{
          title: t('ApprovalOrderTable.info.title'),
          description: t('ApprovalOrderTable.info.description'),
        }}
        showExtensionHours={true}
        onNameClick={handleViewOrder}
        getHeader={getHeader}
        renderActions={(order) => <ApprovalOrderOperations order={order} config={actionConfig} />}
      />
      {urgentApprovalOrder && (
        <Dialog open={!!urgentApprovalOrder} onOpenChange={() => setUrgentApprovalOrder(null)}>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>紧急审批提醒</DialogTitle>
              <DialogDescription>
                您的锁定申请已提交。如需紧急审批，请将以下链接发送给管理员。
              </DialogDescription>
            </DialogHeader>
            <div className="bg-muted/40 my-4 flex items-center justify-between space-x-2 rounded-lg p-3">
              <pre className="text-muted-foreground overflow-auto text-sm">
                {`${window.location.origin}/admin/more/orders/${urgentApprovalOrder.id}`}
              </pre>
              <CopyButton
                content={`${window.location.origin}/admin/more/orders/${urgentApprovalOrder.id}`}
              />
            </div>
            <DialogFooter>
              <Button onClick={() => setUrgentApprovalOrder(null)}>关闭</Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </>
  )
}
