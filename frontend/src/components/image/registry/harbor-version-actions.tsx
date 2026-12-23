import {
  CopyIcon,
  EllipsisVerticalIcon,
  ImportIcon,
  PencilIcon,
  PlusIcon,
  TagIcon,
  Trash2Icon,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuPortal,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'

import {
  type HarborImage,
  type HarborImageRegistration,
  harborImageReference,
} from '@/services/api/imagepack'

import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'
import { useIsMobile } from '@/hooks/use-mobile'

export function HarborVersionActions({
  image,
  projectPath,
  isDeleting,
  openAddTag,
  openImport,
  openEdit,
  openDeletion,
}: {
  image: HarborImage
  projectPath: string
  isDeleting: boolean
  openAddTag: (image: HarborImage) => void
  openImport: (image: HarborImage) => void
  openEdit: (record: HarborImageRegistration) => void
  openDeletion: (image: HarborImage, tag?: string) => void
}) {
  const { t } = useTranslation()
  const isMobile = useIsMobile()
  const registrations = image.registrations ?? []
  const { handleCopy } = useCopyToClipboard({
    text: harborImageReference(projectPath, image),
    copyMessage: t('imageBuild.harbor.referenceCopied'),
  })
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" className="h-8 w-8 p-0">
          <span className="sr-only">{t('common.openMenu')}</span>
          <EllipsisVerticalIcon className="size-4" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" alignOffset={isMobile ? 0 : 24}>
        <DropdownMenuLabel className="text-muted-foreground text-xs">
          {t('common.actions')}
        </DropdownMenuLabel>
        <DropdownMenuItem onSelect={handleCopy}>
          <CopyIcon className="text-highlight-blue" />
          {t('imageBuild.harbor.copyReference')}
        </DropdownMenuItem>
        {registrations.length === 0 ? (
          <DropdownMenuItem onSelect={() => openImport(image)}>
            <ImportIcon />
            {t('imageBuild.harbor.importImage')}
          </DropdownMenuItem>
        ) : registrations.length === 1 ? (
          <DropdownMenuItem onSelect={() => openEdit(registrations[0])}>
            <PencilIcon />
            {t('imageBuild.harbor.editRecordAction')}
          </DropdownMenuItem>
        ) : (
          <DropdownMenuSub>
            <DropdownMenuSubTrigger className="gap-2">
              <PencilIcon className="size-4" />
              {t('imageBuild.harbor.editRecordAction')}
            </DropdownMenuSubTrigger>
            <DropdownMenuPortal>
              <DropdownMenuSubContent className="max-h-64 max-w-40 overflow-y-auto max-[360px]:max-w-32">
                {registrations.map((record) => (
                  <DropdownMenuItem
                    key={record.id}
                    className="block break-all"
                    onSelect={() => openEdit(record)}
                  >
                    {record.description && <span className="block">{record.description}</span>}
                    <span className="text-muted-foreground font-mono text-xs">
                      {record.imageLink
                        .split('/')
                        .at(-1)
                        ?.replace(/@sha256:([a-f0-9]{12})[a-f0-9]+$/, '@$1')}
                    </span>
                  </DropdownMenuItem>
                ))}
              </DropdownMenuSubContent>
            </DropdownMenuPortal>
          </DropdownMenuSub>
        )}
        <DropdownMenuItem disabled={isDeleting} onSelect={() => openAddTag(image)}>
          <PlusIcon className="text-highlight-blue" />
          {t('imageBuild.harbor.addTag')}
        </DropdownMenuItem>
        {image.tags.length > 0 && (
          <DropdownMenuSub>
            <DropdownMenuSubTrigger disabled={isDeleting} className="gap-2">
              <TagIcon className="text-highlight-orange size-4" />
              {t('imageBuild.harbor.deleteTag')}
            </DropdownMenuSubTrigger>
            <DropdownMenuPortal>
              <DropdownMenuSubContent className="max-h-64 max-w-40 overflow-y-auto max-[360px]:max-w-32">
                {image.tags.map((tag) => (
                  <DropdownMenuItem
                    key={tag}
                    className="font-mono text-xs break-all"
                    onSelect={() => openDeletion(image, tag)}
                  >
                    {tag}
                  </DropdownMenuItem>
                ))}
              </DropdownMenuSubContent>
            </DropdownMenuPortal>
          </DropdownMenuSub>
        )}
        <DropdownMenuItem disabled={isDeleting} onSelect={() => openDeletion(image)}>
          <Trash2Icon className="text-destructive" />
          {t('imageBuild.harbor.deleteVersion')}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
