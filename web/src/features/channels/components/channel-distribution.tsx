import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { isAxiosError } from 'axios'
import { useId, useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { useIsSidebarModuleVisible } from '@/hooks/use-sidebar-config'
import {
  getAllModels, getChannelDistribution, getGroups,
  type ChannelDistributionData, type DistributionQuery,
} from '../api'
import { channelsQueryKeys } from '../lib/channel-actions'
import { createChannelRoutingPercentFormatter } from '../lib/channel-routing'

const counts = ['weighted', 'reused', 'switched', 'specified'] as const

export function ChannelDistribution({ active, identity }: { active: boolean; identity: string }) {
  const { t } = useTranslation()
  const id = useId()
  const [hours, setHours] = useState(24)
  const [group, setGroup] = useState('default')
  const [model, setModel] = useState('')
  const [focus, setFocus] = useState('')
  const [filter, setFilter] = useState<DistributionQuery | null>(null)
  const groups = useQuery({
    queryKey: ['groups', identity],
    queryFn: getGroups,
    enabled: active && focus === 'group',
    retry: false,
  })
  const models = useQuery({
    queryKey: ['all-models', identity],
    queryFn: getAllModels,
    enabled: active && focus === 'model',
    retry: false,
  })
  const stats = useQuery({
    queryKey: [...channelsQueryKeys.all, 'distribution', identity, filter],
    queryFn: ({ signal }) => {
      if (!filter) throw new Error('distribution_filter_required')
      return getChannelDistribution(filter, signal)
    },
    enabled: active && !!filter,
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    staleTime: Infinity,
  })
  const rangeError = isAxiosError(stats.error) && stats.error.response?.data?.code === 'distribution_range'
  const disabled = !active || !model.trim() || !group.trim() || group.trim().toLowerCase() === 'auto' || stats.isFetching
  function submit(event: FormEvent) {
    event.preventDefault()
    if (disabled) return
    const end = Math.floor(Date.now() / 1000)
    if (filter?.end_time === end) {
      void stats.refetch()
      return
    }
    setFilter({ model: model.trim(), group: group.trim(), start_time: end - hours * 3600, end_time: end })
  }
  return (
    <Card className='mb-4 min-w-0' size='sm'>
      <CardHeader><CardTitle>{t('Channel distribution')}</CardTitle></CardHeader>
      <CardContent className='min-w-0 space-y-4'>
        <form
          className='grid min-w-0 grid-cols-2 gap-3 md:grid-cols-[1fr_1fr_1.4fr_auto]'
          onSubmit={submit}
          aria-label={t('Channel distribution')}
        >
          <NativeSelect
            aria-label={t('Time range')}
            className='w-full min-w-0 [&>select]:min-h-11'
            value={hours}
            onChange={(e) => { setHours(Number(e.target.value)); setFilter(null) }}
          >
            <NativeSelectOption value={1}>{t('Last hour')}</NativeSelectOption>
            <NativeSelectOption value={24}>{t('Last 24 hours')}</NativeSelectOption>
            <NativeSelectOption value={168}>{t('Last 7 days')}</NativeSelectOption>
          </NativeSelect>
          <Input
            list={id + '-groups'} aria-label={t('Distribution group')} value={group}
            className='min-h-11 min-w-0' placeholder={t('Group')} maxLength={256}
            onFocus={() => setFocus('group')} onBlur={() => setFocus('')}
            onChange={(e) => { setGroup(e.target.value); setFilter(null) }}
          />
          <datalist id={id + '-groups'}>
            {groups.data?.data?.filter((v) => v !== 'auto').map((v) => <option key={v} value={v} />)}
          </datalist>
          <Input
            list={id + '-models'} aria-label={t('Distribution model')} value={model}
            className='min-h-11 min-w-0' placeholder={t('Model name')} maxLength={256}
            onFocus={() => setFocus('model')} onBlur={() => setFocus('')}
            onChange={(e) => { setModel(e.target.value); setFilter(null) }}
          />
          <datalist id={id + '-models'}>
            {models.data?.data?.map((v) => <option key={v.id} value={v.id} />)}
          </datalist>
          <Button className='min-h-11' disabled={disabled} type='submit'>
            {t('Query distribution')}
          </Button>
        </form>
        {group.trim().toLowerCase() === 'auto' && <p role='alert'>{t('Routing preview does not support the auto group.')}</p>}
        {filter && stats.isFetching && <p role='status'>{t('Loading...')}</p>}
        {filter && stats.isError && !stats.isFetching && (
          <div role='alert' className='text-destructive flex flex-wrap items-center gap-2'>
            {rangeError ? t('Too many records. Choose a shorter time range.') : t('Read failed')}
            {!rangeError && <Button type='button' variant='outline' onClick={() => void stats.refetch()}>{t('Retry')}</Button>}
          </div>
        )}
        {filter && stats.isSuccess && !stats.isFetching && <DistributionResults data={stats.data} filter={filter} />}
      </CardContent>
    </Card>
  )
}

function DistributionResults({ data, filter }: { data: ChannelDistributionData; filter: DistributionQuery }) {
  const { t, i18n } = useTranslation()
  const canOpen = useIsSidebarModuleVisible('/usage-logs/common')
  const percent = createChannelRoutingPercentFormatter(i18n.resolvedLanguage || i18n.language)
  const total = (key: (typeof counts)[number]) => data.channels.reduce((sum, row) => sum + row[key], 0)
  const draws = total('weighted')
  const labels = {
    weighted: t('First weighted assignment'), reused: t('Reused binding'),
    switched: t('Switched before dispatch'), specified: t('Specified channel'),
  }
  return (
    <div className='min-w-0 space-y-4' aria-live='polite'>
      <dl className='bg-muted/50 grid grid-cols-2 gap-3 rounded-lg p-4 md:grid-cols-4'>
        {counts.map((key) => (
          <div key={key} className='min-w-0 wrap-anywhere'>
            <dt className='text-muted-foreground text-xs'>{labels[key]}</dt>
            <dd className='text-xl font-semibold tabular-nums'>{total(key)}</dd>
          </div>
        ))}
      </dl>
      <h3 className='font-semibold'>{t('New session allocation')}</h3>
      <p className='text-muted-foreground text-sm'>{t('Only first weighted assignments are compared with the weights at dispatch.')}</p>
      {data.channels.length === 0 && <p>{t('No matching records')}</p>}
      <ul className='min-w-0 space-y-2'>
        {data.channels.map((row) => {
          const comparable = draws > 0 && row.expected > 0
          const share = draws > 0 ? row.weighted / draws : 0
          return (
            <li key={row.channel_id} className='grid min-w-0 gap-3 rounded-lg border p-3 lg:grid-cols-[minmax(5rem,1fr)_3fr_3fr] lg:items-center'>
              <strong className='wrap-anywhere'>#{row.channel_id} {row.name}</strong>
              <dl className='grid min-w-0 grid-cols-2 gap-2 text-xs lg:grid-cols-4'>
                {counts.map((key) => (
                  <div key={key}>
                    <dt className='text-muted-foreground wrap-anywhere'>{labels[key]}</dt>
                    <dd className='font-medium tabular-nums'>{row[key]}</dd>
                  </div>
                ))}
              </dl>
              <div className='min-w-0 space-y-2'>
                {!comparable && <p className='text-muted-foreground text-xs'>{t('No comparable assignments')}</p>}
                <div className='flex flex-wrap justify-between gap-2 text-sm tabular-nums'>
                  <span className='text-primary'>{t('Actual share')} {comparable ? percent.format(share) : '—'}</span>
                  <span>{t('Expected share')} {comparable ? percent.format(row.expected) : '—'}</span>
                </div>
                {comparable && (
                  <div aria-hidden='true' className='bg-muted relative h-2 rounded-full'>
                    <div className='bg-primary h-full rounded-full' style={{ width: `${share * 100}%` }} />
                    <div className='bg-foreground ring-background absolute -top-1 h-4 w-0.5 -translate-x-1/2 rounded ring-1' style={{ left: `${row.expected * 100}%` }} />
                  </div>
                )}
              </div>
            </li>
          )
        })}
      </ul>
      {data.unrecorded > 0 && <p>{t('Not recorded')} · {data.unrecorded}</p>}
      {data.other > 0 && <p>{t('Retry')} · {data.other}</p>}
      {canOpen && (
        <Link
          to='/usage-logs/$section' params={{ section: 'common' }}
          search={{ page: 1, pageSize: 20, group: filter.group, model: filter.model, startTime: filter.start_time * 1000, endTime: filter.end_time * 1000 }}
          className='text-primary inline-flex min-h-11 items-center font-medium hover:underline'
        >
          {t('View related requests')}
        </Link>
      )}
    </div>
  )
}
