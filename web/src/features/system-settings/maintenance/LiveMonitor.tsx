import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { toIntlLocale } from '@/i18n/languages'
import { api } from '@/lib/api'

type Counters = { read: number; write: number }

type Process = {
  pid: number
  name: string
  started_at: number
  cpu_time: number | null
  rss: number | null
}

type Host = {
  cpu_total: number | null
  cpu_busy: number | null
  memory_used: number | null
  memory_size: number | null
  disk_free: number | null
  load: number | null
  disk: Counters | null
  network: Counters | null
  processes: Process[] | null
  processes_truncated: boolean
}

export type CPUOverload = {
  sample_id: number
  sampled_at: number
  first_rejected_at: number
  last_rejected_at: number
  rejected: number
  cpu_percent: number
  threshold: number
  process_cpu_percent: number | null
  io_wait_percent: number | null
  throttled_periods: number | null
  throttled_usec: number | null
}

type Snapshot = {
  scope: 'host' | 'container'
  sampled_at: number
  host: Host | null
  process: Process
  cpu_total: number | null
  inbound: number | null
  upstream: number | null
  cpu_overloads?: CPUOverload[]
}

type View = {
  sample: Snapshot
  cpu: number | null
  myapiCPU: number | null
  disk: Counters | null
  network: Counters | null
  processes: { row: Process; cpu: number | null }[] | null
}

type Phase = 'idle' | 'loading' | 'running' | 'stopped' | 'disconnected'
type Point = { time: number; cpu: number | null; myapiCPU: number | null }

const interval = 5000
const trendWindow = 5 * 60 * 1000
const maxPoints = 241

function counterDelta(current: number | null | undefined, prior: number | null | undefined) {
  if (current == null || prior == null || current < prior) return null
  return current - prior
}

function percent(current: number | null, prior: number | null | undefined, total: number | null) {
  const delta = counterDelta(current, prior)
  if (delta == null || !total || delta > total) return null
  return (100 * delta) / total
}

function processCPU(current: Process, prior: Process | undefined, total: number | null) {
  if (!prior || current.started_at <= 0 || current.started_at !== prior.started_at || current.pid !== prior.pid) return null
  return percent(current.cpu_time, prior.cpu_time, total)
}

function rate(current: Counters | null | undefined, prior: Counters | null | undefined, seconds: number) {
  const read = counterDelta(current?.read, prior?.read)
  const write = counterDelta(current?.write, prior?.write)
  return read != null && write != null && seconds > 0 ? { read: read / seconds, write: write / seconds } : null
}

function readView(sample: Snapshot, prior: Snapshot | null): View {
  const host = sample.host
  const lastHost = prior?.host
  const total = counterDelta(host?.cpu_total, lastHost?.cpu_total)
  const ownTotal = counterDelta(sample.cpu_total, prior?.cpu_total)
  const seconds = prior ? (sample.sampled_at - prior.sampled_at) / 1000 : 0
  const previous = new Map(lastHost?.processes?.map(row => [row.pid, row]))
  const myapiCPU = processCPU(sample.process, prior?.process, ownTotal)
  let processes: View['processes'] = null
  if (host?.processes) {
    processes = host.processes.map(row => ({ row, cpu: processCPU(row, previous.get(row.pid), total) }))
  } else if (sample.scope === 'container') {
    processes = [{ row: sample.process, cpu: myapiCPU }]
  }
  return {
    sample,
    myapiCPU,
    cpu: percent(host?.cpu_busy ?? null, lastHost?.cpu_busy, total),
    disk: rate(host?.disk, lastHost?.disk, seconds),
    network: rate(host?.network, lastHost?.network, seconds),
    processes,
  }
}

