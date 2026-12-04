import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { LiveMonitor } from '../LiveMonitor'

const { get, language } = vi.hoisted(() => ({
  get: vi.fn(),
  language: { current: 'en' },
}))
vi.mock('@/lib/api', () => ({ api: { get } }))
vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: { time?: string }) => key.replace('{{time}}', options?.time ?? ''),
    i18n: { language: language.current },
  }),
}))

const sample = {
  scope: 'container',
  sampled_at: Date.UTC(2026, 0, 1),
  host: null,
  process: { pid: 40, name: 'MyAPI', started_at: 1, cpu_time: 0, rss: 0 },
  cpu_total: 10,
  inbound: 0,
  upstream: null,
}

const response = { data: { success: true, data: sample } }

beforeEach(() => {
  language.current = 'en'
  vi.useFakeTimers()
  vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  get.mockReset()
  vi.restoreAllMocks()
})

it('reads previous CPU rejections without turning absent evidence into zero', async () => {
  const event = {
    sample_id: 19,
    sampled_at: sample.sampled_at - 1000,
    first_rejected_at: sample.sampled_at - 900,
    last_rejected_at: sample.sampled_at - 800,
    rejected: 3,
    cpu_percent: 94.4,
    threshold: 90,
    process_cpu_percent: null,
    io_wait_percent: 0,
    throttled_periods: 11,
    throttled_usec: 226000,
  }
  get.mockResolvedValueOnce({ data: { success: true, data: { ...sample, cpu_overloads: [event] } } })
  render(<LiveMonitor container initialCPUOverloads={[{ ...event, rejected: 2 }]} />)
  expect(get).not.toHaveBeenCalled()
  expect(screen.getByRole('heading', { name: 'Recent CPU overloads' })).toBeVisible()
  expect(screen.getByText('Rejected requests').nextElementSibling).toHaveTextContent('2')
  fireEvent.click(screen.getByRole('button', { name: 'Start monitoring' }))
  await act(() => vi.advanceTimersByTimeAsync(0))

  expect(screen.getByRole('heading', { name: 'Recent CPU overloads' })).toBeVisible()
  expect(screen.getByText('CPU used by overload protection').nextElementSibling).toHaveTextContent('94.4%')
  expect(screen.getByText('CPU Threshold (%)').nextElementSibling).toHaveTextContent('90%')
  expect(screen.getByText('MyAPI share of system CPU').nextElementSibling).toHaveTextContent('Unknown')
  expect(screen.getByText('CPU I/O wait').nextElementSibling).toHaveTextContent('0%')
  expect(screen.getByText('CPU throttled periods').nextElementSibling).toHaveTextContent('11')
  expect(screen.getByText('CPU throttled time (ms)').nextElementSibling).toHaveTextContent('226')
  expect(screen.getByText('Rejected requests').nextElementSibling).toHaveTextContent('3')

  fireEvent.click(screen.getByRole('button', { name: 'Stop monitoring' }))
  await act(() => vi.advanceTimersByTimeAsync(10000))
  expect(get).toHaveBeenCalledTimes(1)
  expect(screen.getByRole('heading', { name: 'Recent CPU overloads' })).toBeVisible()
})

it.each([
  ['zhCN', 'zh-CN'],
  ['zhTW', 'zh-TW'],
])('opens and formats live samples and times with the %s language setting', async (languageCode, locale) => {
  language.current = languageCode
  const host = {
    cpu_total: 100,
    cpu_busy: 25,
    memory_used: 1024,
    memory_size: 2048,
    disk_free: null,
    load: 0,
    disk: null,
    network: null,
    processes: [],
    processes_truncated: false,
  }
  const first = { ...sample, scope: 'host', host, inbound: 1234 }
  const second = {
    ...first,
    sampled_at: first.sampled_at + 5000,
    host: { ...host, cpu_total: 200, cpu_busy: 75 },
  }
  get.mockResolvedValueOnce({ data: { success: true, data: first } })
  get.mockResolvedValueOnce({ data: { success: true, data: second } })

  render(<LiveMonitor />)
  expect(screen.getByText('Monitoring has not started')).toBeVisible()
  expect(get).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: 'Start monitoring' }))
  await act(() => vi.advanceTimersByTimeAsync(0))
  expect(screen.getByText('Inbound HTTP connections').nextElementSibling).toHaveTextContent(
    new Intl.NumberFormat(locale).format(1234)
  )

  await act(() => vi.advanceTimersByTimeAsync(5000))
  const time = new Intl.DateTimeFormat(locale, { timeStyle: 'medium' })
  expect(screen.getByRole('img', { name: 'CPU trend' })).toBeVisible()
  expect(screen.getByText(time.format(first.sampled_at))).toBeVisible()
  expect(screen.getByText(time.format(second.sampled_at))).toBeVisible()

  fireEvent.click(screen.getByRole('button', { name: 'Stop monitoring' }))
  const last = new Intl.DateTimeFormat(locale, {
    dateStyle: 'medium',
    timeStyle: 'medium',
  }).format(second.sampled_at)
  expect(screen.getByText("Last successful sample: " + last)).toBeVisible()
  expect(get).toHaveBeenCalledTimes(2)
})

it('waits for a manual start and leaves no overlapping or late polling after a stop', async () => {
  let resolve!: (value: typeof response) => void
  get.mockImplementation(() => new Promise(complete => { resolve = complete }))
  render(<LiveMonitor container />)
  await act(() => vi.advanceTimersByTimeAsync(10000))
  expect(get).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: 'Start monitoring' }))
  expect(get).toHaveBeenCalledTimes(1)
  const signal = get.mock.calls[0][1].signal as AbortSignal
  await act(() => vi.advanceTimersByTimeAsync(10000))
  expect(get).toHaveBeenCalledTimes(1)
  fireEvent.click(screen.getByRole('button', { name: 'Stop monitoring' }))
  expect(signal.aborted).toBe(true)
  await act(async () => { resolve(response) })
  expect(screen.getByText('No successful sample yet')).toBeVisible()
  await act(() => vi.advanceTimersByTimeAsync(10000))
  expect(get).toHaveBeenCalledTimes(1)
})

it('preserves zero and unknown and requires manual recovery after disconnecting or hiding the page', async () => {
  get.mockResolvedValueOnce(response).mockRejectedValueOnce(new Error('offline')).mockResolvedValue(response)
  render(<LiveMonitor container />)
  fireEvent.click(screen.getByRole('button', { name: 'Start monitoring' }))
  await act(() => vi.advanceTimersByTimeAsync(0))
  expect(screen.getByText('Only the MyAPI container is visible')).toBeVisible()
  expect(screen.getByText('Inbound HTTP connections').nextElementSibling).toHaveTextContent(/^0$/)
  expect(screen.getByText('Upstream connections').nextElementSibling).toHaveTextContent(/^Unknown$/)
  await act(() => vi.advanceTimersByTimeAsync(5000))
  expect(screen.getByText('Monitoring connection lost')).toBeVisible()
  await act(() => vi.advanceTimersByTimeAsync(10000))
  expect(get).toHaveBeenCalledTimes(2)
  fireEvent.click(screen.getByRole('button', { name: 'Reconnect' }))
  await act(() => vi.advanceTimersByTimeAsync(0))
  const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true)
  fireEvent(document, new Event('visibilitychange'))
  hidden.mockReturnValue(false)
  fireEvent(document, new Event('visibilitychange'))
  await act(() => vi.advanceTimersByTimeAsync(10000))
  expect(get).toHaveBeenCalledTimes(3)
  expect(screen.getByRole('button', { name: 'Resume monitoring' })).toBeVisible()
})
