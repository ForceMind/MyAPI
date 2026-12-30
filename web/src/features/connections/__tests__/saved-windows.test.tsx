/*
Copyright (C) 2026 ForceMind

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as published by
the Free Software Foundation, either version 3 of the License, or any later
version.
*/
import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { AxiosAdapter } from 'axios'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { formatTimestampToDate } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import { CONNECTION, mountConnections } from './connections-page-fixture'

vi.mock('@/hooks/use-sidebar-config', () => ({
  useIsSidebarModuleVisible: () => true,
}))

const originalAdapter = api.defaults.adapter
const originalMatchMedia = Object.getOwnPropertyDescriptor(window, 'matchMedia')
const originalVisibility = Object.getOwnPropertyDescriptor(
  document,
  'visibilityState'
)
let teardown: (() => void) | undefined

afterEach(() => {
  teardown?.()
  teardown = undefined
  api.defaults.adapter = originalAdapter
  if (originalMatchMedia) {
    Object.defineProperty(window, 'matchMedia', originalMatchMedia)
  }
  if (originalVisibility) {
    Object.defineProperty(document, 'visibilityState', originalVisibility)
  } else {
    Reflect.deleteProperty(document, 'visibilityState')
  }
  useAuthStore.getState().auth.reset('idle')
  vi.useRealTimers()
  vi.restoreAllMocks()
})

const now = Math.floor(Date.now() / 1000)
const saved = {
  channel_id: 7,
  series_id: 'a'.repeat(64),
  name: 'Synthetic connection',
  metric_type: 'codex_rate_limit',
  unit: 'percent',
  source: 'codex_wham_usage_primary',
  window_type: 'five_hour',
  window_seconds: 18000,
  status: 'success',
  current_available: 18,
  observed_at: now - 30,
}

async function mount(options: Parameters<typeof mountConnections>[0]) {
  const fixture = await mountConnections(options)
  teardown = fixture.teardown
  return fixture
}

test.each(['/connections', '/connections/7'])(
  'each saved window at %s shows only its own reset time',
  async (entry) => {
    const upcoming = now + 1800
    const expired = now - 10
    await mount({
      entry,
      windows: [
        { ...saved, reset_at: upcoming },
        {
          ...saved,
          series_id: 'b'.repeat(64),
          source: 'codex_wham_usage_secondary',
          window_type: 'weekly',
          window_seconds: 604800,
          reset_at: expired,
        },
        {
          ...saved,
          series_id: 'c'.repeat(64),
          source: 'codex_wham_usage_secondary',
          window_type: 'daily',
          window_seconds: 86400,
        },
      ],
    })
    let windows: HTMLElement[]
    if (entry === '/connections') {
      const card = within(await screen.findByRole('article', { name: CONNECTION.name }))
      const summary = within(await card.findByRole('list', { name: 'Current account windows' })).getAllByRole('listitem')
      expect(summary).toHaveLength(3)
      expect(within(summary[0]).getByText(/^Resets in /)).toBeVisible()
      expect(within(summary[1]).getByText(`Last recorded reset: ${formatTimestampToDate(expired)}`)).toBeVisible()
      expect(within(summary[2]).getByText('Reset time unknown')).toBeVisible()
      await userEvent.setup().click(card.getByRole('button', { name: 'Window details (3)' }))
      windows = within(card.getByRole('list', { name: 'Saved account windows' })).getAllByRole('listitem')
    } else {
      windows = await screen.findAllByTestId('connection-window')
      expect(within(windows[0]).getByText(/^Resets in /)).toBeVisible()
      expect(within(windows[1]).queryByText(/^Resets in /)).not.toBeInTheDocument()
      expect(within(windows[2]).queryByText(/^Resets in /)).not.toBeInTheDocument()
    }
    expect(windows).toHaveLength(3)
    expect(within(windows[0]).getByText(`Resets ${formatTimestampToDate(upcoming)}`)).toBeVisible()
    expect(within(windows[1]).getByText(`Last recorded reset: ${formatTimestampToDate(expired)}`)).toBeVisible()
    expect(within(windows[2]).getByText('Reset time unknown')).toBeVisible()
  }
)

