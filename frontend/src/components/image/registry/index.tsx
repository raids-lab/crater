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
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { ColumnDef } from '@tanstack/react-table'
import { useAtomValue } from 'jotai'
import { CopyIcon, EllipsisVerticalIcon as DotsHorizontalIcon } from 'lucide-react'
import {
  AlertTriangle,
  CheckCheck,
  CircleX,
  DatabaseIcon,
  InfoIcon,
  PackagePlusIcon,
  RedoDotIcon,
  SquareCheckBig,
  Trash2Icon,
} from 'lucide-react'
import { type FC, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Dialog, DialogContent } from '@/components/ui/dialog'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { ScrollArea } from '@/components/ui/scroll-area'
import { Separator } from '@/components/ui/separator'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import ImagePhaseBadge from '@/components/badge/image-phase-badge'
import DocsButton from '@/components/button/docs-button'
import ListedButton from '@/components/button/listed-button'
import { TimeDistance } from '@/components/custom/time-distance'
import { ImageArchitectureBadges } from '@/components/image/image-architecture-badges'
import { JobClientCell } from '@/components/job/job-client-column'
import ImageLabel from '@/components/label/image-label'
import TooltipLink from '@/components/label/tooltip-link'
import UserLabel from '@/components/label/user-label'
import PageTitle from '@/components/layout/page-title'
import { DataTableColumnHeader } from '@/components/query-table/column-header'
import { type MultipleHandler } from '@/components/query-table/pagination'
import { RemoteDataTable } from '@/components/query-table/remote'
import { type RemoteTableParams, buildRemoteQueryKey } from '@/components/query-table/remote-state'
import { DataTableToolbarConfig } from '@/components/query-table/toolbar'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from '@/components/ui-custom/alert-dialog'

import {
  ImageBuildRemovalAction,
  ImageLinkPair,
  ImagePackSource,
  ImagePackStatus,
  KanikoInfoResponse,
  apiListHarborImages,
  getHeader,
  imagepackStatuses,
} from '@/services/api/imagepack'
import { getApiErrorData } from '@/services/client'
import { ERROR_RESOURCE_STATUS_ERROR } from '@/services/error_code'
import { accountListQueryKey, accountListQueryOptions } from '@/services/query/account-list-scope'
import {
  harborImagesKey,
  invalidateImageBuildLists,
  invalidateImageLists,
} from '@/services/query/pagination-cache'
import { IPage, IResponse } from '@/services/types'

import { useAccountListScope } from '@/hooks/use-account-list-scope'
import useIsAdmin from '@/hooks/use-admin'
import { useRemoteRowAction } from '@/hooks/use-remote-row-action'
import useRemoteTableState from '@/hooks/use-remote-table-state'

import { formatBytes } from '@/utils/formatter'
import { logger } from '@/utils/loglevel'
import { atomUserInfo } from '@/utils/store'
import { showErrorToast } from '@/utils/toast'

import { ValidDialog } from '../images/valid-dialog'
import { CudaBaseImageSheet } from './cuda-base-image-sheet'
import { DockerfileSheet } from './dockerfile-sheet'
import { EnvdRawSheet } from './envd-raw-sheet'
import { EnvdSheet } from './envd-sheet'
import { HarborImageTable } from './harbor-image-table'
import { HarborPushGuide } from './harbor-push-guide'
import { PipAptSheet } from './pip-apt-sheet'
import { ProjectDetail } from './project-detail'

const toolbarConfig: DataTableToolbarConfig = {
  globalSearch: {
    enabled: true,
    placeholder: '搜索镜像',
  },
  filterOptions: [
    {
      key: 'status',
      title: '状态',
      option: imagepackStatuses,
      remoteFacets: true,
    },
  ],
  getHeader: getHeader,
}

interface KanikoListTableProps {
  apiListKaniko: (
    params: RemoteTableParams,
    signal?: AbortSignal
  ) => Promise<IResponse<IPage<KanikoInfoResponse>>>
  apiRemoveKanikoList: (
    idList: number[],
    action: ImageBuildRemovalAction
  ) => Promise<IResponse<string>>
  isAdminMode: boolean
}

