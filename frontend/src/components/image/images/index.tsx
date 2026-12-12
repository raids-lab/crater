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
import { linkOptions } from '@tanstack/react-router'
import { ColumnDef } from '@tanstack/react-table'
import { useAtomValue } from 'jotai'
import { EllipsisVerticalIcon as DotsHorizontalIcon } from 'lucide-react'
import {
  AlertTriangle,
  CheckCheck,
  CopyIcon,
  Globe,
  ImportIcon,
  ListCheck,
  ListTodo,
  Lock,
  SquareCheckBig,
  Tags,
  Trash2Icon,
} from 'lucide-react'
import { type FC, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Badge } from '@/components/ui/badge'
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

import { AgentActionButton } from '@/components/agent/agent-action-button'
import VisibilityBadge, { Visibility, visibilityTypes } from '@/components/badge/visibility-badge'
import { TimeDistance } from '@/components/custom/time-distance'
import ImageLabel from '@/components/label/image-label'
import TooltipLink from '@/components/label/tooltip-link'
import UserLabel from '@/components/label/user-label'
import { DataTableColumnHeader } from '@/components/query-table/column-header'
import { RemoteDataTable } from '@/components/query-table/remote'
import { type RemoteTableParams, buildRemoteQueryKey } from '@/components/query-table/remote-state'
import { DataTableToolbarConfig } from '@/components/query-table/toolbar'

import {
  ImageInfoResponse,
  ImageLinkPair,
  UpdateDescription,
  UpdateImageArch,
  UpdateImageTag,
  apiUserChangeImageDescription,
  apiUserChangeImagePublicStatus,
  apiUserDeleteImageList,
  apiUserListImagePage,
  apiUserUpdateImageArchs,
  apiUserUpdateImageTags,
  getHeader,
} from '@/services/api/imagepack'
import { invalidateImageLists } from '@/services/query/pagination-cache'
import { IPage, IResponse } from '@/services/types'

import useIsAdmin from '@/hooks/use-admin'
import { useRemoteRowAction } from '@/hooks/use-remote-row-action'
import useRemoteTableState from '@/hooks/use-remote-table-state'

import { logger } from '@/utils/loglevel'
import { atomUserInfo } from '@/utils/store'

import { ArchDialog } from './arch-dialog'
import { DeleteDialog } from './delete-dialog'
import { RenameDialog } from './rename-dialog'
import { ImageShareSheet } from './share-image-sheet'
import { StatusDialog } from './status-dialog'
import { TagsDialog } from './tags-dialog'
import { ImageUploadForm } from './upload-form'
import { ValidDialog } from './valid-dialog'

const adminDetailLinkOptions = linkOptions({
  to: '/admin/env/registry/$name',
  params: { name: '' },
  search: { tab: '', id: undefined as number | undefined },
})

const portalDetailLinkOptions = linkOptions({
  to: '/portal/env/registry/$name',
  params: { name: '' },
  search: { tab: '', id: undefined as number | undefined },
})

const toolbarConfig: DataTableToolbarConfig = {
  globalSearch: {
    enabled: true,
  },
  filterOptions: [
    {
      key: 'imageShareStatus',
      title: '可见性',
      option: visibilityTypes,
      remoteFacets: true,
    },
  ],
  getHeader: getHeader,
}

enum Dialogs {
  delete = 'delete',
  status = 'status',
  rename = 'rename',
  valid = 'valid',
  tags = 'tags',
  arch = 'arch',
}

export const Component: FC = () => {
  return (
    <ImageListTable
      apiListImage={apiUserListImagePage}
      apiDeleteImageList={apiUserDeleteImageList}
      apiChangeImagePublicStatus={apiUserChangeImagePublicStatus}
      apiChangeImageDescription={apiUserChangeImageDescription}
      isAdminMode={false}
    />
  )
}

interface ImageListTableProps {
  apiListImage: (
    params: RemoteTableParams,
    signal?: AbortSignal
  ) => Promise<IResponse<IPage<ImageInfoResponse>>>
  apiDeleteImageList: (idList: number[]) => Promise<IResponse<string>>
  apiChangeImagePublicStatus: (id: number) => Promise<IResponse<string>>
  apiChangeImageDescription: (data: UpdateDescription) => Promise<IResponse<string>>
  isAdminMode: boolean
}