test('Codex history filters saved refresh outcomes locally without initiating an exchange', async () => {
  const path = '/api/channel/7/codex/refresh/history'
  const fixture = await mount({
    entry: '/connections/7',
    extraReads: {
      [path]: {
        more: true,
        events: [
          { id: 3, time: now, source: 'scheduled', result: 'success', expires: now + 3600 },
          { id: 2, time: now, source: 'on_demand', result: 'reused' },
          { id: 1, time: now - 60, source: 'manual', result: 'failed', reason: 'persistence' },
        ],
      },
    },
  })
  const user = userEvent.setup()
  const history = await screen.findByRole('tab', { name: 'History' })
  expect(fixture.requests.some((entry) => entry.path === path)).toBe(false)
  await user.click(history)
  const section = within(await screen.findByRole('region', { name: 'Refresh history' }))
  expect(await section.findByText('Filters apply to the latest 100 records.')).toBeVisible()
  expect(section.getAllByRole('listitem')).toHaveLength(3)
  expect(section.getByText('Another refresh completed. Its result was reused.')).toBeVisible()
  expect(section.getByText('Valid until ' + formatTimestampToDate(now + 3600))).toBeVisible()
  await user.selectOptions(section.getByLabelText('Refresh result'), 'failed')
  expect(section.getAllByRole('listitem')).toHaveLength(1)
  expect(section.getByText('Upstream refreshed but local save failed')).toBeVisible()
  await user.selectOptions(section.getByLabelText('Refresh source'), 'scheduled')
  expect(section.getByText('No matching records')).toBeVisible()
  await user.click(section.getByRole('button', { name: 'Clear filters' }))
  expect(section.getAllByRole('listitem')).toHaveLength(3)
  expect(fixture.requests.filter((entry) => entry.path === path)).toHaveLength(1)
  expect(fixture.requests.every((request) => request.method === 'get')).toBe(true)
})

test('channel detail separates unsupported Codex balance history from window status and local consumption', async () => {
  const fixture = await mount({
    entry: '/connections/7',
    extraReads: { '/api/channel/7/codex/refresh/history': { events: [], more: false } },
    windows: [
      {
        ...saved,
        series_id: 'b'.repeat(64),
        source: 'codex_wham_usage_secondary',
        window_type: 'weekly',
        window_seconds: 604800,
        current_available: 82,
        reset_at: now + 7200,
        consumption: { observed: 3.5, unit: 'percent', pair_count: 2, reset_boundaries: 1 },
      },
      {
        ...saved,
        series_id: 'c'.repeat(64),
        source: 'channel_type_57',
        metric_type: 'balance',
        unit: 'usd',
        window_type: 'none',
        window_seconds: undefined,
        status: 'error',
        current_available: null,
      },
      {
        ...saved,
        series_id: 'd'.repeat(64),
        source: 'codex_wham_usage',
        window_type: 'none',
        window_seconds: undefined,
        status: 'error',
        current_available: null,
        consumption: { unit: 'percent', pair_count: 0, interrupted_count: 1 },
      },
    ],
  })
  const windows = await screen.findAllByTestId('connection-window')
  expect(windows).toHaveLength(2)
  expect(within(windows[0]).getByText('7 days')).toBeVisible()
  expect(within(windows[0]).getByText('82% left')).toBeVisible()
  expect(within(windows[0]).getByText('Estimated usage')).toBeVisible()
  expect(within(windows[0]).getByText('3.5 percentage points')).toBeVisible()
  expect(within(windows[1]).getByText('WHAM usage sample failed')).toBeVisible()
  expect(within(windows[1]).getByText('Unknown')).toBeVisible()
  expect(screen.queryByText('5 hours')).not.toBeInTheDocument()
  expect(screen.queryByText('Balance sample failed')).not.toBeInTheDocument()
  await userEvent.setup().click(screen.getByRole('tab', { name: 'History' }))
  expect(await screen.findByText('No matching records')).toBeVisible()
  expect(await screen.findByText(/Balance query.*Balance query unsupported/)).toBeVisible()
  expect(fixture.requests.every((request) => request.method === 'get')).toBe(true)
})