function Trend({ points, locale, service = false }: { points: Point[]; locale?: string; service?: boolean }) {
  const { t } = useTranslation()
  const label = service ? t('MyAPI CPU trend') : t('CPU trend')
  if (!points.some(point => (service ? point.myapiCPU : point.cpu) != null)) return <p className='text-muted-foreground py-5 text-sm'>{t('Waiting for the next sample')}</p>

  const first = points[0].time
  const last = points.at(-1)?.time ?? first
  const span = Math.max(last - first, interval)
  let path = ''
  let connected = false
  for (const point of points) {
    const cpu = service ? point.myapiCPU : point.cpu
    if (cpu == null) {
      connected = false
      continue
    }
    const x = 10 + 580 * ((point.time - first) / span)
    const y = 5 + 100 - cpu
    const move = `M${x.toFixed(1)},${y.toFixed(1)}`
    path += connected ? ` L${x.toFixed(1)},${y.toFixed(1)}` : ` ${move}h0`
    connected = true
  }
  const time = new Intl.DateTimeFormat(locale, { timeStyle: 'medium' })
  return (
    <div className='mt-4'>
      <div className='flex flex-wrap items-baseline justify-between gap-2'>
        <h5 className='text-sm font-medium'>{label}</h5>
        <span className='text-muted-foreground text-xs'>{t('Last 5 minutes')}</span>
      </div>
      <div className='mt-2 flex items-stretch gap-2'>
        <div aria-hidden className='text-muted-foreground flex flex-col justify-between text-xs'>
          <span>100%</span><span>50%</span><span>0%</span>
        </div>
        <svg role='img' aria-label={label} viewBox='0 0 600 110' preserveAspectRatio='none' className='h-28 min-w-0 flex-1'>
          <path d='M0,5H600 M0,55H600 M0,105H600' stroke='currentColor' className='text-border' />
          <path d={path} fill='none' stroke='currentColor' strokeWidth='2' strokeLinecap='round' vectorEffect='non-scaling-stroke' className='text-primary' />
        </svg>
      </div>
      <p className='text-muted-foreground flex justify-between pl-9 text-xs'><span>{time.format(first)}</span><span>{time.format(last)}</span></p>
    </div>
  )
}

