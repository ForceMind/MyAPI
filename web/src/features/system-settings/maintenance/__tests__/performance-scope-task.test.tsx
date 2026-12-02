import { QueryClient } from '@tanstack/react-query'
import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { toast, Toaster } from 'sonner'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { renderListRoute } from '@/components/data-table/layout/__tests__/list-route-fixture'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { PerformanceSection } from '../performance-section'

const originalAuth = useAuthStore.getState()
const defaults = { 'performance_setting.disk_cache_enabled': true, 'performance_setting.disk_cache_threshold_mb': 10, 'performance_setting.disk_cache_max_size_mb': 1024, 'performance_setting.disk_cache_path': '/synthetic/saved', 'performance_setting.monitor_enabled': false, 'performance_setting.monitor_cpu_threshold': 90, 'performance_setting.monitor_memory_threshold': 90, 'performance_setting.monitor_disk_threshold': 95 }
let client: QueryClient
beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  useAuthStore.getState().auth.setUser({ id: 1, role: 100, username: 'synthetic-root' })
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: {} } })
})
afterEach(() => { act(() => toast.dismiss()); cleanup(); client.clear(); useAuthStore.setState(originalAuth); vi.restoreAllMocks() })
function PerformanceFrame() {
  const actor = useAuthStore((state) => `${state.auth.user?.id}:${state.auth.user?.role}:${state.auth.session?.sid}`)
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  return <><div ref={setActions} /><SettingsPageProvider key={actor} actionsContainer={actions} suppressSectionHeader={false}><PerformanceSection defaultValues={defaults} /></SettingsPageProvider><Toaster /></>
}
async function renderPerformance(section: 'Cache & maintenance' | 'Overload protection' | 'Live monitoring' = 'Cache & maintenance') {
  await renderListRoute({ client, path: '/system-settings/operations/performance', element: <PerformanceFrame /> })
  if (section !== 'Live monitoring') await userEvent.setup().click(screen.getByRole('tab', { name: section }))
}
it('preserves missing, null and non-finite cache fields as unavailable while keeping explicit zero bytes and counts', async () => {
  vi.mocked(api.get).mockResolvedValue({ data: { success: true, data: { cache_stats: { current_disk_usage_bytes: null, disk_cache_max_bytes: 0, active_disk_files: 0, disk_cache_hits: Number.NaN, current_memory_usage_bytes: 0 } } } })
  await renderPerformance()
  await screen.findAllByText('Not available')
  const disk = screen.getByText('Request Body Disk Cache').parentElement
  const memory = screen.getByText('Request Body Memory Cache').parentElement
  if (!disk || !memory) throw new Error('Cache statistics containers are missing')
  expect(disk).toHaveTextContent(/Not available\s*\/\s*0 Bytes/)
  expect(disk).toHaveTextContent(/Active Files:\s*0/)
  expect(disk).toHaveTextContent(/Disk Hits:\s*Not available/)
  expect(memory).toHaveTextContent(/Current Cache Size:\s*0 Bytes/)
  expect(memory).toHaveTextContent(/Active Cache Count:\s*Not available/)
  expect(memory).toHaveTextContent(/Memory Hits:\s*Not available/)
})
it('keeps a Cache Directory edit entered during save and sends it only after a second explicit save with the original option body', async () => {
  let finish: ((value: { data: { success: boolean } }) => void) | undefined
  const pending = new Promise<{ data: { success: boolean } }>((resolve) => { finish = resolve })
  const put = vi.spyOn(api, 'put').mockReturnValueOnce(pending).mockResolvedValue({ data: { success: true } })
  await renderPerformance()
  const input = screen.getByLabelText('Cache Directory')
  fireEvent.change(input, { target: { value: '/synthetic/submitted' } })
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Save cache settings' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
  fireEvent.change(input, { target: { value: '/synthetic/later-draft' } })
  await act(async () => { finish?.({ data: { success: true } }); await pending })
  expect(input).toHaveValue('/synthetic/later-draft')
  await user.click(screen.getByRole('button', { name: 'Save cache settings' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(2))
  expect(put.mock.calls.map((call) => call.slice(0, 2))).toEqual([
    ['/api/option/', { key: 'performance_setting.disk_cache_path', value: '/synthetic/submitted' }],
    ['/api/option/', { key: 'performance_setting.disk_cache_path', value: '/synthetic/later-draft' }],
  ])
})
it('does not issue a follow-up statistics GET or toast from an old cleanup after the settings actor frame was replaced', async () => {
  let finish: ((value: { data: { success: boolean } }) => void) | undefined
  const pending = new Promise<{ data: { success: boolean } }>((resolve) => { finish = resolve })
  const remove = vi.spyOn(api, 'delete').mockReturnValue(pending)
  await renderPerformance()
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'More maintenance actions' }))
  await user.click(screen.getByRole('button', { name: 'Clean up inactive cache' }))
  await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Confirm' }))
  await waitFor(() => expect(remove).toHaveBeenCalledTimes(1))
  await act(async () => { useAuthStore.getState().auth.setUser({ id: 2, role: 100, username: 'new-synthetic-root' }) })
  await waitFor(() => expect(api.get).toHaveBeenCalledTimes(2))
  await act(async () => { finish?.({ data: { success: true } }); await pending })
  expect(api.get).toHaveBeenCalledTimes(2)
  expect(screen.queryByText('Disk cache cleared')).not.toBeInTheDocument()
  expect(remove).toHaveBeenCalledTimes(1)
})

