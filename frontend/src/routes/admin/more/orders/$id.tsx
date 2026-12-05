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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, createFileRoute, useNavigate } from '@tanstack/react-router'
import { useAtomValue } from 'jotai'
import { HTTPError } from 'ky'
import {
  CheckCircle,
  ClipboardListIcon,
  Clock,
  FileText,
  GaugeIcon,
  GpuIcon,
  Type,
  User,
} from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

import { JobApprovalSummary } from '@/components/approval-order/job-approval-summary'
import {
  LargeFileUploadDetails,
  LargeFileUploadSessionDetails,
} from '@/components/approval-order/large-file-upload-details'
import {
  ApprovalOrderStatusBadge,
  ApprovalOrderType,
  ApprovalOrderTypeBadge,
} from '@/components/badge/approvalorder-badge'
import NodeStatusBadge from '@/components/badge/node-status-badge'
import ResourceBadges from '@/components/badge/resource-badges'
import JobOrderList from '@/components/job/detail/job-order-list'
import DetailPage from '@/components/layout/detail-page'
import GrafanaIframe from '@/components/layout/embed/grafana-iframe'

import {
  type ApprovalOrder,
  adminGetApprovalOrder,
  isLiveUploadOrder,
  reviewApprovalOrder,
} from '@/services/api/approvalorder'
import {
  JobStatus,
  apiAdminGetJobDetail,
  apiJobGetPods,
  getJobStateType,
} from '@/services/api/vcjob'
import { queryJobApprovalOrders } from '@/services/query/job'
import { queryNodes } from '@/services/query/node'
import { invalidateApprovalOrderLists } from '@/services/query/pagination-cache'

import { useApprovalOrderLock } from '@/hooks/use-approval-order-lock'

import { formatApprovedLockDuration } from '@/utils/approval-order-history'
import { hasNvidiaGPU } from '@/utils/resource'
import { configGrafanaJobAtom } from '@/utils/store/config'

import { REFETCH_INTERVAL } from '@/lib/constants'

import { DurationDialog } from '../../jobs/-components/duration-dialog'

const DETAIL_QUERY_KEY = ['admin', 'approvalorder'] as const

export const Route = createFileRoute('/admin/more/orders/$id')({
  validateSearch: (search: Record<string, unknown>) => ({
    tab: search.tab as string | undefined,
  }),
  component: RouteComponent,
  loader: async ({ params }) => ({ crumb: params.id }),
})