export const ImageListTable: FC<ImageListTableProps> = ({
  apiListImage,
  apiDeleteImageList,
  apiChangeImagePublicStatus,
  apiChangeImageDescription,
  isAdminMode,
}) => {
  const queryClient = useQueryClient()
  const { t } = useTranslation()
  const [openUploadSheet, setOpenUploadSheet] = useState(false)
  const isAdminView = useIsAdmin()
  const tableState = useRemoteTableState(`imagelink_${isAdminMode ? 'admin' : 'user'}`, {
    sorting: [{ id: 'createdAt', desc: true }],
  })

  const user = useAtomValue(atomUserInfo)
  const imageInfo = useQuery<IPage<ImageInfoResponse>, Error>({
    queryKey: buildRemoteQueryKey(`imagelink-${isAdminMode ? 'admin' : 'user'}`, tableState.params),
    queryFn: async ({ signal }) => {
      const response = await apiListImage(tableState.params, signal)
      return {
        ...response.data,
        items: response.data.items.map((item) => ({
          ...item,
          visibility: item.imageShareStatus,
          isPublic: item.imageShareStatus == Visibility.Public,
          image: `${item.imageLink} (${item.description})`,
        })),
      }
    },
    placeholderData: keepPreviousData,
  })
  const [selectedLinkPairs, setSelectedLinkPairs, checkImageTargets] = useRemoteRowAction(
    JSON.stringify([isAdminMode, tableState.params]),
    imageInfo,
    (items, links: ImageLinkPair[]) =>
      links.every((link) =>
        items.some((row) => row.ID === link.id && row.imageLink === link.imageLink)
      )
  )

  const refetchImagePackList = async () => {
    try {
      // 并行发送所有异步请求
      await invalidateImageLists(queryClient)
    } catch (error) {
      logger.error('更新查询失败', error)
    }
  }
  const { mutate: deleteUserImageList } = useMutation({
    mutationFn: (idList: number[]) => apiDeleteImageList(idList),
    onSuccess: async () => {
      await refetchImagePackList()
      toast.success('镜像已删除')
    },
  })
  const { mutate: changeImagePublicStatus } = useMutation({
    mutationFn: (id: number) => apiChangeImagePublicStatus(id),
    onSuccess: async () => {
      await refetchImagePackList()
      toast.success('镜像状态更新')
    },
  })
  const { mutate: updateImageDescription } = useMutation({
    mutationFn: (data: { id: number; description: string }) => apiChangeImageDescription(data),
    onSuccess: async () => {
      await refetchImagePackList()
      toast.success('镜像描述已更新')
    },
  })

  const { mutate: updateImageTags } = useMutation({
    mutationFn: (data: { id: number; tags: string[] }) => apiUserUpdateImageTags(data),
    onSuccess: async () => {
      await refetchImagePackList()
      toast.success('镜像标签已更新')
    },
  })

  const { mutate: updateImageArchs } = useMutation({
    mutationFn: (data: { id: number; archs: string[] }) => apiUserUpdateImageArchs(data),
    onSuccess: async () => {
      await refetchImagePackList()
      toast.success('镜像架构已更新')
    },
  })
  const columns: ColumnDef<ImageInfoResponse>[] = [
    {
      accessorKey: 'image',
      header: ({ column }) => <DataTableColumnHeader column={column} title={getHeader('image')} />,
      cell: ({ row }) => {
        if (
          row.original.imageBuildSource === 1 &&
          row.original.imageBuildID &&
          (isAdminView || row.original.userInfo.username === user?.name)
        ) {
          return (
            <TooltipLink
              name={
                <ImageLabel
                  description={row.original.description}
                  url={row.original.imageLink}
                  tags={row.original.tags}
                />
              }
              {...(isAdminView ? adminDetailLinkOptions : portalDetailLinkOptions)}
              params={{ name: row.original.imagepackName }}
              search={{ tab: '', id: row.original.imageBuildID }}
              tooltip={`查看镜像详情`}
            />
          )
        } else {
          return (
            <ImageLabel
              description={row.original.description}
              url={row.original.imageLink}
              tags={row.original.tags}
            />
          )
        }
      },
    },
    {
      id: 'archs',
      accessorKey: 'archs',
      enableSorting: false,
      header: ({ column }) => <DataTableColumnHeader column={column} title={getHeader('archs')} />,
      cell: ({ row }) => {
        const architectures = row.original.archs ?? []
        if (architectures.length === 0) {
          return (
            <span className="text-muted-foreground text-xs">
              {t('imageImport.unknownArchitecture')}
            </span>
          )
        }

        return (
          <div className="flex flex-wrap gap-1">
            {architectures.map((arch, index) => (
              <Badge key={index} variant="outline" className="text-xs">
                {arch}
              </Badge>
            ))}
          </div>
        )
      },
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
      accessorKey: 'imageShareStatus',
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={getHeader('imageShareStatus')} />
      ),
      cell: ({ row }) => {
        const visibilityValue = row.getValue<Visibility>('imageShareStatus')
        return <VisibilityBadge visibility={visibilityValue} />
      },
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
      id: 'actions',
      enableHiding: false,
      cell: ({ row }) => {
        const imageInfo = row.original
        return (
          <Actions
            imageInfo={imageInfo}
            onChangeStatus={changeImagePublicStatus}
            onUpdateDescription={updateImageDescription}
            linkPairs={[
              {
                id: imageInfo.ID,
                imageLink: imageInfo.imageLink,
                description: imageInfo.description,
                creator: imageInfo.userInfo,
              },
            ]}
            onDeleteImageList={deleteUserImageList}
            userName={user?.name || ''}
            isAdminMode={isAdminMode}
            onChangeTags={updateImageTags}
            onChangeArchs={updateImageArchs}
          />
        )
      },
    },
  ]

  return (
    <>
      <RemoteDataTable
        info={{
          title: '镜像列表',
          description: '展示可用的公共或私有镜像，在作业提交时可供选择',
        }}
        query={imageInfo}
        state={tableState}
        getRowId={(row) => String(row.ID)}
        columns={columns}
        toolbarConfig={toolbarConfig}
        className="col-span-3"
        multipleHandlers={[
          {
            title: (rows) => `删除 ${rows.length} 个镜像链接`,
            description: (rows) => (
              <div className="border-destructive/20 bg-destructive/5 rounded-md border px-4 py-3">
                <div className="flex items-start gap-3">
                  <div className="w-full overflow-hidden">
                    <p className="flex items-center gap-2 font-medium">
                      <AlertTriangle className="text-destructive h-4 w-4" />
                      <span className="text-destructive text-sm leading-4">
                        以下镜像创建任务和对应镜像链接将被删除，确认要继续吗？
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
              deleteUserImageList(ids)
            },
            isDanger: true,
          },
          {
            title: (rows) => `检测 ${rows.length} 个镜像链接`,
            description: (rows) => (
              <div className="rounded-md border border-green-600/20 bg-green-600/5 px-4 py-3">
                <div className="flex items-start gap-3">
                  <div className="w-full overflow-hidden">
                    <p className="flex items-center gap-2 font-medium">
                      <SquareCheckBig className="h-4 w-4 text-green-600" />
                      <span className="text-sm leading-4 text-green-600">以下镜像链接将被检测</span>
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
        ]}
      >
        <Dialog
          open={Boolean(selectedLinkPairs)}
          onOpenChange={(open) => !open && setSelectedLinkPairs(null)}
        >
          <DialogContent>
            <ValidDialog
              linkPairs={selectedLinkPairs ?? []}
              onDeleteLinks={(invalidPairs: ImageLinkPair[]) => {
                checkImageTargets()
                deleteUserImageList(
                  isAdminMode
                    ? invalidPairs.map((pair) => pair.id)
                    : invalidPairs
                        .filter((pair) => pair.creator.username === user?.name)
                        .map((pair) => pair.id)
                )
              }}
            />
          </DialogContent>
        </Dialog>
        {!isAdminMode ? (
          <div className="flex gap-2">
            <AgentActionButton
              context={{
                action: 'assist-form',
                title: '镜像导入助手',
                prompt: '说明镜像地址和用途，Agent 将指导导入并可在表单中提出填写建议。',
                route: '/portal/env/images',
              }}
              label="AI 辅助导入"
            />
            <Button
              variant="default"
              className="flex items-center gap-2"
              onClick={() => setOpenUploadSheet(true)}
            >
              <ImportIcon />
              导入镜像
            </Button>
          </div>
        ) : null}
      </RemoteDataTable>
      <ImageUploadForm
        isOpen={openUploadSheet}
        onOpenChange={setOpenUploadSheet}
        title="导入镜像"
        description="导入镜像"
        className="sm:max-w-3xl"
        closeSheet={() => setOpenUploadSheet(false)}
      />
    </>
  )
}

interface ActionsProps {
  imageInfo: ImageInfoResponse
  onChangeStatus: (id: number) => void
  onUpdateDescription: (data: { id: number; description: string }) => void
  linkPairs: ImageLinkPair[]
  onDeleteImageList: (ids: number[]) => void
  userName: string
  isAdminMode: boolean
  onChangeTags: (data: { id: number; tags: string[] }) => void
  onChangeArchs: (data: { id: number; archs: string[] }) => void
}

const Actions: FC<ActionsProps> = ({
  imageInfo,
  onChangeStatus,
  onUpdateDescription,
  linkPairs,
  onDeleteImageList,
  userName,
  isAdminMode,
  onChangeTags,
  onChangeArchs,
}) => {
  const { t } = useTranslation()
  const [openDialog, setOpenDialog] = useState(false)
  const [openShareSheet, setOpenShareSheet] = useState(false)
  const [dialog, setDialog] = useState<Dialogs | undefined>(undefined)
  const isDisabled = !isAdminMode && imageInfo.userInfo.username !== userName
  return (
    <div className="flex flex-row space-x-1">
      <Dialog open={openDialog} onOpenChange={setOpenDialog}>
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
                navigator.clipboard
                  .writeText(imageInfo.imageLink)
                  .then(() => {
                    toast.success('镜像地址已复制到剪贴板')
                  })
                  .catch((err) => {
                    toast.error('复制失败')
                    logger.error('复制失败', err)
                  })
              }}
            >
              <CopyIcon className="text-blue-600" />
              {t('common.copyLink')}
            </DropdownMenuItem>
            <DropdownMenuItem
              onClick={() => {
                setDialog(Dialogs.valid)
                setOpenDialog(true)
              }}
            >
              <CheckCheck className="text-green-600" />
              {t('imageActions.check')}
            </DropdownMenuItem>
            {isAdminMode && (
              <DropdownMenuItem
                disabled={isDisabled}
                onClick={() => {
                  setDialog(Dialogs.status)
                  setOpenDialog(true)
                }}
              >
                {imageInfo.isPublic === true ? (
                  <Lock className="text-amber-600" />
                ) : (
                  <Globe className="text-green-600" />
                )}
                {imageInfo.isPublic === true
                  ? t('imageActions.makePrivate')
                  : t('imageActions.makePublic')}
              </DropdownMenuItem>
            )}
            <DropdownMenuItem
              disabled={isDisabled}
              onClick={() => {
                setOpenShareSheet(true)
              }}
            >
              <ListTodo className="text-green-600" />
              {t('imageActions.share')}
            </DropdownMenuItem>
            <DropdownMenuItem
              disabled={isDisabled}
              onClick={() => {
                setDialog(Dialogs.tags)
                setOpenDialog(true)
              }}
            >
              <Tags className="text-cyan-600" />
              {t('imageActions.labels')}
            </DropdownMenuItem>
            <DropdownMenuItem
              disabled={isDisabled || imageInfo.imageBuildSource === 1}
              onClick={() => {
                setDialog(Dialogs.arch)
                setOpenDialog(true)
              }}
            >
              <SquareCheckBig className="text-indigo-600" />
              {t('imageActions.architecture')}
            </DropdownMenuItem>
            <DropdownMenuItem
              disabled={isDisabled}
              onClick={() => {
                setDialog(Dialogs.rename)
                setOpenDialog(true)
              }}
            >
              <ListCheck className="text-orange-600" />
              {t('common.rename')}
            </DropdownMenuItem>

            <DropdownMenuItem
              disabled={isDisabled}
              onClick={() => {
                setDialog(Dialogs.delete)
                setOpenDialog(true)
              }}
            >
              <Trash2Icon className="text-red-600" />
              {t('common.delete')}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
        <DialogContent>
          {dialog === Dialogs.delete ? (
            <DeleteDialog
              imageLinks={[imageInfo.imageLink]}
              onDeleteImageList={() => onDeleteImageList([imageInfo.ID])}
            />
          ) : dialog === Dialogs.status ? (
            <StatusDialog
              imageLink={imageInfo.imageLink}
              isPublic={imageInfo.isPublic}
              onChange={() => onChangeStatus(imageInfo.ID)}
            />
          ) : dialog === Dialogs.rename ? (
            <RenameDialog
              imageDescription={imageInfo.description}
              onRename={(newDescription) =>
                onUpdateDescription({
                  id: imageInfo.ID,
                  description: newDescription,
                })
              }
            />
          ) : dialog === Dialogs.valid ? (
            <ValidDialog
              linkPairs={linkPairs}
              onDeleteLinks={(invalidPairs: ImageLinkPair[]) => {
                onDeleteImageList(
                  invalidPairs
                    .filter((pair) => pair.creator.username === userName)
                    .map((pair) => pair.id)
                )
              }}
            />
          ) : dialog === Dialogs.tags ? (
            <TagsDialog
              initialTags={imageInfo.tags}
              imageID={imageInfo.ID}
              imageLink={imageInfo.imageLink}
              description={imageInfo.description}
              onSaveTags={(updateData: UpdateImageTag) => {
                onChangeTags(updateData)
              }}
            />
          ) : dialog === Dialogs.arch ? (
            <ArchDialog
              initialArchs={imageInfo.archs}
              imageID={imageInfo.ID}
              imageLink={imageInfo.imageLink}
              description={imageInfo.description}
              onSaveArchs={(updateData: UpdateImageArch) => {
                onChangeArchs(updateData)
              }}
            />
          ) : null}
        </DialogContent>
      </Dialog>
      <ImageShareSheet
        imageID={imageInfo.ID}
        imageName={imageInfo.description}
        title="镜像分享"
        description="分享镜像链接到指定的用户或账户"
        isOpen={openShareSheet}
        onOpenChange={setOpenShareSheet}
      ></ImageShareSheet>
    </div>
  )
}