it('keeps the other tab draft, validates only the submitted tab, and sends only its changed options', async () => {
  const put = vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } })
  await renderPerformance()
  const user = userEvent.setup()
  fireEvent.change(screen.getByLabelText('Disk Cache Threshold (MB)'), { target: { value: '0' } })
  await user.click(screen.getByRole('tab', { name: 'Overload protection' }))
  const leave = new Event('beforeunload', { cancelable: true })
  window.dispatchEvent(leave)
  expect(leave.defaultPrevented).toBe(true)
  await user.click(screen.getByRole('switch', { name: 'Enable overload protection' }))
  fireEvent.change(screen.getByLabelText('CPU Threshold (%)'), { target: { value: '80' } })
  await user.click(screen.getByRole('button', { name: 'Save overload protection' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(2))
  expect(put.mock.calls.map((call) => call.slice(0, 2))).toEqual([
    ['/api/option/', { key: 'performance_setting.monitor_enabled', value: true }],
    ['/api/option/', { key: 'performance_setting.monitor_cpu_threshold', value: 80 }],
  ])
  await user.click(screen.getByRole('tab', { name: 'Cache & maintenance' }))
  expect(screen.getByLabelText('Disk Cache Threshold (MB)')).toHaveValue(0)
  await user.click(screen.getByRole('button', { name: 'Save cache settings' }))
  expect(put).toHaveBeenCalledTimes(2)
})

