import { Badge } from '@/components/ui/badge'

export function ImageArchitectureBadges({ architectures }: { architectures?: string[] | null }) {
  if (!architectures?.length) return null

  return (
    <div className="flex min-w-0 flex-wrap gap-1">
      {architectures.map((architecture, index) => (
        <Badge key={index} variant="outline" className="max-w-full break-all whitespace-normal">
          {architecture}
        </Badge>
      ))}
    </div>
  )
}
