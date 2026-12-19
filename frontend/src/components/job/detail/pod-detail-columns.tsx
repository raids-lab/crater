import type { ColumnDef } from '@tanstack/react-table'

import NodeBadges from '@/components/badge/node-badges'
import PodPhaseLabel from '@/components/badge/pod-phase-badge'
import ResourceBadges from '@/components/badge/resource-badges'
import TooltipCopy from '@/components/label/tooltop-copy'
import { DataTableColumnHeader } from '@/components/query-table/column-header'

interface PodFields {
  phase: string
  terminating?: boolean
  nodename?: string
  ip?: string
  resource?: Record<string, string>
}

export function podDetailColumns<T extends PodFields>(
  label: (key: string) => string
): ColumnDef<T>[] {
  return [
    {
      accessorKey: 'phase',
      header: ({ column }) => <DataTableColumnHeader column={column} title={label('phase')} />,
      cell: ({ row }) => (
        <PodPhaseLabel
          podPhase={row.original.phase}
          nodeName={row.original.nodename}
          terminating={row.original.terminating}
        />
      ),
      filterFn: (row, id, value) => (value as string[]).includes(row.getValue(id)),
    },
    {
      accessorKey: 'ip',
      header: ({ column }) => <DataTableColumnHeader column={column} title={label('ip')} />,
      cell: ({ row }) =>
        row.original.ip ? <TooltipCopy name={row.original.ip} className="font-mono" /> : '—',
      enableSorting: false,
    },
    {
      accessorKey: 'nodename',
      header: ({ column }) => <DataTableColumnHeader column={column} title={label('nodename')} />,
      cell: ({ row }) =>
        row.original.nodename ? <NodeBadges nodes={[row.original.nodename]} /> : '—',
    },
    {
      accessorKey: 'resource',
      header: ({ column }) => <DataTableColumnHeader column={column} title={label('resource')} />,
      cell: ({ row }) => <ResourceBadges resources={row.original.resource} />,
    },
  ]
}
