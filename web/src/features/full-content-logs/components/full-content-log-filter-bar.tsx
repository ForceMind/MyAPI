/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

import {
  ArrowDown01Icon,
  RotateLeft01Icon,
  Search01Icon,
} from '@hugeicons/core-free-icons'
import { HugeiconsIcon } from '@hugeicons/react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { DateTimeRangePicker } from '@/components/date-time-range-picker'
import { ModelConsistencyFilter } from '@/components/model-audit'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useMediaQuery } from '@/hooks'
import { CONSOLE_MOBILE_QUERY } from '@/lib/console-layout'
import dayjs from '@/lib/dayjs'
import { cn } from '@/lib/utils'

import type { FullContentLogFilters, FullContentLogTokenOption } from '../types'

interface FullContentLogFilterBarProps {
  filters: FullContentLogFilters
  onChange: (filters: FullContentLogFilters) => void
  onApply: () => void
  onReset: () => void
  modelOptions: string[]
  tokenOptions: FullContentLogTokenOption[]
}

/**
 * Filters of the saved request list. A phone shows one "Filters" line with
 * the number of filters in use; the fields open below it, so the first
 * screen still reaches the records.
 */
export function FullContentLogFilterBar(props: FullContentLogFilterBarProps) {
  const { t } = useTranslation()
  const isMobile = useMediaQuery(CONSOLE_MOBILE_QUERY)
  const [mobileOpen, setMobileOpen] = useState(false)
  const activeCount = Object.values(props.filters).filter(
    (value) => value?.trim()
  ).length

  const updateField = (field: keyof FullContentLogFilters, value: string) => {
    props.onChange({ ...props.filters, [field]: value })
  }

  return (
    <form
      className='bg-card rounded-xl border p-3'
      onSubmit={(event) => {
        event.preventDefault()
        props.onApply()
        setMobileOpen(false)
      }}
    >
      {isMobile && (
        <button
          type='button'
          className='flex min-h-11 w-full items-center gap-2 text-left text-sm font-medium'
          aria-expanded={mobileOpen}
          onClick={() => setMobileOpen((open) => !open)}
        >
          <span>{t('Filters')}</span>
          {activeCount > 0 && (
            <Badge className='size-5 justify-center p-0 text-[10px]'>
              {activeCount}
            </Badge>
          )}
          <HugeiconsIcon
            icon={ArrowDown01Icon}
            aria-hidden='true'
            className={cn(
              'ms-auto size-4 transition-transform',
              mobileOpen && 'rotate-180'
            )}
          />
        </button>
      )}
      <div
        hidden={isMobile && !mobileOpen}
        className={cn(
          'grid gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-7',
          isMobile && 'mt-3'
        )}
      >
        <div className='space-y-1.5'>
          <Label htmlFor='full-log-model'>{t('Model')}</Label>
          <Input
            id='full-log-model'
            list='full-log-model-options'
            value={props.filters.model}
            placeholder={t('All models')}
            onChange={(event) => updateField('model', event.target.value)}
          />
          <datalist id='full-log-model-options'>
            {props.modelOptions.map((model) => (
              <option key={model} value={model} />
            ))}
          </datalist>
        </div>
        <div className='space-y-1.5'>
          <Label htmlFor='full-log-consistency'>{t('Model consistency')}</Label>
          <ModelConsistencyFilter
            id='full-log-consistency'
            value={props.filters.modelConsistency}
            onChange={(value) => updateField('modelConsistency', value)}
          />
        </div>
        <div className='space-y-1.5'>
          <Label htmlFor='full-log-token'>{t('API Key name or ID')}</Label>
          <Input
            id='full-log-token'
            list='full-log-token-options'
            value={props.filters.token}
            placeholder={t('All API keys')}
            onChange={(event) => updateField('token', event.target.value)}
          />
          <datalist id='full-log-token-options'>
            {props.tokenOptions.map((token) => (
              <option
                key={`${token.id}:${token.name}`}
                value={token.id ? String(token.id) : token.name}
              >
                {token.name || `#${token.id}`}
              </option>
            ))}
          </datalist>
        </div>
        <div className='space-y-1.5'>
          <Label htmlFor='full-log-request-id'>{t('Request ID')}</Label>
          <Input
            id='full-log-request-id'
            value={props.filters.requestId}
            className='font-mono'
            onChange={(event) => updateField('requestId', event.target.value)}
          />
        </div>
        <div className='min-w-0 space-y-1.5 sm:col-span-2'>
          <div className='text-sm font-medium'>{t('Date Range')}</div>
          <DateTimeRangePicker
            start={
              props.filters.startTime
                ? new Date(props.filters.startTime)
                : undefined
            }
            end={
              props.filters.endTime ? new Date(props.filters.endTime) : undefined
            }
            onChange={(range) => {
              props.onChange({
                ...props.filters,
                startTime: range.start
                  ? dayjs(range.start).format('YYYY-MM-DDTHH:mm:ss')
                  : '',
                endTime: range.end
                  ? dayjs(range.end).format('YYYY-MM-DDTHH:mm:ss')
                  : '',
              })
            }}
          />
        </div>
        <div className='flex items-end gap-2'>
          <Button type='submit' className='flex-1'>
            <HugeiconsIcon
              icon={Search01Icon}
              data-icon='inline-start'
              aria-hidden='true'
            />
            {t('Search')}
          </Button>
          <Button
            type='button'
            variant='outline'
            aria-label={t('Reset filters')}
            onClick={() => {
              props.onReset()
              setMobileOpen(false)
            }}
          >
            <HugeiconsIcon icon={RotateLeft01Icon} aria-hidden='true' />
          </Button>
        </div>
      </div>
    </form>
  )
}
