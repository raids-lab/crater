import type { OccupancyKind } from '@/services/accelerator-occupancy'

// Full class strings so Tailwind can see them.
export const categoryTones: Record<OccupancyKind, { dot: string; bar: string; barActive: string }> =
  {
    allocated: {
      dot: 'bg-primary',
      bar: 'bg-primary/75',
      barActive: 'bg-primary',
    },
    kubectl: {
      dot: 'bg-highlight-purple',
      bar: 'bg-highlight-purple/75',
      barActive: 'bg-highlight-purple',
    },
    docker: {
      dot: 'bg-highlight-orange',
      bar: 'bg-highlight-orange/75',
      barActive: 'bg-highlight-orange',
    },
    direct: {
      dot: 'bg-highlight-emerald',
      bar: 'bg-highlight-emerald/75',
      barActive: 'bg-highlight-emerald',
    },
  }

/** Label column + card track; every row uses it so card columns line up. */
export const layerRowClass =
  'grid grid-cols-1 gap-x-4 gap-y-1.5 @min-[40rem]/layers:grid-cols-[minmax(0,15rem)_minmax(0,1fr)] @min-[40rem]/layers:items-center'
