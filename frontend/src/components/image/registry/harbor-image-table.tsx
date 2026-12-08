import { type UseQueryResult, useMutation, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { type ColumnDef } from '@tanstack/react-table'
import { ChevronRightIcon, PackageIcon } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'

import { TimeDistance } from '@/components/custom/time-distance'
import { ImageArchitectureBadges } from '@/components/image/image-architecture-badges'
import { DataTable } from '@/components/query-table'
import { DataTableColumnHeader } from '@/components/query-table/column-header'
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui-custom/alert-dialog'

import {
  type HarborImage,
  type HarborImageDeletion,
  type HarborImageList,
  type HarborImageRegistration,
  apiDeleteHarborImage,
  harborImageReference,
} from '@/services/api/imagepack'
import { getApiErrorData, markApiErrorHandled } from '@/services/client'
import { invalidateImageLists } from '@/services/query/pagination-cache'

import { formatBytes } from '@/utils/formatter'

import { cn } from '@/lib/utils'

import { ImageUploadForm } from '../images/upload-form'
import { HarborTagDialog } from './harbor-tag-dialog'
import { HarborVersionActions } from './harbor-version-actions'
import { HarborVersionBadge } from './harbor-version-badge'

type RepositoryRow = {
  kind: 'repository'
  name: string
  versions: [HarborImage, ...HarborImage[]]
  subRows: VersionRow[]
}

type VersionRow = {
  kind: 'version'
  image: HarborImage
}

type HarborRow = RepositoryRow | VersionRow

function groupByRepository(images: HarborImage[] = []): RepositoryRow[] {
  const repositories = new Map<string, RepositoryRow>()
  for (const image of images) {
    const version: VersionRow = { kind: 'version', image }
    const repository = repositories.get(image.repository)
    if (repository) {
      repository.versions.push(image)
      repository.subRows.push(version)
    } else {
      repositories.set(image.repository, {
        kind: 'repository',
        name: image.repository,
        versions: [image],
        subRows: [version],
      })
    }
  }
  return [...repositories.values()]
}

const sourceColors: Record<HarborImage['source'], string> = {
  platform: 'text-highlight-purple bg-highlight-purple/20',
  harbor: 'text-highlight-sky bg-highlight-sky/20',
  unknown: 'text-highlight-slate bg-highlight-slate/20',
}

// Stable per-repository accent so neighbouring repositories are easy to tell apart.
const repositoryAccents = [
  'text-highlight-blue bg-highlight-blue/15',
  'text-highlight-purple bg-highlight-purple/15',
  'text-highlight-emerald bg-highlight-emerald/15',
  'text-highlight-orange bg-highlight-orange/15',
  'text-highlight-pink bg-highlight-pink/15',
  'text-highlight-cyan bg-highlight-cyan/15',
]

function repositoryAccent(name: string) {
  let hash = 0
  for (const char of name) hash = (hash * 31 + char.charCodeAt(0)) | 0
  return repositoryAccents[Math.abs(hash) % repositoryAccents.length]
}

function SourceBadge({ image }: { image: HarborImage }) {
  const { t } = useTranslation()
  const label = t(`imageBuild.harbor.source.${image.source}`)
  return (
    <Badge
      variant="outline"
      asChild={!!image.build}
      className={cn('border-none', sourceColors[image.source])}
    >
      {image.build ? (
        <Link
          to="/portal/env/registry/$name"
          params={{ name: image.build.name }}
          search={{ id: image.build.id }}
          className="hover:underline"
        >
          {label}
        </Link>
      ) : (
        label
      )}
    </Badge>
  )
}

export function HarborImageTable({
  inventory,
}: {
  inventory: UseQueryResult<HarborImageList, Error>
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const images = inventory.data?.images
  const repositories = useMemo(() => groupByRepository(images), [images])
  const [importImage, setImportImage] = useState<HarborImage | null>(null)
  const [editRecord, setEditRecord] = useState<HarborImageRegistration | null>(null)
  const [tagImage, setTagImage] = useState<HarborImage | null>(null)
  const [deletion, setDeletion] = useState<HarborImageDeletion | null>(null)
  const { mutate, isPending, error, reset } = useMutation({
    mutationFn: apiDeleteHarborImage,
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['imagepack', 'quota'] }),
        invalidateImageLists(queryClient),
      ])
      setDeletion(null)
      toast.success(t('imageBuild.harbor.deleted'))
    },
    onError: (failure) => markApiErrorHandled(failure),
  })

  function openDeletion(image: HarborImage, tag?: string) {
    reset()
    const version = { repository: image.repository, digest: image.digest }
    setDeletion(
      tag === undefined ? { ...version, action: 'version' } : { ...version, action: 'tag', tag }
    )
  }

  const projectPath = `${inventory.data?.registry}/${inventory.data?.project}`
  const versionsHeader = `${t('imageBuild.harbor.versions')} / ${t('imageBuild.harbor.architecture')}`

  const columns: ColumnDef<HarborRow>[] = [
    {
      id: 'repository',
      // Version rows also carry the repository name so a repository search keeps all its versions.
      accessorFn: (row) => {
        const versions = row.kind === 'repository' ? row.versions : [row.image]
        return [
          row.kind === 'repository' ? row.name : row.image.repository,
          ...versions.flatMap((image) => [...image.tags, image.digest, image.build?.description]),
        ].join(' ')
      },
      enableHiding: false,
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('imageBuild.harbor.repository')} />
      ),
      cell: ({ row }) => {
        const data = row.original
        if (data.kind === 'repository') {
          return (
            <Button
              type="button"
              variant="ghost"
              aria-expanded={row.getIsExpanded()}
              onClick={row.getToggleExpandedHandler()}
              className="group h-auto w-full justify-start gap-2 px-0 py-0 text-left whitespace-normal hover:bg-transparent"
            >
              <span
                aria-hidden="true"
                className={cn(
                  'flex size-8 shrink-0 items-center justify-center rounded-md',
                  repositoryAccent(data.name)
                )}
              >
                <PackageIcon className="size-4" />
              </span>
              <span className="min-w-0 font-medium wrap-anywhere">{data.name}</span>
              <ChevronRightIcon
                aria-hidden="true"
                className="text-muted-foreground transition-transform group-aria-expanded:rotate-90"
              />
            </Button>
          )
        }
        const { image } = data
        const registered = Boolean(image.registrations?.length)
        return (
          <div className="flex min-w-0 flex-wrap items-center gap-1.5 pl-5 @min-[31rem]/harbor:pl-10">
            {image.tags.length > 0 ? (
              image.tags.map((tag) => (
                <HarborVersionBadge key={tag} digest={image.digest} tag={tag} />
              ))
            ) : (
              <Badge variant="outline" className="bg-highlight-amber/20 border-none text-amber-600">
                {t('imageBuild.harbor.untagged')}
              </Badge>
            )}
            <HarborVersionBadge digest={image.digest} />
            <Badge
              variant="outline"
              className={cn(
                'max-w-full whitespace-normal',
                registered
                  ? 'text-highlight-emerald bg-highlight-emerald/15 border-transparent'
                  : 'text-muted-foreground'
              )}
            >
              {t(registered ? 'imageBuild.harbor.registered' : 'imageBuild.harbor.unregistered')}
            </Badge>
          </div>
        )
      },
    },
    {
      id: 'source',
      accessorFn: (row) =>
        row.kind === 'repository'
          ? [...new Set(row.versions.map((image) => image.source))].join(' ')
          : row.image.source,
      enableGlobalFilter: false,
      meta: { className: 'hidden w-28 @min-[42rem]/harbor:table-cell' },
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('imageBuild.harbor.source')} />
      ),
      cell: ({ row }) => {
        const data = row.original
        if (data.kind === 'version') return <SourceBadge image={data.image} />
        const sources = new Map(data.versions.map((image) => [image.source, image]))
        return (
          <div className="flex flex-wrap gap-1">
            {[...sources.values()].map((image) => (
              <Badge
                key={image.source}
                variant="outline"
                className={cn('border-none', sourceColors[image.source])}
              >
                {t(`imageBuild.harbor.source.${image.source}`)}
              </Badge>
            ))}
          </div>
        )
      },
    },
    {
      id: 'versions',
      accessorFn: (row) => (row.kind === 'repository' ? row.versions.length : undefined),
      sortUndefined: 'last',
      enableGlobalFilter: false,
      meta: { className: 'w-28 @min-[36rem]/harbor:w-32' },
      header: ({ column }) => (
        <DataTableColumnHeader
          column={column}
          title={versionsHeader}
          className="-mx-3 [&_button]:ml-0 [&_button]:h-auto [&_button]:max-w-full [&_button]:min-w-0 [&_button]:px-2 [&_button]:text-left [&_button]:whitespace-normal"
        />
      ),
      cell: ({ row }) =>
        row.original.kind === 'repository' ? (
          <Badge
            variant="outline"
            className="text-highlight-blue bg-highlight-blue/20 border-none tabular-nums"
          >
            {row.original.versions.length}
          </Badge>
        ) : (
          <ImageArchitectureBadges architectures={row.original.image.architectures} />
        ),
    },
    {
      id: 'size',
      accessorFn: (row) => (row.kind === 'version' ? row.image.size : undefined),
      sortUndefined: 'last',
      enableGlobalFilter: false,
      meta: { className: 'hidden w-24 @min-[36rem]/harbor:table-cell' },
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('imageBuild.harbor.size')} />
      ),
      cell: ({ row }) =>
        row.original.kind === 'version' && (
          <Badge variant="secondary" className="font-mono font-normal tabular-nums">
            {formatBytes(row.original.image.size)}
          </Badge>
        ),
    },
    {
      id: 'latestPush',
      accessorFn: (row) =>
        Date.parse(row.kind === 'repository' ? row.versions[0].pushedAt : row.image.pushedAt),
      enableGlobalFilter: false,
      meta: { className: 'hidden w-28 @min-[30rem]/harbor:table-cell' },
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('imageBuild.harbor.latestPush')} />
      ),
      cell: ({ row }) => (
        <TimeDistance
          date={
            row.original.kind === 'repository'
              ? row.original.versions[0].pushedAt
              : row.original.image.pushedAt
          }
        />
      ),
    },
    {
      id: 'actions',
      enableHiding: false,
      enableSorting: false,
      meta: { className: 'w-16 pr-4 lg:w-40 lg:pr-28' },
      cell: ({ row }) =>
        row.original.kind === 'version' && (
          <HarborVersionActions
            image={row.original.image}
            projectPath={projectPath}
            isDeleting={isPending}
            openAddTag={setTagImage}
            openImport={setImportImage}
            openEdit={setEditRecord}
            openDeletion={openDeletion}
          />
        ),
    },
  ]

  const repository = deletion && `${inventory.data?.project}/${deletion.repository}`
  return (
    <>
      <DataTable
        storageKey="harbor-image-repositories"
        className="@container/harbor [&_[data-slot=table]]:table-fixed [html:has(&)]:[scrollbar-gutter:stable]"
        query={{
          ...inventory,
          data: inventory.isError ? undefined : repositories,
          refetch: () => {
            void inventory.refetch()
            void queryClient.invalidateQueries({ queryKey: ['imagepack', 'quota'] })
          },
        }}
        columns={columns}
        getRowId={(row) =>
          row.kind === 'repository'
            ? `repository:${row.name}`
            : `version:${row.image.repository}@${row.image.digest}`
        }
        getSubRows={(row) => (row.kind === 'repository' ? row.subRows : undefined)}
        toolbarConfig={{
          globalSearch: { enabled: true, placeholder: t('imageBuild.harbor.search') },
          filterOptions: [],
          getHeader: (id) => (id === 'versions' ? versionsHeader : t(`imageBuild.harbor.${id}`)),
        }}
        withI18n
      />
      {importImage && (
        <ImageUploadForm
          isOpen
          onOpenChange={(open) => !open && setImportImage(null)}
          title={t('imageBuild.harbor.importImage')}
          className="sm:max-w-3xl"
          closeSheet={() => setImportImage(null)}
          initialImage={{
            imageLink: harborImageReference(projectPath, importImage),
            description: importImage.repository,
            harborVersion: { repository: importImage.repository, digest: importImage.digest },
            harborArchitectures: importImage.architectures,
            tags: inventory.data?.importTags?.[importImage.repository]?.map((value) => ({ value })),
            referenceOptions: importImage.tags.map((tag) => ({
              label: tag,
              value: harborImageReference(projectPath, importImage, tag),
            })),
          }}
        />
      )}
      {editRecord && (
        <ImageUploadForm
          isOpen
          onOpenChange={(open) => !open && setEditRecord(null)}
          title={t('imageBuild.harbor.editRecord')}
          className="sm:max-w-3xl"
          closeSheet={() => setEditRecord(null)}
          initialImage={{
            recordId: editRecord.id,
            imageLink: editRecord.imageLink,
            description: editRecord.description,
            tags: editRecord.tags?.map((value) => ({ value })),
          }}
        />
      )}
      {tagImage && <HarborTagDialog image={tagImage} onClose={() => setTagImage(null)} />}
      <AlertDialog
        open={deletion !== null}
        onOpenChange={(open) => {
          if (!open && !isPending) setDeletion(null)
        }}
      >
        <AlertDialogContent>
          {deletion && (
            <>
              <AlertDialogHeader>
                <AlertDialogTitle>
                  {t(
                    deletion.action === 'tag'
                      ? 'imageBuild.harbor.deleteTag'
                      : 'imageBuild.harbor.deleteVersion'
                  )}
                </AlertDialogTitle>
                <AlertDialogDescription className="break-all">
                  {deletion.action === 'tag'
                    ? t('imageBuild.harbor.confirmTag', {
                        reference: `${repository}:${deletion.tag}`,
                      })
                    : t('imageBuild.harbor.confirmVersion', {
                        reference: `${repository}@${deletion.digest}`,
                      })}
                </AlertDialogDescription>
              </AlertDialogHeader>
              {error && (
                <p role="alert" className="text-destructive text-sm">
                  {getApiErrorData(error)?.msg || t('imageBuild.harbor.deleteFailed')}
                </p>
              )}
              <AlertDialogFooter>
                <AlertDialogCancel disabled={isPending}>{t('common.cancel')}</AlertDialogCancel>
                <Button
                  type="button"
                  variant="destructive"
                  disabled={isPending}
                  onClick={() => mutate(deletion)}
                >
                  {t(isPending ? 'imageBuild.harbor.deleting' : 'common.delete')}
                </Button>
              </AlertDialogFooter>
            </>
          )}
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}