export function LiveMonitor({ container, active = true, initialCPUOverloads }: { container?: boolean; active?: boolean; initialCPUOverloads?: CPUOverload[] }) {
  const { t, i18n } = useTranslation()
  const titleId = useId()
  const overloadTitleId = useId()
  const [phase, setPhase] = useState<Phase>('idle')
  const [view, setView] = useState<View | null>(null)
  const [points, setPoints] = useState<Point[]>([])
  const [processesOpen, setProcessesOpen] = useState(false)
  const [sort, setSort] = useState<'cpu' | 'rss'>('cpu')
  const session = useRef<AbortController | null>(null)
  const timer = useRef<number | undefined>(undefined)

  const cancel = useCallback(() => {
    session.current?.abort()
    session.current = null
    window.clearTimeout(timer.current)
  }, [])

  const stop = useCallback(() => {
    if (!session.current) return
    cancel()
    setPhase('stopped')
  }, [cancel])

  useLayoutEffect(() => {
    if (!active) stop()
  }, [active, stop])

  useEffect(() => {
    const hide = () => {
      if (document.hidden) stop()
    }
    const offline = () => {
      if (!session.current) return
      cancel()
      setPhase('disconnected')
    }
    document.addEventListener('visibilitychange', hide)
    window.addEventListener('pagehide', stop)
    window.addEventListener('offline', offline)
    return () => {
      document.removeEventListener('visibilitychange', hide)
      window.removeEventListener('pagehide', stop)
      window.removeEventListener('offline', offline)
      cancel()
    }
  }, [cancel, stop])

  function start() {
    if (!active || session.current || document.hidden) return
    const run = new AbortController()
    session.current = run
    setPhase('loading')
    let prior: Snapshot | null = null
    async function poll() {
      const started = performance.now()
      try {
        const { data } = await api.get<{ success: boolean; data: Snapshot }>('/api/performance/live_monitor', {
          signal: run.signal,
          skipErrorHandler: true,
          skipBusinessError: true,
        })
        if (run.signal.aborted) return
        if (!data.success || !data.data) throw new Error('Live monitor sample unavailable')
        const next = readView(data.data, prior)
        prior = data.data
        setView(next)
        const time = next.sample.sampled_at
        setPoints((history) => [
          ...history.filter((point) => point.time >= time - trendWindow && point.time < time),
          { time, cpu: next.cpu, myapiCPU: next.myapiCPU },
        ].slice(-maxPoints))
        setPhase('running')
        timer.current = window.setTimeout(() => { void poll() }, Math.max(0, interval - (performance.now() - started)))
      } catch {
        if (run.signal.aborted) return
        cancel()
        setPhase('disconnected')
      }
    }
    void poll()
  }

  const running = phase === 'running' || phase === 'loading'
  const status = {
    idle: t('Monitoring has not started'),
    loading: t('Reading the first sample'),
    running: t('Sampling every 5 seconds'),
    stopped: t('Monitoring stopped'),
    disconnected: t('Monitoring connection lost'),
  }[phase]
  let action = t('Start monitoring')
  if (phase === 'stopped') action = t('Resume monitoring')
  if (phase === 'disconnected') action = t('Reconnect')
  const sample = view?.sample
  const host = sample?.host
  const containerOnly = sample ? sample.scope === 'container' : container === true
  const locale = toIntlLocale(i18n.resolvedLanguage ?? i18n.language)
  const number = new Intl.NumberFormat(locale, { maximumFractionDigits: 1 })
  const cpuOverloads = sample?.cpu_overloads ?? initialCPUOverloads
  const unknown = sample || cpuOverloads ? t('Unknown') : '—'
  const numeric = (value: number | null | undefined) => value == null ? unknown : number.format(value)
  const formatPercent = (value: number | null | undefined) => value == null ? unknown : `${numeric(value)}%`
  const bytes = (value: number | null | undefined) => {
    if (value == null) return unknown
    if (value < 1024) return `${numeric(value)} B`
    if (value < 1024 ** 2) return `${numeric(value / 1024)} KiB`
    if (value < 1024 ** 3) return `${numeric(value / 1024 ** 2)} MiB`
    return `${numeric(value / 1024 ** 3)} GiB`
  }
  const formatRate = (value: Counters | null | undefined, source: Counters | null | undefined) => {
    if (value) return `${bytes(value.read)}/s / ${bytes(value.write)}/s`
    if (source && running) return t('Waiting for the next sample')
    return unknown
  }
  const rows = processesOpen && view?.processes ? [...view.processes].sort((a, b) => {
    const value = (entry: typeof a) => sort === 'cpu' ? entry.cpu : entry.row.rss
    return (value(b) ?? -1) - (value(a) ?? -1) || a.row.pid - b.row.pid
  }) : []
  const sampleTime = new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'medium' })
  const lastSample = sample ? sampleTime.format(sample.sampled_at) : null

  return (
    <section aria-labelledby={titleId} className='min-w-0 space-y-4'>
      <header className='flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between'>
        <div className='space-y-1'>
          <h4 id={titleId} className='text-lg font-semibold'>{t('Live monitoring')}</h4>
          <p role='status' className='text-muted-foreground flex items-center gap-2 text-sm'>
            <span aria-hidden className={phase === 'running' ? 'size-2 rounded-full bg-green-600' : 'bg-muted-foreground size-2 rounded-full'} />
            {status}
          </p>
          {phase === 'idle' && <p className='text-muted-foreground text-sm'>{t('Start to sample every 5 seconds. Leaving this page stops monitoring.')}</p>}
          {(sample || phase === 'stopped' || phase === 'disconnected') && <p className='text-muted-foreground text-sm'>{lastSample ? t('Last successful sample: {{time}}', { time: lastSample }) : t('No successful sample yet')}</p>}
        </div>
        <Button type='button' variant={running ? 'outline' : 'default'} className='min-h-11' onClick={running ? stop : start}>
          {running ? t('Stop monitoring') : action}
        </Button>
      </header>

      {containerOnly && (
        <div className='bg-muted rounded-lg border p-3 text-sm'>
          <p className='font-medium'>{t('Only the MyAPI container is visible')}</p>
          <p className='text-muted-foreground'>{t('Host monitoring is not connected')}</p>
        </div>
      )}

      {!sample && !containerOnly && (
        <p className='text-muted-foreground text-sm'>{t('Monitoring scope will appear after the first sample')}</p>
      )}

      {sample && !containerOnly && (
        <div className='space-y-3 rounded-lg border p-4'>
          <h5 className='font-medium'>{t('Entire server')}</h5>
          <dl className='grid grid-cols-2 gap-3 lg:grid-cols-3 xl:grid-cols-6'>
            <Metric label={t('CPU')} value={formatPercent(view?.cpu)} />
            <Metric label={t('Memory')} value={host?.memory_used != null && host.memory_size != null ? `${bytes(host.memory_used)} / ${bytes(host.memory_size)}` : unknown} />
            <Metric label={t('Available disk space')} value={bytes(host?.disk_free)} />
            <Metric label={t('System load (1 minute)')} value={numeric(host?.load)} />
            <Metric label={t('Disk read / write')} value={formatRate(view?.disk, host?.disk)} />
            <Metric label={t('Network receive / send')} value={formatRate(view?.network, host?.network)} />
          </dl>
          {host && <Trend points={points} locale={locale} />}
        </div>
      )}

      {cpuOverloads && (
        <section aria-labelledby={overloadTitleId} className='min-w-0 space-y-3 rounded-lg border p-4'>
          <h5 id={overloadTitleId} className='font-medium'>{t('Recent CPU overloads')}</h5>
          {cpuOverloads.length === 0 ? (
            <p className='text-muted-foreground text-sm'>{t('No CPU overloads recorded in this process.')}</p>
          ) : (
            <ul className='max-h-80 space-y-3 overflow-y-auto pr-1'>
              {cpuOverloads.map(event => (
                  <li key={event.sample_id} className='space-y-2 rounded-lg border p-3'>
                    <p className='text-sm font-medium'>{t('Observed at {{time}}', { time: sampleTime.format(event.first_rejected_at) })}</p>
                    <p className='text-muted-foreground text-xs'>{t('CPU sample at {{time}}', { time: sampleTime.format(event.sampled_at) })}</p>
                    <dl className='grid grid-cols-2 gap-3 lg:grid-cols-4'>
                      <Metric label={t('CPU used by overload protection')} value={formatPercent(event.cpu_percent)} />
                      <Metric label={t('CPU Threshold (%)')} value={formatPercent(event.threshold)} />
                      <Metric label={t('MyAPI share of system CPU')} value={formatPercent(event.process_cpu_percent)} />
                      <Metric label={t('CPU I/O wait')} value={formatPercent(event.io_wait_percent)} />
                      <Metric label={t('CPU throttled periods')} value={numeric(event.throttled_periods)} />
                      <Metric label={t('CPU throttled time (ms)')} value={numeric(event.throttled_usec == null ? null : event.throttled_usec / 1000)} />
                      <Metric label={t('Rejected requests')} value={numeric(event.rejected)} />
                    </dl>
                  </li>
              ))}
            </ul>
          )}
        </section>
      )}

      {sample && (
        <>
          <section className='min-w-0 rounded-lg border p-4'>
            <h5 className='mb-2 font-medium'>{t('MyAPI service')}</h5>
            <dl className='grid grid-cols-2 gap-3 lg:grid-cols-4'>
              <Metric label={t('CPU')} value={formatPercent(view?.myapiCPU)} />
              <Metric label={t('Memory')} value={bytes(sample.process.rss)} />
              <Metric label={t('Inbound HTTP connections')} value={numeric(sample.inbound)} />
              <Metric label={t('Upstream connections')} value={numeric(sample.upstream)} />
            </dl>
            <Trend points={points} locale={locale} service />
          </section>
          <Collapsible open={processesOpen} onOpenChange={setProcessesOpen} className='min-w-0 space-y-3'>
            <CollapsibleTrigger render={<Button variant='outline' className='min-h-11' />}>
              {t('Process details')}
            </CollapsibleTrigger>
            <CollapsibleContent className='min-w-0 rounded-lg border p-3'>
              <h5 className='font-medium'>{t('Process usage')}</h5>
            {host?.processes_truncated && <p className='text-muted-foreground mt-1 text-xs'>{t('Process list is based on a partial sample')}</p>}
            {rows.length > 0 ? (
              <div className='mt-2 overflow-x-auto'>
              <table className='w-full min-w-72 table-fixed text-left text-sm'>
                <thead className='text-muted-foreground border-b'>
                  <tr>
                    <th scope='col' className='w-1/3 py-1'>{t('Process')}</th>
                    <th scope='col' className='w-1/6 py-1'>PID</th>
                    <th scope='col' aria-sort={sort === 'cpu' ? 'descending' : 'none'}>
                      <Button type='button' variant='ghost' size='sm' className='px-1' onClick={() => setSort('cpu')}>{t('CPU')}{sort === 'cpu' && ' ↓'}</Button>
                    </th>
                    <th scope='col' aria-sort={sort === 'rss' ? 'descending' : 'none'}>
                      <Button type='button' variant='ghost' size='sm' className='px-1' onClick={() => setSort('rss')}>{t('Memory')}{sort === 'rss' && ' ↓'}</Button>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {rows.slice(0, 10).map(({ row, cpu }) => (
                    <tr key={row.pid} className='border-b last:border-b-0'>
                      <th scope='row' className='py-2 pr-1 text-left font-medium break-all'>{row.name}</th>
                      <td className='py-2 pr-1 tabular-nums'>{row.pid}</td>
                      <td className='p-1 tabular-nums'>{formatPercent(cpu)}</td>
                      <td className='p-1 tabular-nums'>{bytes(row.rss)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
              </div>
            ) : <p className='text-muted-foreground mt-2 text-sm'>{t('Process data unavailable')}</p>}
            </CollapsibleContent>
          </Collapsible>
        </>
      )}
    </section>
  )
}

function Metric({ label, value }: { label: string; value: string }) {
  return <div className='min-w-0'>
    <dt className='text-muted-foreground text-xs'>{label}</dt>
    <dd className='mt-1 text-sm font-semibold tabular-nums break-words'>{value}</dd>
  </div>
}