test('connection detail retains distinct current WHAM, historical identity error and relay event with each observation time', async () => {
  await mount({
    entry: '/connections/7',
    windows: [
      saved,
      {
        ...saved,
        series_id: 'b'.repeat(64),
        status: 'error',
        source: 'codex_wham_usage',
        observed_at: now - 3600,
        current_available: null,
      },
      {
        ...saved,
        series_id: 'c'.repeat(64),
        source: 'codex_relay_usage_limit',
        status: 'error',
        window_type: 'none',
        window_seconds: undefined,
        current_available: null,
      },
    ],
  })
  const windows = await screen.findAllByTestId('connection-window')
  expect(windows).toHaveLength(3)
  expect(within(windows[0]).getByText('Snapshot available')).toBeVisible()
  expect(within(windows[0]).getByText('18% left')).toBeVisible()
  expect(
    within(windows[1]).getByText('Historical saved sample error')
  ).toBeVisible()
  expect(within(windows[1]).getByText(/not marked resolved/)).toBeVisible()
  expect(within(windows[2]).getByText('Relay usage-limit event')).toBeVisible()
  for (const window of windows) {
    expect(within(window).getByText(/^Observed /)).toBeVisible()
  }
  expect(screen.queryByText('Usage sample failed')).not.toBeInTheDocument()
})

test('the connection card keeps each saved series with its own status and observation time', async () => {
  await mount({
    windows: [
      saved,
      {
        ...saved,
        series_id: 'b'.repeat(64),
        status: 'error',
        source: 'codex_wham_usage',
        observed_at: now - 3600,
        current_available: null,
      },
      {
        ...saved,
        series_id: 'c'.repeat(64),
        source: 'codex_relay_usage_limit',
        status: 'error',
        window_type: 'none',
        current_available: null,
      },
    ],
  })
  await userEvent.setup().click(await screen.findByRole('button', { name: 'Window details (3), historical records (1)' }))
  const summary = await screen.findByRole('list', { name: 'Saved account windows' })
  expect(summary).toHaveTextContent('Historical saved sample error')
  expect(summary).toHaveTextContent('Snapshot available')
  expect(summary).toHaveTextContent('Relay usage-limit event')
  expect(summary.textContent?.match(/Observed /g)).toHaveLength(3)
  const series = within(summary).getAllByRole('listitem')
  expect(series).toHaveLength(3)
  for (const item of series) {
    expect(within(item).getByText(/Observed /)).toBeVisible()
  }
})

test.each(['/connections', '/connections/7'])('read-only refresh at %s reads saved windows only and preserves unknown usage', async (entry) => {
  const fixture = await mount({ entry, write: false, windows: [saved] })
  const user = userEvent.setup()
  await screen.findByRole('img', { name: /82% used, 18% left/ })
  const before = fixture.requests.length
  fixture.state.windows = [{ ...saved, current_available: null }]
  await user.click(screen.getByRole('button', { name: 'Refresh saved windows' }))
  await waitFor(() =>
    expect(screen.queryByRole('img', { name: /82% used/ })).not.toBeInTheDocument()
  )
  const current = entry === '/connections'
    ? within(screen.getByRole('list', { name: 'Current account windows' }))
    : within(screen.getByRole('region', { name: 'Saved account windows' }))
  expect(current.getByText(/No reliable usage sample/)).toBeVisible()
  expect(screen.queryByText(/100% left/)).not.toBeInTheDocument()
  expect(fixture.requests.slice(before)).toEqual([
    {
      method: 'get',
      path: '/api/channel/quota/changes',
      params: {
        channel_ids: '7',
        range: '24h',
        limit: 2000,
        sort: 'observed_desc',
      },
    },
  ])
})

