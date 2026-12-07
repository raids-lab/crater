// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { CheckIcon, XIcon } from 'lucide-react'
import { type FC, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'

import { apiAdminUpdateResourceUnitPrice } from '@/services/api/billing'
import { invalidateResourceBillingPrices } from '@/services/query/pagination-cache'

import { formatBillingUnitPrice } from '@/utils/billing'

interface UnitPriceCellProps {
  resourceId: number
  unitPrice: number | undefined
  isLoading: boolean
  isError: boolean
}

export function UnitPriceCell({ resourceId, unitPrice, isLoading, isError }: UnitPriceCellProps) {
  const { t } = useTranslation()
  if (isLoading) {
    return <span role="status">{t('resources.unitPrice.loading')}</span>
  }
  if (isError) {
    return (
      <span role="status" className="text-destructive">
        {t('resources.unitPrice.loadError')}
      </span>
    )
  }
  if (unitPrice == null || !Number.isFinite(unitPrice) || unitPrice < 0) {
    return <span role="status">{t('resources.unitPrice.missing')}</span>
  }
  return <EditableUnitPriceCell resourceId={resourceId} unitPrice={unitPrice} />
}

const EditableUnitPriceCell: FC<{ resourceId: number; unitPrice: number }> = ({
  resourceId,
  unitPrice,
}) => {
  const { t, i18n } = useTranslation()
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const [nextPrice, setNextPrice] = useState<number>(unitPrice)
  const isValidPrice =
    Number.isFinite(nextPrice) &&
    nextPrice >= 0 &&
    Math.abs(nextPrice * 100 - Math.round(nextPrice * 100)) < 1e-8

  useEffect(() => {
    setNextPrice(unitPrice)
  }, [unitPrice])

  const { mutate: updateUnitPrice, isPending } = useMutation({
    mutationFn: (next: number) => apiAdminUpdateResourceUnitPrice(resourceId, next),
    onSuccess: async () => {
      await invalidateResourceBillingPrices(queryClient)
      toast.success(
        t('resources.unitPrice.updateSuccess', {
          defaultValue: '资源单价已更新',
        })
      )
      setOpen(false)
    },
  })

  return (
    <div className="flex items-center">
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger asChild>
          <Button
            className="h-auto px-2 py-0.5 font-mono"
            aria-label={t('resources.unitPrice.editTitle')}
            variant="secondary"
          >
            {formatBillingUnitPrice(unitPrice, i18n.resolvedLanguage)}
          </Button>
        </PopoverTrigger>
        <PopoverContent className="w-72 space-y-3 p-4">
          <div className="text-sm font-medium">
            {t('resources.unitPrice.editTitle', {
              defaultValue: '修改小时单价',
            })}
          </div>
          <p className="text-muted-foreground text-xs">资源单价单位为点数 / 单位 / 小时。</p>
          <Input
            type="number"
            aria-label={t('resources.columns.unitPrice')}
            min={0}
            step={0.01}
            value={Number.isFinite(nextPrice) ? nextPrice : ''}
            onChange={(e) => setNextPrice(e.target.valueAsNumber)}
          />
          {!isValidPrice ? (
            <p className="text-destructive text-xs">请输入非负的小时单价，最多保留两位小数。</p>
          ) : null}
          <div className="flex justify-end gap-2">
            <Button
              size="icon"
              variant="outline"
              aria-label={t('common.cancel')}
              className="h-8 w-8"
              onClick={() => {
                setNextPrice(unitPrice)
                setOpen(false)
              }}
            >
              <XIcon className="size-4" />
            </Button>
            <Button
              size="icon"
              className="h-8 w-8"
              aria-label={t('common.save')}
              disabled={isPending || !isValidPrice}
              onClick={() => updateUnitPrice(nextPrice)}
            >
              <CheckIcon className="size-4" />
            </Button>
          </div>
        </PopoverContent>
      </Popover>
    </div>
  )
}
