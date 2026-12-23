import type { UseQueryResult } from '@tanstack/react-query'
import type { ColumnDef, OnChangeFn, VisibilityState } from '@tanstack/react-table'
import { getCoreRowModel, useReactTable } from '@tanstack/react-table'
import type { HTMLAttributes } from 'react'
import { useEffect, useMemo, useRef, useState } from 'react'

import { Checkbox } from '@/components/ui/checkbox'

import type { IPage } from '@/services/types'

import { type RemoteTableState, useClampRemoteTablePage } from '@/hooks/use-remote-table-state'

import { type MultipleHandler } from './pagination'
import { shouldClearRemoteSelection } from './remote-state'
import { DataTableShell } from './shell'
import { type DataTableToolbarConfig } from './toolbar'

interface RemoteDataTableProps<TData, TValue> extends HTMLAttributes<HTMLDivElement> {
  info?: {
    title?: string
    description: string
  }
  query: UseQueryResult<IPage<TData>, Error>
  state: RemoteTableState
  columns: ColumnDef<TData, TValue>[]
  getRowId: (row: TData) => string
  canSelectRow?: (row: TData) => boolean
  toolbarConfig?: DataTableToolbarConfig
  multipleHandlers?: MultipleHandler<TData>[]
  briefChildren?: React.ReactNode
  withI18n?: boolean
  initialColumnVisibility?: VisibilityState
  pageSizeOptions?: number[]
}

export function RemoteDataTable<TData, TValue>({
  info,
  query,
  state,
  columns,
  getRowId,
  canSelectRow,
  toolbarConfig,
  multipleHandlers,
  children,
  briefChildren,
  withI18n = false,
  className,
  initialColumnVisibility = {},
  pageSizeOptions,
}: RemoteDataTableProps<TData, TValue>) {
  const [rowSelection, setRowSelection] = useState({})
  const [columnVisibility, setColumnVisibility] = useState<VisibilityState>(initialColumnVisibility)
  const data = query.isError ? [] : (query.data?.items ?? [])
  const searchPending = state.search.trim() !== (state.params.search ?? '')
  const rowsInactive = searchPending || query.isPlaceholderData || query.isError || query.isPending
  const total =
    !searchPending && query.isSuccess && !query.isPlaceholderData ? query.data.total : undefined
  const previousParams = useRef(state.params)

  const columnsWithSelection = useMemo(() => {
    if (!multipleHandlers?.length) return columns
    return [
      {
        id: 'select',
        header: ({ table }) => (
          <Checkbox
            checked={table.getIsAllPageRowsSelected()}
            onCheckedChange={(value) => table.toggleAllPageRowsSelected(Boolean(value))}
            disabled={rowsInactive || !table.getRowModel().rows.some((row) => row.getCanSelect())}
            hidden={table.getRowModel().rows.length === 0}
          />
        ),
        cell: ({ row }) =>
          canSelectRow && !canSelectRow(row.original) ? null : (
            <Checkbox
              disabled={!row.getCanSelect()}
              checked={!rowsInactive && row.getIsSelected()}
              onCheckedChange={(value) => row.toggleSelected(Boolean(value))}
            />
          ),
        enableSorting: false,
        enableHiding: false,
      } satisfies ColumnDef<TData>,
      ...columns,
    ]
  }, [canSelectRow, columns, multipleHandlers, rowsInactive])

  const handleGlobalFilterChange: OnChangeFn<string> = (updater) => {
    const next = typeof updater === 'function' ? updater(state.search) : updater
    state.setSearch(next)
  }

  const table = useReactTable({
    data,
    columns: columnsWithSelection,
    getRowId,
    pageCount: Math.ceil((total ?? 0) / state.pagination.pageSize),
    state: {
      pagination: state.pagination,
      sorting: state.sorting,
      columnFilters: state.columnFilters,
      globalFilter: state.search,
      columnVisibility,
      rowSelection: rowsInactive ? {} : rowSelection,
    },
    enableRowSelection: (row) =>
      !rowsInactive && Boolean(multipleHandlers?.length) && (canSelectRow?.(row.original) ?? true),
    enableMultiSort: true,
    maxMultiSortColCount: 3,
    autoResetPageIndex: false,
    manualPagination: true,
    manualSorting: true,
    manualFiltering: true,
    onPaginationChange: state.setPagination,
    onSortingChange: state.setSorting,
    onColumnFiltersChange: state.setColumnFilters,
    onGlobalFilterChange: handleGlobalFilterChange,
    onColumnVisibilityChange: setColumnVisibility,
    onRowSelectionChange: setRowSelection,
    getCoreRowModel: getCoreRowModel(),
  })

  useEffect(() => {
    if (shouldClearRemoteSelection(previousParams.current, state.params)) {
      setRowSelection({})
    }
    previousParams.current = state.params
  }, [state.params])

  useClampRemoteTablePage(state, query)

  return (
    <DataTableShell
      table={table}
      info={info}
      toolbarConfig={toolbarConfig}
      multipleHandlers={rowsInactive ? undefined : multipleHandlers}
      rowsInactive={rowsInactive}
      isShowingPlaceholder={query.isPlaceholderData || searchPending}
      briefChildren={briefChildren}
      withI18n={withI18n}
      className={className}
      isLoading={query.isLoading}
      isError={query.isError}
      errorMessage={query.error?.message}
      refetch={() => void query.refetch()}
      dataUpdatedAt={query.dataUpdatedAt}
      totalItems={total}
      pageSizeOptions={pageSizeOptions}
    >
      {children}
    </DataTableShell>
  )
}
