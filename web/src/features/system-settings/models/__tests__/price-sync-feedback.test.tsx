import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { UpstreamRatioSync } from '../upstream-ratio-sync'

vi.mock('sonner', () => ({
  toast: { info: vi.fn(), success: vi.fn(), error: vi.fn() },
}))

vi.mock('../upstream-ratio-sync-table', () => ({
  UpstreamRatioSyncTable: (props: {
    onSelectValue: (model: string, field: string, value: string | number, source: string) => void
  }) => (
    <>
      <button type="button" onClick={() => props.onSelectValue('synthetic', 'billing_expr', 'tokens', 'fixture')}>
        Select expression
      </button>
      <button type="button" onClick={() => props.onSelectValue('gpt-6.2-sol', 'cache_ratio', 0.05, 'catalog')}>
        Select cache read
      </button>
    </>
  ),
}))

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.clearAllMocks()
})

test('only explicit apply saves the selected cache multiplier and preserves other model prices', async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const put = vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } })
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={client}>
      <UpstreamRatioSync modelRatios={{
        ModelPrice: '{}', ModelRatio: '{"gpt-6.2-sol":1}', CompletionRatio: '{"gpt-6.2-sol":5}',
        CacheRatio: '{"custom":0.3}', CreateCacheRatio: '{}', ImageRatio: '{}',
        AudioRatio: '{}', AudioCompletionRatio: '{}',
        'billing_setting.billing_mode': '{}', 'billing_setting.billing_expr': '{}',
      }} />
    </QueryClientProvider>
  )
  await user.click(screen.getByRole('button', { name: 'Select cache read' }))
  expect(put).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: 'Apply Sync' }))
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith('Prices synced successfully'))
  expect(put).toHaveBeenCalledExactlyOnceWith('/api/option/', {
    key: 'CacheRatio', value: '{"custom":0.3,"gpt-6.2-sol":0.05}',
  }, expect.objectContaining({ skipAuthRefresh: true }))
  client.clear()
})

test.each(['success', 'rejected', 'conflict'])('price sync reports %s once and refreshes once', async (outcome) => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const invalidate = vi.spyOn(client, 'invalidateQueries')
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: { revision: 7 } } })
  const put = vi.spyOn(api, 'put')
  if (outcome === 'conflict') {
    put.mockRejectedValue({ isAxiosError: true, response: { status: 409, data: { message: 'Reload prices' } } })
  } else {
    put.mockResolvedValue({ data: { success: outcome === 'success', message: 'Rejected price', data: { revision: 8 } } })
  }
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={client}>
      <UpstreamRatioSync modelRatios={{
        ModelPrice: '{}', ModelRatio: '{}', CompletionRatio: '{}', CacheRatio: '{}',
        CreateCacheRatio: '{}', ImageRatio: '{}', AudioRatio: '{}', AudioCompletionRatio: '{}',
        'billing_setting.billing_mode': '{"synthetic":"tiered_expr"}',
        'billing_setting.billing_expr': '{}',
      }} />
    </QueryClientProvider>
  )
  await user.click(screen.getByRole('button', { name: 'Select expression' }))
  await user.click(screen.getByRole('button', { name: 'Apply Sync' }))
  await waitFor(() => expect(screen.getByRole('button', { name: 'Select Sync Channels' })).toBeEnabled())
  expect(put).toHaveBeenCalledExactlyOnceWith('/api/option/typed-bulk', {
    expected_revision: 7,
    items: [{ key: 'billing_setting.billing_expr', type: 'string', value: '{"synthetic":"tokens"}' }],
  }, expect.objectContaining({ skipAuthRefresh: true, skipBusinessError: true }))
  expect(invalidate).toHaveBeenCalledExactlyOnceWith({ queryKey: ['system-options'] })
  if (outcome === 'success') {
    expect(toast.success).toHaveBeenCalledExactlyOnceWith('Prices synced successfully')
    expect(toast.error).not.toHaveBeenCalled()
  } else {
    expect(toast.success).not.toHaveBeenCalled()
    expect(toast.error).toHaveBeenCalledOnce()
    if (outcome === 'conflict') {
      expect(toast.error).toHaveBeenCalledWith('Reload prices', {
        action: { label: 'Reload', onClick: expect.any(Function) },
      })
    } else {
      expect(toast.error).toHaveBeenCalledWith('Rejected price')
    }
  }
  client.clear()
})