test('101 independent saved series retain the older failed series instead of truncating it to 100', async () => {
  const windows = Array.from({ length: 101 }, (_, index) => ({
    ...saved, series_id: index.toString(16).padStart(64, '0'), observed_at: now - index,
    status: index === 100 ? 'error' : 'success', current_available: index === 100 ? null : 18,
  }))
  const fixture = await mount({ entry: '/connections/7', windows })
  expect(await screen.findAllByTestId('connection-window')).toHaveLength(101)
  expect(screen.getByText('Historical saved sample error')).toBeVisible()
  expect(fixture.requests.filter((request) => request.path === '/api/channel/quota/changes')).toHaveLength(1)
  expect(fixture.requests.find((request) => request.path === '/api/channel/quota/changes')?.params.limit).toBe(2000)
})

test.each(['/connections', '/connections/7'])('truncated evidence at %s preserves returned failure and never claims missing series have no record', async (entry) => {
  await mount({ entry, windows: [{ ...saved, status: 'error', current_available: null }], windowsMetadata: { total_items: 101, returned_items: 1, items_complete: false } })
  await waitFor(() => expect(screen.getAllByText('Saved quota evidence is incomplete. Missing series and earlier failures may be omitted.')[0]).toBeVisible())
  expect(screen.queryByText('No saved window sample')).not.toBeInTheDocument()
  expect(screen.getAllByText(/WHAM usage sample failed/)[0]).toBeVisible()
  expect(screen.queryByText('Account windows could not be read')).not.toBeInTheDocument()
})

test('a truncated empty reply is unknown evidence rather than proof that no samples exist', async () => {
  await mount({ windows: [], windowsMetadata: { total_items: 101, returned_items: 0, items_complete: false } })
  expect(await screen.findByText('Saved quota evidence is incomplete. Missing series and earlier failures may be omitted.')).toBeVisible()
  expect(screen.queryByText('No saved window sample')).not.toBeInTheDocument()
})

test('visible pages update saved windows and time every 60 seconds, hidden pages wait until visible and unmount stops refresh', async () => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] })
  vi.setSystemTime(now * 1000)
  let visibility = 'visible'
  Object.defineProperty(document, 'visibilityState', {
    configurable: true,
    get: () => visibility,
  })
  const fixture = await mount({
    entry: '/connections/7',
    windows: [{ ...saved, observed_at: now - 270, reset_at: now + 1800 }],
  })
  expect(await screen.findByText('Resets in 30 minutes')).toBeVisible()
  await screen.findByText('Snapshot available')
  const before = fixture.requests.length
  await act(async () => vi.advanceTimersByTimeAsync(59_999))
  expect(fixture.requests).toHaveLength(before)
  await act(async () => vi.advanceTimersByTimeAsync(1))
  await screen.findByText('Stale sample')
  expect(screen.queryByText(/^Resets in /)).not.toBeInTheDocument()
  expect(fixture.requests.slice(before).map((request) => request.path)).toEqual([
    '/api/channel/quota/changes',
  ])
  visibility = 'hidden'
  act(() => document.dispatchEvent(new Event('visibilitychange')))
  await act(async () => vi.advanceTimersByTimeAsync(120_000))
  expect(fixture.requests).toHaveLength(before + 1)
  fixture.state.windows = [{ ...saved, observed_at: now + 180, current_available: 42 }]
  visibility = 'visible'
  await act(async () => document.dispatchEvent(new Event('visibilitychange')))
  await screen.findByText('42% left')
  expect(fixture.requests.slice(before).map((request) => request.path)).toEqual([
    '/api/channel/quota/changes',
    '/api/channel/quota/changes',
  ])
  fixture.teardown()
  teardown = undefined
  await act(async () => vi.advanceTimersByTimeAsync(60_000))
  expect(fixture.requests).toHaveLength(before + 2)
})

