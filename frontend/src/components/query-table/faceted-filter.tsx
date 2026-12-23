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
import { Column } from '@tanstack/react-table'
import { CheckIcon, ListFilter } from 'lucide-react'
import * as React from 'react'
import { useEffect, useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandItem,
  CommandList,
  CommandSeparator,
} from '@/components/ui/command'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { Separator } from '@/components/ui/separator'

import { cn } from '@/lib/utils'

export interface DataTableFacetedFilterOption {
  label: string
  value: string
  icon?: React.ComponentType<{ className?: string }>
  count?: number
}

interface DataTableFacetedFilterProps<TData, TValue> {
  column?: Column<TData, TValue>
  title?: string
  options?: DataTableFacetedFilterOption[]
  defaultValues?: string[]
  remoteFacets?: boolean
  showZeroCountOptions?: boolean
}

export function DataTableFacetedFilter<TData, TValue>({
  column,
  title,
  options: rawOptions,
  defaultValues,
  remoteFacets = false,
  showZeroCountOptions = false,
}: DataTableFacetedFilterProps<TData, TValue>) {
  const { t } = useTranslation()
  const facets = column?.getFacetedUniqueValues()
  const selectedValues = new Set(column?.getFilterValue() as string[])
  const defaultValuesApplied = React.useRef(false)

  useEffect(() => {
    if (!column || !defaultValues || defaultValuesApplied.current) {
      return
    }
    defaultValuesApplied.current = true

    if (column.getFilterValue() === undefined) {
      column.setFilterValue(defaultValues)
    }
  }, [defaultValues, column])

  const options = useMemo(() => {
    if (!rawOptions || rawOptions.length === 0) {
      return facets
        ? Array.from(facets.keys())
            .filter((value) => !!value)
            .map(
              (value) =>
                ({
                  label: value,
                  value,
                }) as DataTableFacetedFilterOption
            )
        : []
    }
    return rawOptions
  }, [facets, rawOptions])

  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button
          variant="outline"
          size="sm"
          className="h-9 border-dashed"
          disabled={!remoteFacets && !showZeroCountOptions && facets?.size === 0}
        >
          <ListFilter className="size-4" />
          <span className="text-xs">{title}</span>
          {selectedValues?.size > 0 && (
            <>
              <Separator orientation="vertical" className="h-4" />
              <Badge variant="secondary" className="rounded-sm px-1 font-normal lg:hidden">
                {selectedValues.size}
              </Badge>
              <div className="hidden space-x-1 lg:flex">
                {selectedValues.size > 2 ? (
                  <Badge variant="secondary" className="rounded-sm px-1 font-normal">
                    {t('dataTableFacetedFilter.selected', {
                      count: selectedValues.size,
                    })}
                  </Badge>
                ) : (
                  options
                    .filter((option) => selectedValues.has(option.value))
                    .map((option) => (
                      <Badge
                        variant="secondary"
                        key={option.value}
                        className="rounded-sm px-1 font-normal"
                      >
                        {option.label}
                      </Badge>
                    ))
                )}
              </div>
            </>
          )}
        </Button>
      </PopoverTrigger>
      <PopoverContent className="w-[200px] p-0" align="start">
        <Command shouldFilter={false}>
          <CommandList>
            <CommandEmpty>{t('dataTableFacetedFilter.noResults')}</CommandEmpty>
            <CommandGroup>
              {options
                .filter((option) =>
                  remoteFacets
                    ? showZeroCountOptions ||
                      option.count === undefined ||
                      option.count > 0 ||
                      selectedValues.has(option.value)
                    : showZeroCountOptions || 0 < (facets?.get(option.value) || 0)
                )
                .map((option) => {
                  const isSelected = selectedValues.has(option.value)
                  const count = remoteFacets ? option.count : (facets?.get(option.value) ?? 0)
                  return (
                    <CommandItem
                      key={option.value}
                      onSelect={() => {
                        if (isSelected) {
                          selectedValues.delete(option.value)
                        } else {
                          selectedValues.add(option.value)
                        }
                        const filterValues = Array.from(selectedValues)
                        column?.setFilterValue(filterValues.length ? filterValues : undefined)
                      }}
                    >
                      <div
                        className={cn(
                          'border-primary flex size-4 items-center justify-center rounded-sm border',
                          isSelected
                            ? 'bg-primary text-primary-foreground'
                            : 'opacity-50 [&_svg]:invisible'
                        )}
                      >
                        <CheckIcon className={cn('text-primary-foreground size-4')} />
                      </div>
                      {option.icon && <option.icon className="text-muted-foreground mr-2 size-4" />}
                      <span>{option.label}</span>
                      {count !== undefined && (
                        <span className="ml-auto flex size-4 items-center justify-center font-mono text-xs">
                          {count}
                        </span>
                      )}
                    </CommandItem>
                  )
                })}
            </CommandGroup>
            {selectedValues.size > 0 && (
              <>
                <CommandSeparator />
                <CommandGroup>
                  <CommandItem
                    onSelect={() => column?.setFilterValue(undefined)}
                    className="justify-center text-center"
                  >
                    {t('dataTableFacetedFilter.clearFilter')}
                  </CommandItem>
                </CommandGroup>
              </>
            )}
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}
