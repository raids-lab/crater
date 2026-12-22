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
import { useIsMutating, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useMatch, useRouter } from '@tanstack/react-router'
import { ColumnDef } from '@tanstack/react-table'
import { useAtomValue, useSetAtom } from 'jotai'
import {
  ArrowLeftIcon,
  BarChart3Icon,
  BookOpenTextIcon,
  CalendarIcon,
  CircleAlert,
  CopyIcon,
  CpuIcon,
  DatabaseIcon,
  DownloadIcon,
  ExternalLinkIcon,
  File,
  FileIcon,
  FilesIcon,
  Folder,
  HardDriveIcon,
  HeartIcon,
  LibraryIcon,
  LockKeyholeIcon,
  type LucideIcon,
  ScaleIcon,
  TagsIcon,
  Trash,
  User,
  UserRoundIcon,
  Users,
  X,
} from 'lucide-react'
import { useEffect, useLayoutEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog'

import { getFolderTitle } from '@/components/file/lazy-file-tree'
import ShareWithAccounts from '@/components/file/unselected-accounts'
import ShareWithUsers from '@/components/file/unselected-users'
import { MarkdownRenderer } from '@/components/form/markdown-renderer'
import { NavBreadcrumb } from '@/components/layout/app-breadcrumb'
import DetailPage, { DetailPageCoreProps } from '@/components/layout/detail-page'
import RepositorySourceMark from '@/components/model/repository-source-mark'
import { DataTable } from '@/components/query-table'

import {
  type IDataset,
  QueueDataset,
  QueueDatasetGetResp,
  UserDataset,
  UserDatasetResp,
  apiListQueuesInDataset,
  apiListUsersInDataset,
  cancelSharedQueueResp,
  cancelSharedUserResp,
} from '@/services/api/dataset'
import { FileItem, apiGetDatasetFiles } from '@/services/api/file'
import {
  accountListQueryOptions,
  assertAccountListScope,
} from '@/services/query/account-list-scope'
import { queryDatasetDetail } from '@/services/query/data'
import { invalidateDatasetDetails } from '@/services/query/dataset-detail-cache'
import { type DatasetDirectory, datasetFilesLocation } from '@/services/query/dataset-files'
import {
  datasetShareKey,
  invalidateDatasetLists,
  invalidateDatasetSharing,
} from '@/services/query/pagination-cache'
import { IResponse } from '@/services/types'

import { useAccountListScope } from '@/hooks/use-account-list-scope'
import useIsAdmin from '@/hooks/use-admin'

import { formatFileSize } from '@/utils/file-size'
import { formatParameterCount } from '@/utils/model-metadata'
import { atomRouteCrumb, atomUserInfo } from '@/utils/store'

import TooltipButton from '../button/tooltip-button'
import { TimeDistance } from '../custom/time-distance'
import DetailTitle from '../layout/detail-title'
import { DataTableColumnHeader } from '../query-table/column-header'
import { DatasetUpdateForm } from './data-update-form'
import { loadDatasetEditValues } from './dataset-edit-values'
import { FileSizeComponent } from './file-size'

interface SharedResourceTableProps extends DetailPageCoreProps {
  datasetId: number
  resourceType?: IDataset['type']
  apiShareDatasetwithUser: (ud: UserDataset) => Promise<IResponse<string>>
  apiShareDatasetwithQueue: (qd: QueueDataset) => Promise<IResponse<string>>
  apiCancelDatasetSharewithUser: (csu: cancelSharedUserResp) => Promise<IResponse<string>>
  apiCancelDatasetSharewithQueue: (csq: cancelSharedQueueResp) => Promise<IResponse<string>>
  apiDatasetDelete: (datasetID: number) => Promise<IResponse<string>>
}

function MetadataItem({
  label,
  value,
  icon: Icon,
}: {
  label: string
  value: string
  icon?: LucideIcon
}) {
  return (
    <div className="bg-muted/40 rounded-lg border px-3 py-2.5">
      <div className="text-muted-foreground mb-1 flex items-center gap-1.5 text-xs">
        {Icon && <Icon className="size-3.5" />}
        {label}
      </div>
      <div className="text-foreground truncate font-mono text-sm font-medium" title={value}>
        {value}
      </div>
    </div>
  )
}

export function SharedResourceTable(props: SharedResourceTableProps) {
  const { t } = useTranslation()
  const { scope, isCurrentScope } = useAccountListScope()
  const isAdminMode = useIsAdmin()

  if (!Number.isSafeInteger(props.datasetId) || props.datasetId <= 0) {
    return (
      <Alert variant="destructive">
        <CircleAlert />
        <AlertDescription>{t('sharedResource.detail.unavailable')}</AlertDescription>
      </Alert>
    )
  }
  if (!scope) return <p role="status">{t('common.loading')}</p>

  return (
    <ResourceDetail
      key={JSON.stringify([props.datasetId, isAdminMode, scope])}
      {...props}
      scope={scope}
      isCurrentScope={isCurrentScope}
      isAdminMode={isAdminMode}
    />
  )
}

function ResourceDetail({
  datasetId,
  resourceType: routeResourceType,
  scope,
  isCurrentScope,
  isAdminMode,
  apiShareDatasetwithUser,
  apiShareDatasetwithQueue,
  apiCancelDatasetSharewithUser,
  apiCancelDatasetSharewithQueue,
  apiDatasetDelete,
  ...props
}: SharedResourceTableProps & {
  scope: string
  isCurrentScope: () => boolean
  isAdminMode: boolean
}) {
  const { t } = useTranslation()
  const router = useRouter()
  const routePath = useMatch({ strict: false, select: (match) => match.pathname })
  const setRouteCrumb = useSetAtom(atomRouteCrumb)
  const user = useAtomValue(atomUserInfo)
  const queryClient = useQueryClient()
  // A save can still be pending when navigation mounts a new editor for the same dataset.
  const updateMutationKey = ['data', 'update', datasetId] as const
  const isSaving = useIsMutating({ mutationKey: updateMutationKey, exact: true }) > 0
  const detailOptions = queryDatasetDetail(
    datasetId,
    isAdminMode ? 'admin' : 'user',
    scope,
    isCurrentScope
  )
  const detail = useQuery(detailOptions)
  const [validated, setValidated] = useState(false)
  const fresh = detail.isSuccess && detail.isFetchedAfterMount
  const data = validated || fresh ? detail.data?.[0] : undefined
  const resourceType = data?.type || routeResourceType || 'dataset'
  useEffect(() => {
    if (fresh) setValidated(true)
  }, [fresh])

  const name = data?.name
  useLayoutEffect(() => {
    if (!routePath || !name) return
    const crumb = { pathname: routePath, label: name }
    setRouteCrumb(crumb)
    return () => setRouteCrumb((current) => (current === crumb ? undefined : current))
  }, [name, routePath, setRouteCrumb])

  const loadEditValues = () =>
    loadDatasetEditValues(detail.refetch, () =>
      isCurrentScope()
        ? queryClient
            .getQueryCache()
            .find<{ data: IDataset[] }>({ queryKey: detailOptions.queryKey })
        : undefined
    )

  const dataTypeLabel = (() => {
    switch (resourceType) {
      case 'dataset':
        return t('sharedResource.dataset')
      case 'model':
        return t('sharedResource.model')
      case 'sharefile':
        return t('sharedResource.sharefile')
      default:
        return t('sharedResource.dataset')
    }
  })()
  const activeTab = props.currentTab || 'datasetinfo'
  const userDatasetData = useQuery({
    ...accountListQueryOptions(
      [...datasetShareKey(datasetId, 'user'), 'members', scope],
      isCurrentScope,
      (signal) => apiListUsersInDataset(datasetId, signal)
    ),
    select: (res) => res.data,
    enabled: activeTab === 'usershare' && data !== undefined,
  })
  const queueDatasetData = useQuery({
    ...accountListQueryOptions(
      [...datasetShareKey(datasetId, 'account'), 'members', scope],
      isCurrentScope,
      (signal) => apiListQueuesInDataset(datasetId, signal)
    ),
    select: (res) => res.data,
    enabled: activeTab === 'accountshare' && data !== undefined,
  })
  const baseStoragePath = data?.url?.replace(/\/+$/, '') ?? ''
  const [directory, setDirectory] = useState<DatasetDirectory>()
  const { pathname, queryKey } = datasetFilesLocation(
    datasetId,
    baseStoragePath,
    data?.updatedAt,
    directory
  )
  useEffect(() => {
    setDirectory(undefined)
  }, [activeTab, datasetId, baseStoragePath])
  const currentStoragePath = useMemo(() => {
    const relativePath = pathname.replace(/^\/+/, '')
    return relativePath ? `${baseStoragePath}/${relativePath}` : baseStoragePath
  }, [baseStoragePath, pathname])
  const storageBreadcrumbs = useMemo(() => {
    const pathParts = currentStoragePath.split('/').filter(Boolean)
    return [
      {
        label: t('navigation.fileManagement'),
        href: isAdminMode ? '/admin/files' : '/portal/files',
      },
      ...pathParts.map((part, index) => {
        let targetPath = pathParts.slice(0, index + 1).join('/')
        if (isAdminMode) {
          targetPath = targetPath.replace(/^(public|account|user)(?=\/|$)/, 'admin-$1')
        }
        return {
          label: index === 0 ? getFolderTitle(t, part) : part,
          href: `${isAdminMode ? '/admin/files' : '/portal/files'}/${targetPath}`,
        }
      }),
    ]
  }, [currentStoragePath, isAdminMode, t])

  const handleBackClick = () => {
    setDirectory({
      id: datasetId,
      root: baseStoragePath,
      path: pathname.slice(0, pathname.lastIndexOf('/')),
    })
  }

  const handleCopyStoragePath = () => {
    if (!currentStoragePath) return
    void navigator.clipboard
      .writeText(currentStoragePath)
      .then(() => toast.success(t('modelDownload.pathCopied')))
      .catch(() => toast.error(t('sharedResource.pathCopyFailed')))
  }

  const queryDataset = useQuery({
    ...accountListQueryOptions([...queryKey, scope], isCurrentScope, async (signal) => {
      const response = await apiGetDatasetFiles(datasetId, pathname, signal)

      // Older storage-server versions return the resource directory itself for
      // a root request, then list its contents only after the same directory
      // name is appended to the URL. Keep compatibility with those deployments
      // without exposing a duplicated breadcrumb to users.
      if (pathname === '') {
        const rootName = baseStoragePath.split('/').filter(Boolean).at(-1)
        const [onlyEntry] = response.data ?? []
        if (response.data?.length === 1 && onlyEntry?.isdir && onlyEntry.name === rootName) {
          return apiGetDatasetFiles(datasetId, `/${rootName}`, signal)
        }
      }

      return response
    }),
    select: (res) => {
      return (
        res.data
          ?.map((r) => {
            return {
              name: r.name,
              modifytime: r.modifytime,
              isdir: r.isdir,
              size: r.size,
              sys: r.sys,
            }
          })
          .sort((a, b) => {
            if (a.isdir && !b.isdir) {
              return -1 // a在b之前
            } else if (!a.isdir && b.isdir) {
              return 1 // a在b之后
            } else {
              return a.name.localeCompare(b.name)
            }
          }) ?? []
      )
    },
    enabled: activeTab === 'datasetFiles' && data !== undefined,
  })

  const { mutate: cancelShareWithUser } = useMutation({
    mutationFn: (userId: number) => {
      assertAccountListScope(isCurrentScope)
      return apiCancelDatasetSharewithUser({ datasetID: datasetId, userID: userId })
    },
    onSuccess: () => {
      void invalidateDatasetLists(queryClient, resourceType)
      void invalidateDatasetSharing(queryClient, datasetId, 'user')
      if (isCurrentScope()) toast.success(t('sharedResource.shareCanceled'))
    },
  })

  const { mutate: deleteDataset } = useMutation({
    mutationFn: (datasetID: number) => apiDatasetDelete(datasetID),
    onSuccess: () => {
      // 刷新对应类型的列表 + 显式导航
      void invalidateDatasetLists(queryClient, resourceType)
      router.history.back()
      toast.success(t('sharedResource.deletedSuccess', { type: dataTypeLabel }))
    },
    onError: () => {
      toast.error(t('sharedResource.deleteFailed', { type: dataTypeLabel }))
    },
  })

  const { mutate: cancelShareWithQueue } = useMutation({
    mutationFn: (queueId: number) => {
      assertAccountListScope(isCurrentScope)
      return apiCancelDatasetSharewithQueue({ datasetID: datasetId, queueID: queueId })
    },
    onSuccess: () => {
      void invalidateDatasetLists(queryClient, resourceType)
      void invalidateDatasetSharing(queryClient, datasetId, 'account')
      if (isCurrentScope()) toast.success(t('sharedResource.shareCanceled'))
    },
  })

  const sourceAccess = useMemo(() => {
    if (data?.sourcePrivate) return t('sharedResource.access.private')
    if (data?.sourceGated) return t('sharedResource.access.gated')
    if (data?.loginRequired) return t('sharedResource.access.loginRequired')
    return t('sharedResource.access.public')
  }, [data?.loginRequired, data?.sourceGated, data?.sourcePrivate, t])

  const hasRichSourceMetadata = Boolean(
    data?.task || data?.modelType || data?.library || data?.license || data?.parameterCount
  )

  const userDatasetColumns = useMemo<ColumnDef<UserDatasetResp>[]>(() => {
    return [
      {
        accessorKey: 'index',
        enableGlobalFilter: false,
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('sharedResource.serialNumber')} />
        ),
        cell: ({ row }) => <div>{row.index + 1}</div>,
      },
      {
        accessorKey: 'name',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('sharedResource.userName')} />
        ),
        cell: ({ row }) => <div>{row.getValue('name')}</div>,
      },
      {
        id: 'actions',
        enableHiding: false,
        cell: ({ row }) => (
          <div className="flex flex-row space-x-1">
            <Dialog>
              <DialogTrigger asChild>
                <div>
                  <Button
                    variant="outline"
                    className="h-8 w-8 p-0 hover:text-red-700"
                    title={t('sharedResource.cancelShare')}
                  >
                    <X size={24} strokeWidth={2} />
                  </Button>
                </div>
              </DialogTrigger>
              <DialogContent>
                <DialogHeader>
                  <DialogTitle>{t('sharedResource.cancelUserShare')}</DialogTitle>
                  <DialogDescription>
                    {t('sharedResource.cancelUserShareDescription', {
                      type: dataTypeLabel,
                    })}
                  </DialogDescription>
                </DialogHeader>
                <DialogFooter>
                  <DialogClose>{t('sharedResource.cancel')}</DialogClose>
                  <DialogClose>
                    <Button
                      type="submit"
                      variant="default"
                      onClick={() => cancelShareWithUser(row.original.id)}
                    >
                      {t('sharedResource.confirm')}
                    </Button>
                  </DialogClose>
                </DialogFooter>
              </DialogContent>
            </Dialog>
          </div>
        ),
      },
    ]
  }, [cancelShareWithUser, dataTypeLabel, t])

  const queueDatasetColumns = useMemo<ColumnDef<QueueDatasetGetResp>[]>(
    () => [
      {
        accessorKey: 'index',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('sharedResource.serialNumber')} />
        ),
        cell: ({ row }) => <div>{row.index + 1}</div>,
      },
      {
        accessorKey: 'name',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={t('sharedResource.accountName')} />
        ),
        cell: ({ row }) => <div>{row.getValue('name')}</div>,
      },
      {
        id: 'actions',
        enableHiding: false,
        cell: ({ row }) => (
          <div className="flex flex-row space-x-1">
            <Dialog>
              <DialogTrigger asChild>
                <div>
                  <Button
                    variant="outline"
                    className="h-8 w-8 p-0 hover:text-red-700"
                    title={t('sharedResource.cancelShare')}
                  >
                    <X size={24} strokeWidth={2} />
                  </Button>
                </div>
              </DialogTrigger>
              <DialogContent>
                <DialogHeader>
                  <DialogTitle>{t('sharedResource.cancelAccountShare')}</DialogTitle>
                  <DialogDescription>
                    {t('sharedResource.cancelAccountShareDescription', {
                      type: dataTypeLabel,
                    })}
                  </DialogDescription>
                </DialogHeader>
                <DialogFooter>
                  <DialogClose>{t('sharedResource.cancel')}</DialogClose>
                  <DialogClose>
                    <Button
                      type="submit"
                      variant="default"
                      onClick={() => cancelShareWithQueue(row.original.id)}
                    >
                      {t('sharedResource.confirm')}
                    </Button>
                  </DialogClose>
                </DialogFooter>
              </DialogContent>
            </Dialog>
          </div>
        ),
      },
    ],
    [cancelShareWithQueue, dataTypeLabel, t]
  )

  const datasetFilescolumns = useMemo<ColumnDef<FileItem>[]>(() => {
    const getHeader = (key: string): string => {
      switch (key) {
        case 'name':
          return t('sharedResource.name')
        case 'modifytime':
          return t('sharedResource.lastModified')
        case 'size':
          return t('sharedResource.size')
        default:
          return key
      }
    }
    return [
      {
        accessorKey: 'name',
        header: ({ column }) => <DataTableColumnHeader column={column} title={getHeader('name')} />,
        cell: ({ row }) => {
          if (row.original.isdir) {
            return (
              <div style={{ display: 'flex', alignItems: 'center' }}>
                <Folder className="mr-2 size-5 text-yellow-600 dark:text-yellow-400" />
                <Button
                  onClick={() => {
                    setDirectory({
                      id: datasetId,
                      root: baseStoragePath,
                      path: `${pathname}/${row.original.name}`,
                    })
                  }}
                  variant={'link'}
                  className="text-secondary-foreground h-8 px-0 text-left font-normal"
                >
                  {row.getValue('name')}
                </Button>
              </div>
            )
          } else {
            return (
              <div style={{ display: 'flex', alignItems: 'center' }}>
                <File className="text-muted-foreground mr-2 size-5" />
                <span className="text-secondary-foreground">{row.getValue('name')}</span>
              </div>
            )
          }
        },
      },
      {
        accessorKey: 'modifytime',
        header: ({ column }) => (
          <DataTableColumnHeader column={column} title={getHeader('modifytime')} />
        ),
        cell: ({ row }) => {
          return <TimeDistance date={row.getValue('modifytime')}></TimeDistance>
        },
      },
      {
        accessorKey: 'size',
        header: ({ column }) => <DataTableColumnHeader column={column} title={getHeader('size')} />,
        cell: ({ row }) => {
          if (row.original.isdir) {
            return
          } else {
            return <FileSizeComponent size={row.getValue('size')} />
          }
        },
      },
    ]
  }, [baseStoragePath, datasetId, pathname, t])

  const detailFailure = (
    <Alert variant="destructive">
      <CircleAlert />
      <AlertDescription>
        <p>
          {data ? t('sharedResource.detail.refreshFailed') : t('sharedResource.detail.loadFailed')}
        </p>
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={detail.isFetching}
          onClick={() => void detail.refetch()}
        >
          {t('dataList.retry')}
        </Button>
      </AlertDescription>
    </Alert>
  )

  if (!data) {
    if (detail.isError && detail.isFetchedAfterMount) return detailFailure
    if (detail.data?.length === 0 && (validated || detail.isFetchedAfterMount)) {
      return (
        <Alert variant="destructive">
          <CircleAlert />
          <AlertDescription>{t('sharedResource.detail.unavailable')}</AlertDescription>
        </Alert>
      )
    }
    return <p role="status">{t('common.loading')}</p>
  }

  return (
    <DetailPage
      {...props}
      notice={detail.isError && detailFailure}
      header={
        <DetailTitle
          icon={resourceType === 'sharefile' ? DatabaseIcon : undefined}
          iconComponent={
            resourceType !== 'sharefile' ? (
              <RepositorySourceMark
                source={data?.source}
                organization={data?.organization || data?.name.split('/')[0]}
                logoURL={data?.organizationUrl}
                category={resourceType}
                className="size-10 rounded-xl text-base"
              />
            ) : undefined
          }
          title={data?.name}
          description={
            data?.extra.editable ? t('sharedResource.editable') : t('sharedResource.readOnly')
          }
        >
          {(user?.name === data?.userInfo.username || isAdminMode) && (
            <div className="flex flex-row space-x-1">
              <DatasetUpdateForm
                key={datasetId}
                type={resourceType}
                datasetId={datasetId}
                mutationKey={updateMutationKey}
                isSaving={isSaving}
                loadValues={loadEditValues}
                onSuccess={() => {
                  void invalidateDatasetDetails(queryClient, datasetId)
                  void invalidateDatasetLists(queryClient, resourceType)
                }}
              />
              <Dialog>
                <DialogTrigger asChild>
                  <div>
                    <Button
                      variant="outline"
                      className="h-8 w-8 p-0 hover:text-red-700"
                      title={t('sharedResource.userShare')}
                    >
                      <User size={16} strokeWidth={2} />
                    </Button>
                  </div>
                </DialogTrigger>
                <DialogContent>
                  <DialogHeader>
                    <DialogTitle>{t('sharedResource.shareToUser')}</DialogTitle>
                    <DialogDescription>
                      {t('sharedResource.shareToUserDescription', {
                        type: dataTypeLabel,
                      })}
                    </DialogDescription>
                  </DialogHeader>
                  <ShareWithUsers
                    datasetId={datasetId}
                    apiShareDatasetwithUser={apiShareDatasetwithUser}
                    datasetType={resourceType}
                    scope={scope}
                    isCurrentScope={isCurrentScope}
                  />
                </DialogContent>
              </Dialog>
              <Dialog>
                <DialogTrigger asChild>
                  <div>
                    <Button
                      variant="outline"
                      className="h-8 w-8 p-0 hover:text-red-700"
                      title={t('sharedResource.accountShare')}
                    >
                      <Users size={16} strokeWidth={2} />
                    </Button>
                  </div>
                </DialogTrigger>
                <DialogContent>
                  <DialogHeader>
                    <DialogTitle>
                      {t('sharedResource.shareToAccount', {
                        type: dataTypeLabel,
                      })}
                    </DialogTitle>
                    <DialogDescription>
                      {t('sharedResource.shareToAccountDescription', {
                        type: dataTypeLabel,
                      })}
                    </DialogDescription>
                  </DialogHeader>
                  <ShareWithAccounts
                    datasetId={datasetId}
                    apiShareDatasetwithQueue={apiShareDatasetwithQueue}
                    datasetType={resourceType}
                    scope={scope}
                    isCurrentScope={isCurrentScope}
                  />
                </DialogContent>
              </Dialog>
              <Dialog>
                <DialogTrigger asChild>
                  <div>
                    <Button
                      variant="outline"
                      className="h-8 w-8 p-0 hover:text-red-700"
                      title={t('sharedResource.delete', {
                        type: dataTypeLabel,
                      })}
                    >
                      <Trash size={16} strokeWidth={2} />
                    </Button>
                  </div>
                </DialogTrigger>
                <DialogContent>
                  <DialogHeader>
                    <DialogTitle>
                      {t('sharedResource.deleteTitle', { type: dataTypeLabel })}
                    </DialogTitle>
                    <DialogDescription>
                      {t('sharedResource.deleteDescription', {
                        type: dataTypeLabel,
                        name: data?.name,
                      })}
                    </DialogDescription>
                  </DialogHeader>
                  <DialogFooter>
                    <DialogClose>
                      <Button variant="outline">{t('sharedResource.cancel')}</Button>
                    </DialogClose>
                    <DialogClose>
                      <Button
                        type="submit"
                        variant="default"
                        onClick={() => deleteDataset(datasetId)}
                      >
                        {t('sharedResource.delete')}
                      </Button>
                    </DialogClose>
                  </DialogFooter>
                </DialogContent>
              </Dialog>
            </div>
          )}
        </DetailTitle>
      }
      info={[
        {
          title: t('sharedResource.user'),
          icon: UserRoundIcon,
          value: data?.userInfo.username,
        },
        {
          title: t('sharedResource.localCreatedAt'),
          icon: CalendarIcon,
          value: <TimeDistance date={data?.createdAt} />,
        },
        ...(data?.sourceCreatedAt
          ? [
              {
                title: t('sharedResource.sourceCreatedAt'),
                icon: CalendarIcon,
                value: <TimeDistance date={data.sourceCreatedAt} />,
              },
            ]
          : []),
        {
          title: t('sharedResource.localUpdatedAt'),
          icon: CalendarIcon,
          value: <TimeDistance date={data?.updatedAt} />,
        },
        ...(data?.sourceUpdatedAt
          ? [
              {
                title: t('sharedResource.sourceUpdatedAt'),
                icon: CalendarIcon,
                value: <TimeDistance date={data.sourceUpdatedAt} />,
              },
            ]
          : []),
        ...(data?.sizeBytes
          ? [
              {
                title: t('sharedResource.size'),
                icon: HardDriveIcon,
                value: formatFileSize(data.sizeBytes),
              },
            ]
          : []),
        ...(data?.downloadCount
          ? [
              {
                title: t('sharedResource.downloadCount'),
                icon: DownloadIcon,
                value: data.downloadCount.toLocaleString(),
              },
            ]
          : []),
        ...(data?.likes
          ? [
              {
                title: t('sharedResource.likes'),
                icon: HeartIcon,
                value: data.likes.toLocaleString(),
              },
            ]
          : []),
        {
          title: t('sharedResource.mountCount'),
          icon: BarChart3Icon,
          value: data?.mountCount ?? 0,
        },
      ]}
      tabs={[
        {
          key: 'datasetinfo',
          icon: FileIcon,
          label: t('sharedResource.datasetInfo', { type: dataTypeLabel }),
          children: (
            <div className="grid h-full min-h-0 items-start gap-4 overflow-y-auto lg:grid-cols-[minmax(0,2fr)_minmax(280px,1fr)] lg:overflow-hidden">
              <Card className="min-w-0 overflow-hidden lg:flex lg:h-full lg:min-h-0 lg:flex-col">
                <CardHeader className="from-primary/5 border-b bg-gradient-to-br to-transparent">
                  <CardTitle className="flex items-center text-xl">
                    <BookOpenTextIcon className="text-primary mr-2 h-5 w-5" />
                    {t('sharedResource.introduction', { type: dataTypeLabel })}
                  </CardTitle>
                  {!data?.readme && (
                    <CardDescription className="text-foreground/80 pt-2 text-sm leading-7 whitespace-pre-line">
                      {data?.describe || t('sharedResource.noIntroduction')}
                    </CardDescription>
                  )}
                </CardHeader>
                <CardContent className="flex max-h-[70vh] flex-col gap-5 overflow-y-auto pt-6 lg:max-h-none lg:min-h-0 lg:flex-1">
                  {data?.readme && <MarkdownRenderer>{data.readme}</MarkdownRenderer>}
                  {!!data?.extra.tag?.length && (
                    <div>
                      <div className="text-muted-foreground mb-2 flex items-center gap-1.5 text-xs font-medium">
                        <TagsIcon className="size-3.5" />
                        {t('sharedResource.datasetTags', { type: dataTypeLabel })}
                      </div>
                      <div className="flex flex-wrap gap-1.5">
                        {data.extra.tag
                          .filter((tag) => tag !== 'auto-download')
                          .map((tag) => (
                            <Badge key={tag} variant="secondary" className="font-normal">
                              {tag}
                            </Badge>
                          ))}
                      </div>
                    </div>
                  )}
                  {data?.extra.weburl && (
                    <Button variant="outline" size="sm" asChild className="w-fit">
                      <a href={data.extra.weburl} target="_blank" rel="noreferrer">
                        {t('sharedResource.openSourceRepo')}
                        <ExternalLinkIcon className="size-3.5" />
                      </a>
                    </Button>
                  )}
                </CardContent>
              </Card>

              {resourceType !== 'sharefile' && hasRichSourceMetadata && (
                <Card>
                  <CardHeader className="pb-3">
                    <CardTitle className="text-base">
                      {t('sharedResource.modelInformation', { type: dataTypeLabel })}
                    </CardTitle>
                  </CardHeader>
                  <CardContent className="grid gap-2.5">
                    {data?.task && (
                      <MetadataItem label={t('sharedResource.task')} value={data.task} />
                    )}
                    {data?.modelType && (
                      <MetadataItem
                        label={t('sharedResource.modelType')}
                        value={data.modelType}
                        icon={CpuIcon}
                      />
                    )}
                    {data?.library && (
                      <MetadataItem
                        label={t('sharedResource.library')}
                        value={data.library}
                        icon={LibraryIcon}
                      />
                    )}
                    {data?.license && (
                      <MetadataItem
                        label={t('sharedResource.license')}
                        value={data.license}
                        icon={ScaleIcon}
                      />
                    )}
                    {!!data?.parameterCount && (
                      <MetadataItem
                        label={t('sharedResource.parameterCount')}
                        value={formatParameterCount(data.parameterCount)}
                        icon={CpuIcon}
                      />
                    )}
                    <MetadataItem
                      label={t('sharedResource.access.label')}
                      value={sourceAccess}
                      icon={LockKeyholeIcon}
                    />
                  </CardContent>
                </Card>
              )}
            </div>
          ),
          scrollable: false,
        },
        {
          key: 'usershare',
          icon: User,
          label: t('sharedResource.userShares', { type: dataTypeLabel }),
          children: (
            <DataTable
              storageKey="file_share_user"
              query={userDatasetData}
              columns={userDatasetColumns}
              withI18n={resourceType === 'dataset'}
              toolbarConfig={
                resourceType === 'dataset'
                  ? {
                      globalSearch: {
                        enabled: true,
                        placeholder: t('accountDetail.table.filter.searchUser'),
                      },
                      filterOptions: [],
                      getHeader: (key) =>
                        key === 'index'
                          ? t('sharedResource.serialNumber')
                          : t('sharedResource.userName'),
                    }
                  : undefined
              }
            />
          ),
          scrollable: true,
        },
        {
          key: 'accountshare',
          icon: Users,
          label: t('sharedResource.accountShares', { type: dataTypeLabel }),
          children: (
            <DataTable
              storageKey="file_share_queue"
              query={queueDatasetData}
              columns={queueDatasetColumns}
            />
          ),
          scrollable: true,
        },
        {
          key: 'datasetFiles',
          icon: FilesIcon,
          label: t('sharedResource.datasetFiles', { type: dataTypeLabel }),
          children: (
            <>
              <div className="bg-muted/30 mb-2 flex min-w-0 items-center gap-2 rounded-md border p-1">
                <TooltipButton
                  variant="ghost"
                  size="icon"
                  onClick={handleBackClick}
                  disabled={!pathname}
                  className="h-8 w-8 shrink-0"
                  tooltipContent={t('sharedResource.goBack')}
                >
                  <ArrowLeftIcon className="size-4" />
                </TooltipButton>
                <NavBreadcrumb
                  className="min-w-0 flex-1 overflow-hidden px-1"
                  listClassName="flex-nowrap overflow-hidden font-mono"
                  items={storageBreadcrumbs}
                />
                <TooltipButton
                  variant="ghost"
                  size="icon"
                  onClick={handleCopyStoragePath}
                  disabled={!currentStoragePath}
                  className="h-8 w-8 shrink-0"
                  tooltipContent={t('modelDownload.copyPath')}
                >
                  <CopyIcon className="size-4" />
                </TooltipButton>
              </div>
              <DataTable
                storageKey="dataset_files"
                query={queryDataset}
                columns={datasetFilescolumns}
              />
            </>
          ),
          scrollable: true,
        },
      ]}
    />
  )
}