export const KanikoListTable: FC<KanikoListTableProps> = ({
  apiListKaniko,
  apiRemoveKanikoList,
  isAdminMode,
}) => {
  const queryClient = useQueryClient()
  const [openPipAptSheet, setOpenPipAptSheet] = useState(false)
  const [openDockerfileSheet, setOpenDockerfileSheet] = useState(false)
  const [openEnvdSheet, setOpenEnvdSheet] = useState(false)
  const [openEnvdRawSheet, setOpenEnvdRawSheet] = useState(false)
  const [openCudaBaseImageSheet, setOpenCudaBaseImageSheet] = useState(false)
  const [imagePackName, setImagePackName] = useState<string>('')
  const { t } = useTranslation()
  const navigate = useNavigate()
  const isAdmin = useIsAdmin()
  const user = useAtomValue(atomUserInfo)
  const [view, setView] = useState('harbor')
  const tableState = useRemoteTableState(`image_registry_${isAdminMode ? 'admin' : 'user'}`, {
    sorting: [{ id: 'createdAt', desc: true }],
  })

  const imageQuery = useQuery<IPage<KanikoInfoResponse>, Error>({
    queryKey: buildRemoteQueryKey(`imagepack-${isAdminMode ? 'admin' : 'user'}`, tableState.params),
    queryFn: async ({ signal }) => {
      const response = await apiListKaniko(tableState.params, signal)
      return {
        ...response.data,
        items: response.data.items.map((item) => ({
          ...item,
          image: `${item.imageLink} (${item.description})`,
        })),
      }
    },
    placeholderData: keepPreviousData,
    enabled: isAdminMode || view === 'builds',
  })
  const [selectedLinkPairs, setSelectedLinkPairs, checkImageTargets] = useRemoteRowAction(
    JSON.stringify([isAdminMode, tableState.params]),
    imageQuery,
    (items, links: ImageLinkPair[]) =>
      links.every((link) =>
        items.some((row) => row.ID === link.id && row.imageLink === link.imageLink)
      )
  )
  const { scope, isCurrentScope } = useAccountListScope()
  const inventory = useQuery({
    ...accountListQueryOptions(
      accountListQueryKey(harborImagesKey, scope ?? ''),
      isCurrentScope,
      (signal) => apiListHarborImages(signal).then((response) => response.data)
    ),
    enabled: !isAdminMode && Boolean(scope),
  })
  const refetchImagePackList = async () => {
    try {
      // 并行发送所有异步请求
      await invalidateImageBuildLists(queryClient)
    } catch (error) {
      logger.error('更新查询失败', error)
    }
  }

  // 统一的移除函数(删除和取消都使用这个)
  const { mutate: removeKaniko, isPending } = useMutation({
    mutationFn: ({ idList, action }: { idList: number[]; action: ImageBuildRemovalAction }) =>
      apiRemoveKanikoList(idList, action),
    onSuccess: async (_, variables) => {
      // 只在取消操作时等待1.5秒让后端有足够时间更新数据
      if (variables.action === 'cancel') {
        await new Promise((resolve) => setTimeout(resolve, 2000))
      }

      await refetchImagePackList()
      if (variables.action === 'cancel') {
        toast.success('已取消构建任务')
      } else {
        if (variables.action === 'delete') await invalidateImageLists(queryClient)
        toast.success(
          t(
            variables.action === 'delete'
              ? 'imageBuild.harbor.deleted'
              : 'imageBuild.harbor.recordDeleted'
          )
        )
      }
    },
    onError: async (error) => {
      showErrorToast(error)
      if (getApiErrorData(error)?.code === ERROR_RESOURCE_STATUS_ERROR) {
        await refetchImagePackList()
      }
    },
  })

  let columns: ColumnDef<KanikoInfoResponse>[] = [
    {
      accessorKey: 'image',
      header: ({ column }) => <DataTableColumnHeader column={column} title={getHeader('image')} />,
      cell: ({ row }) => (
        <TooltipLink
          name={
            <ImageLabel
              description={row.original.description}
              url={row.original.imageLink}
              tags={row.original.tags}
            />
          }
          to={`${row.original.imagepackName}`}
          search={{ id: row.original.ID }}
          tooltip={`查看镜像详情`}
        />
      ),
    },
    {
      id: 'archs',
      accessorKey: 'archs',
      enableSorting: false,
      header: ({ column }) => <DataTableColumnHeader column={column} title={getHeader('archs')} />,
      cell: ({ row }) => <ImageArchitectureBadges architectures={row.original.archs} />,
    },
    {
      id: 'userInfo',
      accessorKey: 'userInfo',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={getHeader('userInfo')} />
      ),
      cell: ({ row }) => <UserLabel info={row.original.userInfo} />,
    },
    {
      id: 'clientInfo',
      enableSorting: false,
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('jobs.clientType')} />
      ),
      cell: ({ row }) => <JobClientCell clientInfo={row.original.clientInfo} />,
    },
    {
      accessorKey: 'createdAt',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={getHeader('createdAt')} />
      ),
      cell: ({ row }) => {
        return <TimeDistance date={row.getValue('createdAt')}></TimeDistance>
      },
      sortingFn: 'datetime',
    },
    {
      accessorKey: 'status',
      header: ({ column }) => <DataTableColumnHeader column={column} title={getHeader('status')} />,
      cell: ({ row }) => {
        return <ImagePhaseBadge status={row.getValue<ImagePackStatus>('status')} />
      },
      filterFn: (row, id, value) => {
        return (value as string[]).includes(row.getValue(id))
      },
    },
    {
      accessorKey: 'size',
      header: ({ column }) => <DataTableColumnHeader column={column} title={getHeader('size')} />,
      cell: ({ row }) => {
        return (
          <>
            {row.getValue<number>('size') > 0 && <span>{formatBytes(row.getValue('size'))}</span>}
          </>
        )
      },
    },
    {
      id: 'actions',
      enableHiding: false,
      cell: ({ row }) => {
        const kanikoInfo = row.original
        const deletesArtifact = isAdminMode && Boolean(kanikoInfo.publishedDigest)
        return (
          <div className="flex flex-row space-x-1">
            <AlertDialog>
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button variant="ghost" className="h-8 w-8 p-0">
                    <span className="sr-only">{t('common.openMenu')}</span>
                    <DotsHorizontalIcon className="size-4" />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuLabel className="text-muted-foreground text-xs">
                    {t('common.actions')}
                  </DropdownMenuLabel>
                  <DropdownMenuItem
                    onClick={() => {
                      // Navigate to registry detail page using proper route structure
                      if (isAdmin) {
                        navigate({
                          to: '/admin/env/registry/$name',
                          params: { name: kanikoInfo.imagepackName },
                          search: { id: kanikoInfo.ID },
                        })
                      } else {
                        navigate({
                          to: '/portal/env/registry/$name',
                          params: { name: kanikoInfo.imagepackName },
                          search: { id: kanikoInfo.ID },
                        })
                      }
                    }}
                  >
                    <InfoIcon className="text-highlight-emerald" />
                    {t('common.details')}
                  </DropdownMenuItem>
                  <DropdownMenuItem
                    onClick={() => {
                      const text = kanikoInfo.imageLink ?? ''
                      if (!text) {
                        toast.error('没有可复制的链接')
                        return
                      }
                      navigator.clipboard
                        .writeText(text)
                        .then(() => toast.success('镜像链接已复制'))
                        .catch((err) => {
                          logger.error('复制镜像链接失败', err)
                          toast.error('复制失败，请手动复制')
                        })
                    }}
                  >
                    <CopyIcon className="text-highlight-blue size-4" />
                    {t('common.copyLink')}
                  </DropdownMenuItem>

                  <DropdownMenuItem
                    onClick={() => {
                      setImagePackName(kanikoInfo.imagepackName)
                      if (kanikoInfo.buildSource === ImagePackSource.EnvdAdvanced) {
                        setOpenEnvdSheet(true)
                      } else if (kanikoInfo.buildSource === ImagePackSource.EnvdRaw) {
                        setOpenEnvdRawSheet(true)
                      } else if (kanikoInfo.buildSource === ImagePackSource.Dockerfile) {
                        setOpenDockerfileSheet(true)
                      } else if (kanikoInfo.buildSource === ImagePackSource.PipApt) {
                        setOpenPipAptSheet(true)
                      } else {
                        toast.error('该镜像不支持克隆')
                      }
                    }}
                  >
                    <RedoDotIcon className="text-highlight-purple size-4" />
                    {t('common.clone')}
                  </DropdownMenuItem>

                  {/* 根据状态显示"取消"或"删除" */}
                  {kanikoInfo.status === 'Finished' ||
                  kanikoInfo.status === 'Failed' ||
                  kanikoInfo.status === 'Canceled' ? (
                    <AlertDialogTrigger asChild>
                      <DropdownMenuItem disabled={isPending}>
                        <Trash2Icon className="text-destructive" />
                        {t(
                          deletesArtifact
                            ? 'imageBuild.harbor.deleteVersion'
                            : 'imageBuild.harbor.deleteRecord'
                        )}
                      </DropdownMenuItem>
                    </AlertDialogTrigger>
                  ) : (
                    <DropdownMenuItem
                      disabled={isPending}
                      onClick={() => {
                        removeKaniko({ idList: [kanikoInfo.ID], action: 'cancel' })
                      }}
                    >
                      <CircleX className="size-4 text-amber-600" />
                      {isPending ? t('common.canceling') : t('common.cancel')}
                    </DropdownMenuItem>
                  )}
                </DropdownMenuContent>
              </DropdownMenu>
              <AlertDialogContent>
                <AlertDialogHeader>
                  <AlertDialogTitle>
                    {t(
                      deletesArtifact
                        ? 'imageBuild.harbor.deleteVersion'
                        : 'imageBuild.harbor.deleteRecord'
                    )}
                  </AlertDialogTitle>
                  <AlertDialogDescription>
                    {deletesArtifact
                      ? t('imageBuild.harbor.confirmVersion', {
                          reference: kanikoInfo.publishedDigest,
                        })
                      : t('imageBuild.harbor.confirmRecordDeletion')}
                  </AlertDialogDescription>
                </AlertDialogHeader>
                <AlertDialogFooter>
                  <AlertDialogCancel disabled={isPending}>取消</AlertDialogCancel>
                  <AlertDialogAction
                    variant="destructive"
                    disabled={isPending}
                    onClick={() => {
                      removeKaniko({
                        idList: [kanikoInfo.ID],
                        action: deletesArtifact ? 'delete' : 'delete-record',
                      })
                    }}
                  >
                    {isPending ? '删除中...' : '删除'}
                  </AlertDialogAction>
                </AlertDialogFooter>
              </AlertDialogContent>
            </AlertDialog>
          </div>
        )
      },
    },
  ]
  columns = columns.filter((column) => column.id !== 'nickName' || isAdminMode)
  const buildTable = (
    <RemoteDataTable
      info={
        isAdminMode
          ? {
              title: '镜像制作',
              description: '支持 Dockerfile 、低代码、快照等方式制作镜像',
            }
          : undefined
      }
      query={imageQuery}
      state={tableState}
      getRowId={(row) => String(row.ID)}
      columns={columns}
      toolbarConfig={toolbarConfig}
      className="lg:col-span-2"
      multipleHandlers={[
        {
          title: (rows) => t('imageBuild.harbor.deleteRecords', { count: rows.length }),
          description: (rows) => (
            <div className="border-destructive/20 bg-destructive/5 rounded-md border px-4 py-3">
              <div className="flex items-start gap-3">
                <div className="w-full overflow-hidden">
                  <p className="flex items-center gap-2 font-medium">
                    <AlertTriangle className="text-destructive h-4 w-4" />
                    <span className="text-destructive text-sm leading-4">
                      {t('imageBuild.harbor.confirmRecordDeletion')}
                    </span>
                  </p>
                  <Separator className="my-2" />
                  <ScrollArea className="h-[200px] w-full overflow-hidden">
                    <div className="p-4">
                      {rows.map((row, index) => (
                        <p key={index} className="text-muted-foreground text-sm">
                          {`『${row.original.description}』`}
                        </p>
                      ))}
                    </div>
                  </ScrollArea>
                </div>
              </div>
            </div>
          ),
          icon: <Trash2Icon className="text-destructive" />,
          handleSubmit: (rows) => {
            const ids = rows.map((row) => row.original.ID)
            removeKaniko({ idList: ids, action: 'delete-record' })
          },
          isDanger: true,
        },
        ...(isAdminMode
          ? ([
              {
                title: (rows) => `检测 ${rows.length} 个镜像链接`,
                description: (rows) => (
                  <div className="rounded-md border border-green-600/20 bg-green-600/5 px-4 py-3">
                    <div className="flex items-start gap-3">
                      <div className="w-full overflow-hidden">
                        <p className="flex items-center gap-2 font-medium">
                          <SquareCheckBig className="h-4 w-4 text-green-600" />
                          <span className="text-sm leading-4 text-green-600">
                            以下镜像链接将被检测
                          </span>
                        </p>
                        <Separator className="my-2" />
                        <ScrollArea className="h-[200px] w-full overflow-hidden">
                          <div className="p-4">
                            {rows.map((row, index) => (
                              <p key={index} className="text-muted-foreground text-sm">
                                {`『${row.original.description}』`}
                              </p>
                            ))}
                          </div>
                        </ScrollArea>
                      </div>
                    </div>
                  </div>
                ),
                icon: <CheckCheck className="text-green-600" />,
                handleSubmit: (rows) => {
                  setSelectedLinkPairs(
                    rows.map((row) => ({
                      id: row.original.ID,
                      imageLink: row.original.imageLink,
                      description: row.original.description,
                      creator: row.original.userInfo,
                    }))
                  )
                },
                isDanger: false,
              },
            ] satisfies MultipleHandler<KanikoInfoResponse>[])
          : []),
      ]}
    >
      {isAdminMode && (
        <div className="flex w-full flex-wrap gap-2 sm:w-auto sm:flex-nowrap sm:gap-3">
          <Button onClick={() => setOpenCudaBaseImageSheet(true)} variant="default">
            <DatabaseIcon />
            导入CUDA Base镜像
          </Button>
        </div>
      )}
    </RemoteDataTable>
  )

  return (
    <>
      {isAdminMode ? (
        buildTable
      ) : (
        <div className="flex min-w-0 flex-col gap-4">
          <PageTitle title={t('navigation.imageCreation')} wrapActions>
            <DocsButton title={t('imageBuild.harbor.docs')} url="image/imageCreate" />
            <ListedButton
              icon={<PackagePlusIcon />}
              renderTitle={(title) => title || t('imageBuild.action')}
              itemTitle={t('imageBuild.method')}
              items={[
                {
                  key: 'envd',
                  title: t('imageBuild.pythonCuda'),
                  action: () => setOpenEnvdSheet(true),
                },
                {
                  key: 'pip-apt',
                  title: t('imageBuild.existingImage'),
                  action: () => setOpenPipAptSheet(true),
                },
                {
                  key: 'dockerfile',
                  title: t('imageBuild.dockerfile'),
                  action: () => setOpenDockerfileSheet(true),
                },
                {
                  key: 'envd-raw',
                  title: t('imageBuild.envd'),
                  action: () => setOpenEnvdRawSheet(true),
                },
              ]}
              cacheKey="imagepack"
            />
          </PageTitle>
          <HarborPushGuide
            registry={inventory.data?.registry}
            project={inventory.data?.project}
            username={user?.name}
          />
          <ProjectDetail inventory={inventory} />
          <Tabs value={view} onValueChange={setView}>
            <TabsList aria-label={t('navigation.imageCreation')}>
              <TabsTrigger value="harbor">{t('imageBuild.harbor.inventory')}</TabsTrigger>
              <TabsTrigger value="builds">{t('imageBuild.harbor.builds')}</TabsTrigger>
            </TabsList>
            <TabsContent value="harbor">
              <HarborImageTable inventory={inventory} />
            </TabsContent>
            <TabsContent value="builds">{buildTable}</TabsContent>
          </Tabs>
        </div>
      )}
      {!isAdminMode ? (
        <div>
          <EnvdSheet
            isOpen={openEnvdSheet}
            onOpenChange={setOpenEnvdSheet}
            title="Python + CUDA 自定义构建"
            description="Python+CUDA指定版本构建"
            className="sm:max-w-3xl"
            closeSheet={() => {
              setOpenEnvdSheet(false)
              setImagePackName('')
              setView('builds')
            }}
            imagePackName={imagePackName}
            setImagePackName={setImagePackName}
          />
          <EnvdRawSheet
            isOpen={openEnvdRawSheet}
            onOpenChange={setOpenEnvdRawSheet}
            title="高级 Envd 构建脚本"
            description="直接编写 Envd 构建脚本，实现更复杂的定制化"
            className="sm:max-w-3xl"
            closeSheet={() => {
              setOpenEnvdRawSheet(false)
              setImagePackName('')
              setView('builds')
            }}
            imagePackName={imagePackName}
            setImagePackName={setImagePackName}
          />
          <PipAptSheet
            isOpen={openPipAptSheet}
            onOpenChange={setOpenPipAptSheet}
            title="基于现有镜像构建"
            description="基于平台提供的基础镜像，快速制作自定义镜像"
            className="sm:max-w-3xl"
            closeSheet={() => {
              setOpenPipAptSheet(false)
              setImagePackName('')
              setView('builds')
            }}
            imagePackName={imagePackName}
            setImagePackName={setImagePackName}
          />
          <DockerfileSheet
            isOpen={openDockerfileSheet}
            onOpenChange={setOpenDockerfileSheet}
            title="基于 Dockerfile 构建镜像"
            description="基于 Dockerfile 制作镜像"
            className="sm:max-w-3xl"
            closeSheet={() => {
              setOpenDockerfileSheet(false)
              setImagePackName('')
              setView('builds')
            }}
            imagePackName={imagePackName}
            setImagePackName={setImagePackName}
          />
        </div>
      ) : null}

      {/* CUDA Base镜像管理Sheet - 只在管理员模式下显示 */}
      {isAdminMode && (
        <CudaBaseImageSheet
          isOpen={openCudaBaseImageSheet}
          onOpenChange={setOpenCudaBaseImageSheet}
          title="CUDA Base镜像管理"
          description="管理系统中的CUDA Base镜像列表"
          className="sm:max-w-2xl"
          closeSheet={() => {
            setOpenCudaBaseImageSheet(false)
          }}
        />
      )}

      <Dialog
        open={Boolean(selectedLinkPairs)}
        onOpenChange={(open) => !open && setSelectedLinkPairs(null)}
      >
        <DialogContent>
          <ValidDialog
            linkPairs={selectedLinkPairs ?? []}
            onDeleteLinks={(invalidPairs: ImageLinkPair[]) => {
              checkImageTargets()
              removeKaniko({
                idList: invalidPairs
                  .filter((pair) => pair.creator.username === user?.name)
                  .map((pair) => pair.id),
                action: 'delete-record',
              })
            }}
          />
        </DialogContent>
      </Dialog>
    </>
  )
}
