import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { LiveMonitor } from '../LiveMonitor'

const { get } = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('@/lib/api', () => ({ api: { get } }))
vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: { time?: string }) => key.replace('{{time}}', options?.time ?? ''),
    i18n: { language: 'en' },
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
  vi.useFakeTimers()
  vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  get.mockReset()
  vi.restoreAllMocks()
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