it('stops after the first uncertain write, keeps drafts and rereads the exact option before allowing an explicit retry', async () => {
  let optionsRead = 0
  vi.mocked(api.get).mockImplementation(async (url) => {
    if (url === '/api/performance/stats') return { data: { success: true, data: {} } }
    if (url !== '/api/option/') throw new Error('Unexpected GET')
    optionsRead += 1
    return optionsRead === 1
      ? { data: { success: true, data: [] } }
      : { data: { success: true, data: [{ key: 'performance_setting.disk_cache_max_size_mb', value: '2048' }] } }
  })
  const put = vi.spyOn(api, 'put')
    .mockResolvedValueOnce({ data: { success: true } })
    .mockRejectedValueOnce(new Error('Synthetic uncertain response'))
    .mockResolvedValue({ data: { success: true } })
  await renderPerformance()
  const user = userEvent.setup()
  fireEvent.change(screen.getByLabelText('Disk Cache Threshold (MB)'), { target: { value: '30' } })
  fireEvent.change(screen.getByLabelText('Max Disk Cache Size (MB)'), { target: { value: '2048' } })
  fireEvent.change(screen.getByLabelText('Cache Directory'), { target: { value: '/synthetic/next' } })
  await user.click(screen.getByRole('button', { name: 'Save cache settings' }))
  const read = await screen.findByRole('button', { name: 'Read saved setting' })
  expect(screen.getByRole('button', { name: 'Save cache settings' })).toBeDisabled()
  expect(screen.getByLabelText('Cache Directory')).toHaveValue('/synthetic/next')
  expect(optionsRead).toBe(1)
  expect(put).toHaveBeenCalledTimes(2)
  await user.click(read)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Save cache settings' })).toBeEnabled())
  expect(optionsRead).toBe(2)
  expect(put).toHaveBeenCalledTimes(2)
  await user.click(screen.getByRole('button', { name: 'Save cache settings' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(3))
  expect(put.mock.calls.map((call) => call.slice(0, 2))).toEqual([
    ['/api/option/', { key: 'performance_setting.disk_cache_threshold_mb', value: 30 }],
    ['/api/option/', { key: 'performance_setting.disk_cache_max_size_mb', value: 2048 }],
    ['/api/option/', { key: 'performance_setting.disk_cache_path', value: '/synthetic/next' }],
  ])
})

it('stops monitor requests on tab switch, preserves the last snapshot, and ignores a late response', async () => {
  const sample = {
    scope: 'container',
    sampled_at: Date.UTC(2026, 11, 2),
    host: null,
    process: { pid: 1, name: 'MyAPI', started_at: 1, cpu_time: 10, rss: 0 },
    cpu_total: 40,
    inbound: 0,
    upstream: null,
  }
  const envelope = { data: { success: true, data: sample } }
  let calls = 0
  let signal: AbortSignal | undefined
  let finish!: (response: typeof envelope) => void
  const pending = new Promise<typeof envelope>((resolve) => { finish = resolve })
  vi.mocked(api.get).mockImplementation(async (url, config) => {
    if (url === '/api/performance/stats') {
      return { data: { success: true, data: { config: { is_running_in_container: true } } } }
    }
    if (url !== '/api/performance/live_monitor') throw new Error('Unexpected GET')
    calls += 1
    signal = config?.signal as AbortSignal | undefined
    return calls === 1 ? envelope : pending
  })
  await renderPerformance('Live monitoring')
  expect(await screen.findByText('Only the MyAPI container is visible')).toBeVisible()
  expect(calls).toBe(0)
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Start monitoring' }))
  expect(await screen.findByText('Inbound HTTP connections')).toBeVisible()
  expect(screen.queryByRole('table')).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Process details' }))
  expect(screen.getByRole('rowheader', { name: 'MyAPI' })).toBeVisible()
  await user.click(screen.getByRole('tab', { name: 'Overload protection' }))
  expect(signal?.aborted).toBe(true)
  await user.click(screen.getByRole('tab', { name: 'Live monitoring' }))
  expect(calls).toBe(1)
  expect(screen.getByRole('button', { name: 'Resume monitoring' })).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Resume monitoring' }))
  expect(calls).toBe(2)
  await user.click(screen.getByRole('tab', { name: 'Cache & maintenance' }))
  expect(signal?.aborted).toBe(true)
  await act(async () => {
    finish({ data: { success: true, data: { ...sample, inbound: 99 } } })
    await pending
  })
  await user.click(screen.getByRole('tab', { name: 'Live monitoring' }))
  expect(calls).toBe(2)
  expect(screen.getByText('Inbound HTTP connections').nextElementSibling).toHaveTextContent(/^0$/)
  expect(screen.getByText('Upstream connections').nextElementSibling).toHaveTextContent(/^Unknown$/)
})

it('stops sending pending option writes when the settings actor changes', async () => {
  let finish!: (value: { data: { success: boolean } }) => void
  const pending = new Promise<{ data: { success: boolean } }>((resolve) => { finish = resolve })
  const put = vi.spyOn(api, 'put').mockReturnValueOnce(pending)
  await renderPerformance()
  fireEvent.change(screen.getByLabelText('Disk Cache Threshold (MB)'), { target: { value: '30' } })
  fireEvent.change(screen.getByLabelText('Cache Directory'), { target: { value: '/synthetic/not-sent' } })
  await userEvent.setup().click(screen.getByRole('button', { name: 'Save cache settings' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
  await act(async () => { useAuthStore.getState().auth.setUser({ id: 2, role: 100, username: 'new-synthetic-root' }) })
  await act(async () => { finish({ data: { success: true } }); await pending })
  expect(put).toHaveBeenCalledExactlyOnceWith(
    '/api/option/',
    { key: 'performance_setting.disk_cache_threshold_mb', value: 30 },
    { skipAuthRefresh: true }
  )
  expect(screen.getByRole('button', { name: 'Start monitoring' })).toBeVisible()
})
