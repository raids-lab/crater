import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'

import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'

import { cn } from '@/lib/utils'

export function HarborVersionBadge({ digest, tag }: { digest: string; tag?: string }) {
  const { t } = useTranslation()
  const { handleCopy } = useCopyToClipboard({
    text: tag ?? digest,
    copyMessage: t(tag ? 'imageBuild.harbor.tagCopied' : 'imageBuild.harbor.digestCopied'),
  })
  return (
    <Badge
      asChild
      variant={tag ? 'secondary' : 'outline'}
      className={cn(
        'hover:bg-accent max-w-full cursor-pointer font-mono font-normal break-all whitespace-normal',
        !tag && 'text-muted-foreground border-dashed'
      )}
    >
      <button
        type="button"
        aria-label={
          tag ? t('imageBuild.harbor.copyTag', { tag }) : t('imageBuild.harbor.copyDigest')
        }
        onClick={handleCopy}
      >
        {tag ?? digest.replace(/^sha256:/, '').slice(0, 12)}
      </button>
    </Badge>
  )
}