function RouteComponent() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const grafanaJob = useAtomValue(configGrafanaJobAtom)
  const { id } = Route.useParams()
  const { tab: currentTab } = Route.useSearch()
  const orderId = Number(id) || 0
  const navigate = useNavigate()

  const setCurrentTab = (nextTab: string) => {
    navigate({
      to: '.',
      search: { tab: nextTab },
      replace: true,
    })
  }

  const { data: order, refetch } = useQuery({
    queryKey: [...DETAIL_QUERY_KEY, orderId],
    queryFn: async () => {
      const res = await adminGetApprovalOrder(orderId)
      return res.data
    },
    enabled: orderId > 0,
    refetchInterval: (query) => (isLiveUploadOrder(query.state.data) ? 2_000 : false),
  })

  // Fetch job detail if it's a job
  const {
    data: jobDetail,
    isLoading: isJobLoading,
    isError: isJobError,
  } = useQuery({
    queryKey: ['job', 'detail', order?.name, 'admin'],
    queryFn: () => apiAdminGetJobDetail(order!.name),
    select: (res) => res.data,
    enabled: !!order && order.type === 'job',
    refetchInterval: ({ state: { error } }) =>
      error instanceof HTTPError && error.response.status === 404 ? false : REFETCH_INTERVAL,
  })

  const jobStatus = useMemo(() => {
    if (!jobDetail) return JobStatus.Unknown
    return getJobStateType(jobDetail.status)
  }, [jobDetail])

  const showGPUDashboard = useMemo(() => {
    if (!jobDetail) return false
    return hasNvidiaGPU(jobDetail.resources)
  }, [jobDetail])

  const fromTime = jobDetail?.startedAt ? new Date(jobDetail.startedAt).toISOString() : 'now-3h'
  const toTime = jobDetail?.completedAt ? new Date(jobDetail.completedAt).toISOString() : 'now'

  const { data: ordersData, isLoading: isHistoryLoading } = useQuery(
    queryJobApprovalOrders(order?.type === 'job' ? order.name : undefined, {
      includeWithdrawn: true,
    })
  )

  // Fetch nodes
  const { data: allNodes } = useQuery(queryNodes())

  // Fetch pods if it's a job and pending
  const { data: pods, isLoading: isPodsLoading } = useQuery({
    queryKey: ['job', 'detail', order?.name, 'pods'],
    queryFn: () => apiJobGetPods(order!.name),
    select: (res) => res.data,
    enabled: !!order && order.type === 'job' && order.status === 'Pending',
    staleTime: 1000 * 60,
  })

  const resources = pods?.[0]?.resource
  const nodeNames = useMemo(
    () => Array.from(new Set(pods?.map((p) => p.nodename).filter(Boolean) || [])),
    [pods]
  )

  const {
    selectedOrder,
    selectedJob,
    selectedExtHours,
    isDelayDialogOpen,
    isProcessingLock,
    handleApproveWithDelay,
    submitApprovalLock,
    onDelayDialogOpenChange,
  } = useApprovalOrderLock()

  const [isRejectDialogOpen, setIsRejectDialogOpen] = useState(false)
  const [rejectionReason, setRejectionReason] = useState('')

  const invalidateOrderLists = () => {
    queryClient.invalidateQueries({ queryKey: ['admin', 'approvalorders'] })
    queryClient.invalidateQueries({ queryKey: ['approvalorders'] })
    queryClient.invalidateQueries({ queryKey: ['portal', 'approvalorders'] })
    void invalidateApprovalOrderLists(queryClient)
  }

  const approveMutation = useMutation({
    mutationFn: async (target: ApprovalOrder) => {
      await reviewApprovalOrder(target.id, { status: 'Approved' })
    },
    onSuccess: async () => {
      toast.success('工单已批准')
      invalidateOrderLists()
      await refetch()
    },
    onError: (error: unknown) => {
      const message = error instanceof Error ? error.message : '未知错误'
      toast.error(`批准失败: ${message}`)
    },
  })

  const rejectMutation = useMutation({
    mutationFn: async ({ target, reason }: { target: ApprovalOrder; reason: string }) => {
      await reviewApprovalOrder(target.id, { status: 'Rejected', reviewNotes: reason })
    },
    onSuccess: async () => {
      toast.success('工单已拒绝')
      setIsRejectDialogOpen(false)
      setRejectionReason('')
      invalidateOrderLists()
      await refetch()
    },
    onError: (error: unknown) => {
      const message = error instanceof Error ? error.message : '未知错误'
      toast.error(`拒绝失败: ${message}`)
    },
  })

  const creatorName = useMemo(() => {
    if (!order?.creator) return '-'
    return order.creator.nickname || order.creator.username || '-'
  }, [order])

  const reviewerName = useMemo(() => {
    if (!order) return '-'
    if (order.withdrawn) return '—'
    const hasReviewer = order.reviewer && order.reviewer.username

    if (order.status !== 'Pending' && order.status !== 'Queued' && !hasReviewer) {
      return '系统'
    }

    return hasReviewer ? order.reviewer.nickname || order.reviewer.username : '-'
  }, [order])

  const detailButtonText = useMemo(() => {
    if (!order) return ''
    if (order.type === 'job') return '查看作业详情'
    if (order.type === 'dataset') return '查看数据详情'
    return `查看${order.type}详情`
  }, [order])

  const handleApprove = async () => {
    if (!order) return
    if (order.type === 'job') {
      await handleApproveWithDelay(order)
      return
    }
    try {
      await approveMutation.mutateAsync(order)
    } catch {
      // 错误提示已在 mutation onError 中处理
    }
  }

  const handleViewDetail = () => {
    if (!order) return
    if (order.type === 'job') {
      navigate({ to: '/admin/jobs/$name', params: { name: order.name } })
    } else {
      toast.info('查看该类型详情的功能暂未实现')
    }
  }

  const handleRejectSubmit = () => {
    if (!rejectionReason.trim()) {
      toast.error('请输入拒绝理由')
      return
    }
    if (!order) {
      toast.error('工单数据不存在，无法拒绝')
      return
    }
    rejectMutation.mutate({ target: order, reason: rejectionReason.trim() })
  }

  const isPendingStatus = order?.status === 'Pending'
  const isProcessing = approveMutation.isPending || rejectMutation.isPending || isProcessingLock

  if (!order) {
    return <div className="text-muted-foreground p-6 text-center">工单不存在或已被删除</div>
  }
  const isLargeFileUpload = order.type === ApprovalOrderType.LargeFileUpload
  const approveLabel = isLargeFileUpload
    ? t('fileActions.largeUpload.approve')
    : order.type === 'job'
      ? '批准并锁定'
      : '批准'

  const approvedLockDuration = formatApprovedLockDuration(t, order.content?.approvedLock)

  return (
    <>
      <DetailPage
        currentTab={currentTab}
        setCurrentTab={setCurrentTab}
        header={
          <div className="flex justify-between">
            <div className="flex items-center gap-4">
              <div>
                <h1 className="text-2xl font-bold">{order.name}</h1>
                <p className="text-muted-foreground">查看工单的详细信息</p>
              </div>
            </div>
            <div className="flex items-center space-x-2">
              {isPendingStatus && (
                <>
                  <Button
                    variant="outline"
                    onClick={() => setIsRejectDialogOpen(true)}
                    disabled={isProcessing}
                  >
                    拒绝
                  </Button>
                  <Button onClick={handleApprove} disabled={isProcessing}>
                    {approveLabel}
                  </Button>
                </>
              )}
              {!isLargeFileUpload && (
                <Button variant="secondary" onClick={handleViewDetail}>
                  {detailButtonText}
                </Button>
              )}
            </div>
          </div>
        }
        info={[
          {
            title: '类型',
            icon: Type,
            value: isLargeFileUpload ? (
              <ApprovalOrderTypeBadge type={ApprovalOrderType.LargeFileUpload} />
            ) : (
              order.type
            ),
          },
          {
            title: '状态',
            icon: CheckCircle,
            value: <ApprovalOrderStatusBadge status={order.status} withdrawn={order.withdrawn} />,
          },
          { title: '创建者', icon: User, value: creatorName },
          {
            title: '创建时间',
            icon: Clock,
            value: new Date(order.createdAt).toLocaleString(),
          },
        ]}
        tabs={[
          {
            key: 'detail',
            label: '详情',
            icon: FileText,
            scrollable: true,
            children: (
              <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                {order.type === 'job' && (
                  <JobApprovalSummary
                    order={order}
                    orders={ordersData}
                    historyLoading={isHistoryLoading}
                    job={isJobError ? undefined : jobDetail}
                    jobLoading={isJobLoading}
                    jobStatus={jobStatus}
                  />
                )}
                {order.type === 'job' && order.status === 'Pending' && (
                  <Card className="md:col-span-2">
                    <CardHeader>
                      <CardTitle className="text-lg">作业资源详情</CardTitle>
                    </CardHeader>
                    <CardContent className="space-y-4">
                      <div className="flex flex-col gap-2">
                        <span className="text-muted-foreground text-sm">申请资源</span>
                        {isPodsLoading ? (
                          <div className="bg-muted h-6 w-24 animate-pulse rounded"></div>
                        ) : (
                          <ResourceBadges resources={resources} />
                        )}
                      </div>
                      <div className="flex flex-col gap-2">
                        <span className="text-muted-foreground text-sm">所在节点</span>
                        {isPodsLoading ? (
                          <div className="bg-muted h-6 w-24 animate-pulse rounded"></div>
                        ) : (
                          <div className="flex flex-col gap-2">
                            {nodeNames.map((nodeName) => {
                              const nodeInfo = allNodes?.find((n) => n.name === nodeName)
                              return (
                                <div key={nodeName} className="flex items-center gap-2">
                                  <Link
                                    to="/admin/cluster/nodes/$node"
                                    params={{ node: nodeName }}
                                    className="hover:underline"
                                  >
                                    {nodeName}
                                  </Link>
                                  {nodeInfo && <NodeStatusBadge status={nodeInfo.status} />}
                                </div>
                              )
                            })}
                            {nodeNames.length === 0 && <span>-</span>}
                          </div>
                        )}
                      </div>
                    </CardContent>
                  </Card>
                )}
                <Card>
                  <CardHeader>
                    <CardTitle className="text-lg">申请内容</CardTitle>
                  </CardHeader>
                  <CardContent className="space-y-2">
                    <div className="flex flex-col gap-1">
                      <span className="text-muted-foreground text-sm">
                        {isLargeFileUpload ? t('fileActions.largeUpload.reason') : '申请原因'}
                      </span>
                      <p className="font-medium">{order.content?.approvalorderReason || '-'}</p>
                    </div>
                    {isLargeFileUpload && order.content?.largeFileUpload && (
                      <LargeFileUploadDetails upload={order.content.largeFileUpload} />
                    )}
                    {order.content?.approvalorderExtensionHours > 0 && (
                      <div className="flex justify-between border-t pt-2">
                        <span className="text-muted-foreground text-sm">延长时间</span>
                        <span className="font-medium">
                          {t('ApprovalOrderTable.detail.durationHours', {
                            hours: order.content.approvalorderExtensionHours,
                          })}
                        </span>
                      </div>
                    )}
                    {order.type === 'job' && order.status === 'Approved' && (
                      <div className="flex items-center justify-between gap-2">
                        <span className="text-muted-foreground text-sm">
                          {t('ApprovalOrderTable.detail.approvedLockDuration')}
                        </span>
                        <span>
                          {approvedLockDuration ?? t('ApprovalOrderTable.history.unrecorded')}
                        </span>
                      </div>
                    )}
                  </CardContent>
                </Card>

                <Card>
                  <CardHeader>
                    <CardTitle className="text-lg">审核进度</CardTitle>
                  </CardHeader>
                  <CardContent className="space-y-2">
                    <div className="flex justify-between">
                      <span className="text-muted-foreground text-sm">当前状态</span>
                      <span className="font-medium">
                        <ApprovalOrderStatusBadge
                          status={order.status}
                          withdrawn={order.withdrawn}
                        />
                      </span>
                    </div>
                    <div className="flex justify-between">
                      <span className="text-muted-foreground text-sm">审核人</span>
                      <span className="font-medium">{reviewerName}</span>
                    </div>
                    <div className="flex flex-col gap-1 border-t pt-2">
                      <span className="text-muted-foreground text-sm">审核备注</span>
                      <p className="text-sm">{order.reviewNotes || '暂无'}</p>
                    </div>
                    {order.uploadSession && order.content?.largeFileUpload && (
                      <LargeFileUploadSessionDetails
                        session={order.uploadSession}
                        totalBytes={order.content.largeFileUpload.sizeBytes}
                      />
                    )}
                  </CardContent>
                </Card>
              </div>
            ),
          },
          {
            key: 'order',
            icon: ClipboardListIcon,
            label: '相关工单',
            children: <JobOrderList jobName={order.name} currentOrderId={order.id} />,
            scrollable: true,
            hidden: !ordersData || ordersData.length === 0,
          },
          {
            key: 'monitor',
            icon: GaugeIcon,
            label: '基础监控',
            children: (
              <GrafanaIframe
                baseSrc={`${grafanaJob.basic}?var-job=${order.name}&from=${fromTime}&to=${toTime}`}
              />
            ),
            hidden: !jobDetail || jobStatus !== JobStatus.Running,
          },
          {
            key: 'gpu',
            icon: GpuIcon,
            label: '加速卡监控',
            children: (
              <GrafanaIframe
                baseSrc={`${grafanaJob.nvidia}?var-job=${order.name}&from=${fromTime}&to=${toTime}`}
              />
            ),
            hidden: !jobDetail || !showGPUDashboard || jobStatus !== JobStatus.Running,
          },
        ]}
      />

      {selectedOrder && selectedJob && (
        <DurationDialog
          key={`${selectedOrder.id}-${selectedExtHours}`}
          jobs={[selectedJob]}
          open={isDelayDialogOpen}
          setOpen={onDelayDialogOpenChange}
          submitLock={submitApprovalLock}
          onSuccess={() => void refetch()}
          setExtend={selectedJob.locked}
          defaultDays={Math.floor(selectedExtHours / 24)}
          defaultHours={selectedExtHours % 24}
        />
      )}

      <Dialog open={isRejectDialogOpen} onOpenChange={setIsRejectDialogOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>拒绝工单</DialogTitle>
          </DialogHeader>
          <div className="grid gap-4 py-4">
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-4 sm:items-center sm:gap-4">
              <Label htmlFor="rejection-reason" className="sm:text-right">
                拒绝理由
              </Label>
              <Input
                id="rejection-reason"
                value={rejectionReason}
                onChange={(e) => setRejectionReason(e.target.value)}
                className="sm:col-span-3"
                placeholder="例如：资源不足"
                disabled={rejectMutation.isPending}
              />
            </div>
          </div>
          <DialogFooter>
            <Button
              variant="outline"
              onClick={() => setIsRejectDialogOpen(false)}
              disabled={rejectMutation.isPending}
            >
              取消
            </Button>
            <Button onClick={handleRejectSubmit} disabled={rejectMutation.isPending}>
              {rejectMutation.isPending ? '提交中...' : '确认拒绝'}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  )
}
