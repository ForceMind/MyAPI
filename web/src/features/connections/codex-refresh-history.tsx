import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { getCodexRefreshHistory, type CodexRefreshEvent } from '@/features/channels/api'
import { formatTimestampToDate } from '@/lib/format'
import { cn } from '@/lib/utils'

export function CodexRefreshHistory({ channelId, identity }: { channelId: number; identity: string }) {
  const { t } = useTranslation()
  const [source, setSource] = useState('')
  const [result, setResult] = useState('')
  const query = useQuery({
    queryKey: ['connections', identity, channelId, 'codex-refresh-history'],
    queryFn: ({ signal }) => getCodexRefreshHistory(channelId, signal),
    retry: false,
    gcTime: 0,
    refetchOnWindowFocus: false,
  })
  const sources = {
    scheduled: t('Scheduled refresh'), manual: t('Manual refresh'), on_demand: t('On-demand refresh'),
  }
  const results = { success: t('Success'), failed: t('Failed'), reused: t('Reused') }
  const reasons = {
    persistence: t('Upstream refreshed but local save failed'),
    timeout: t('Upstream timed out'),
    upstream: t('Upstream refresh failed'),
    unavailable: t('Refresh could not start'),
  }
  function description(event: CodexRefreshEvent) {
    if (event.result === 'reused') return t('Another refresh completed. Its result was reused.')
    if (event.result === 'failed') return event.reason ? reasons[event.reason] : t('Not recorded')
    return event.expires ? t('Valid until {{time}}', { time: formatTimestampToDate(event.expires) }) : t('Not recorded')
  }
  const events = query.data?.events.filter(
    (event) => (!source || event.source === source) && (!result || event.result === result)
  )
  return (
    <section className='bg-card p-card min-w-0 space-y-3 rounded-xl border' aria-label={t('Refresh history')}>
      <div className='flex flex-wrap items-center justify-between gap-3'>
        <h2 className='text-body font-semibold'>{t('Refresh history')}</h2>
        {(source || result) && (
          <Button type='button' variant='link' onClick={() => { setSource(''); setResult('') }}>
            {t('Clear filters')}
          </Button>
        )}
        <div className='grid min-w-0 grid-cols-2 gap-2 max-sm:w-full'>
          <NativeSelect
            className='w-full min-w-0 [&>select]:min-h-11' aria-label={t('Refresh source')}
            value={source} onChange={(event) => setSource(event.target.value)}
          >
            <NativeSelectOption value=''>{t('All sources')}</NativeSelectOption>
            {Object.entries(sources).map(([value, label]) => (
              <NativeSelectOption key={value} value={value}>{label}</NativeSelectOption>
            ))}
          </NativeSelect>
          <NativeSelect
            className='w-full min-w-0 [&>select]:min-h-11' aria-label={t('Refresh result')}
            value={result} onChange={(event) => setResult(event.target.value)}
          >
            <NativeSelectOption value=''>{t('All results')}</NativeSelectOption>
            {Object.entries(results).map(([value, label]) => (
              <NativeSelectOption key={value} value={value}>{label}</NativeSelectOption>
            ))}
          </NativeSelect>
        </div>
      </div>
      <p className='text-muted-foreground text-sm'>{t('Viewing saved records does not refresh credentials.')}</p>
      {query.isFetching && <p role='status'>{t('Loading...')}</p>}
      {query.isError && !query.isFetching && (
        <div role='alert' className='text-destructive flex flex-wrap items-center gap-2'>
          {t('Read failed')}
          <Button variant='outline' type='button' onClick={() => void query.refetch()}>{t('Retry')}</Button>
        </div>
      )}
      {query.isSuccess && !query.isFetching && (
        <>
          {query.data.more && <p role='status'>{t('Filters apply to the latest 100 records.')}</p>}
          {events?.length === 0 && <p role='status'>{t('No matching records')}</p>}
          <ol className='divide-y'>
            {events?.map((event) => (
              <li key={event.id} className='grid min-w-0 grid-cols-[auto_1fr] items-center gap-2 py-3 text-sm wrap-anywhere md:grid-cols-[auto_1fr_1fr_auto_2fr]'>
                <span aria-hidden='true' className={cn('size-2 rounded-full bg-muted-foreground',
                  event.result === 'success' && 'bg-emerald-600',
                  event.result === 'failed' && 'bg-orange-600')}
                />
                <span className='tabular-nums'>{formatTimestampToDate(event.time)}</span>
                <span className='font-medium max-md:col-start-2'>{sources[event.source]}</span>
                <span className={cn('font-medium max-md:col-start-2',
                  event.result === 'success' && 'text-emerald-700 dark:text-emerald-300',
                  event.result === 'failed' && 'text-orange-700 dark:text-orange-300')}
                >
                  {results[event.result]}
                </span>
                <span className='text-muted-foreground max-md:col-start-2'>{description(event)}</span>
              </li>
            ))}
          </ol>
        </>
      )}
    </section>
  )
}