test('saved read failure remains a load error and explicit refresh recovers without testing the provider', async () => {
  const fixture = await mount({ entry: '/connections/7', windowsFail: true })
  await screen.findByText('Unable to load account windows')
  const before = fixture.requests.length
  fixture.state.windowsFail = false
  fixture.state.windows = [saved]
  await userEvent.setup().click(screen.getByRole('button', { name: 'Refresh saved windows' }))
  await screen.findByText('Snapshot available')
  expect(screen.queryByText('Unable to load account windows')).not.toBeInTheDocument()
  expect(fixture.requests.slice(before).map((request) => request.path)).toEqual([
    '/api/channel/quota/changes',
  ])
})

test('a pending saved-window refresh disables its button until the read finishes', async () => {
  await mount({ entry: '/connections/7', windows: [saved] })
  await screen.findByText('Snapshot available')
  const adapter = api.defaults.adapter as AxiosAdapter
  let release = () => {}
  const pending = new Promise<void>((resolve) => {
    release = resolve
  })
  api.defaults.adapter = async (config) => {
    await pending
    return adapter(config)
  }
  const refresh = screen.getByRole('button', { name: 'Refresh saved windows' })
  await userEvent.setup().click(refresh)
  expect(refresh).toBeDisabled()
  await act(async () => release())
  await waitFor(() => expect(refresh).toBeEnabled())
})

test('unverified read permission never starts a saved-window timer request', async () => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] })
  const fixture = await mount({ entry: '/connections/7', read: false })
  await screen.findByText('Connection access could not be verified.')
  await act(async () => vi.advanceTimersByTimeAsync(60_000))
  expect(fixture.requests.map((request) => request.path)).toEqual([
    '/api/user/self',
  ])
  expect(
    screen.queryByRole('button', { name: 'Refresh saved windows' })
  ).not.toBeInTheDocument()
})

test.each(['/connections', '/connections/7'])('saved balance capability at %s is visible without a quota ring or provider calls', async (entry) => {
  const fixture = await mount({ entry, items: [{ id: 7, type: 1, name: 'Balance connection', status: 1 }], windows: [{
    channel_id: 7, name: 'Balance connection', metric_type: 'balance', unit: 'usd', source: 'channel_type_1', window_type: 'none', status: 'unsupported', observed_at: now - 20, account_label: 'Synthetic balance identity', series_id: 'b'.repeat(64), data_quality: { success_count: 0, error_count: 3, unsupported_count: 1, invalid_count: 0, reset_boundaries: 0, span_seconds: 120 },
  }] })
  if (entry === '/connections') {
    const evidence = await screen.findByRole('list', { name: 'Saved quota evidence' })
    expect(within(evidence).getByText(/Balance query unsupported/)).toBeVisible()
  } else {
    expect(await screen.findByText('Balance query unsupported')).toBeVisible()
  }
  expect(screen.queryByRole('img', { name: /% used/ })).not.toBeInTheDocument()
  expect(screen.queryByText('Usage sample failed')).not.toBeInTheDocument()
  expect(screen.queryByText('Window reporting unsupported')).not.toBeInTheDocument()
  if (entry === '/connections') {
    expect(screen.getByText('Failed samples in this series: 3')).not.toBeVisible()
    await userEvent.setup().click(screen.getByRole('button', { name: 'Saved evidence details (1)' }))
  }
  expect(screen.getByText('Synthetic balance identity')).toBeVisible()
  expect(screen.getByText('channel_type_1')).toBeVisible()
  expect(screen.getByText('Failed samples in this series: 3')).toBeVisible()
  expect(screen.getByText('Unsupported samples in this series: 1')).toBeVisible()
  expect(screen.queryByText(/recovered|resolved/i)).not.toBeInTheDocument()
  expect(fixture.requests.every((request) => request.method === 'get')).toBe(true)
  expect(fixture.requests.some((request) => /balance|codex\/usage|test/.test(request.path))).toBe(false)
})
