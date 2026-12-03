/*
Copyright (C) 2026 ForceMind

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as published by
the Free Software Foundation, either version 3 of the License, or any later
version.
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { AxiosAdapter, InternalAxiosRequestConfig } from 'axios'
import type { AnchorHTMLAttributes } from 'react'
import { Toaster } from 'sonner'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { PRODUCT_CAPABILITIES } from '@/lib/product-edition'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { OverviewPage } from '../overview-page'

// The page reads and writes its selection through the route's search; this
// stands in for the URL so a test can start from a shared link and observe
// every navigation the page makes.
const url = vi.hoisted(() => {
  let search: Record<string, unknown> = {}
  const listeners = new Set<() => void>()
  return {
    navigations: [] as Record<string, unknown>[],
    get: () => search,
    set(next: Record<string, unknown>) {
      search = next
      listeners.forEach((listener) => listener())
    },
    subscribe(listener: () => void) {
      listeners.add(listener)
      return () => void listeners.delete(listener)
    },
  }
})

vi.mock('@tanstack/react-router', async () => {
  const { useSyncExternalStore } = await import('react')
  const router = {
    state: { location: { state: { __TSR_key: 'overview-entry' } } },
  }
  return {
    useRouter: () => router,
    useLocation: ({
      select,
    }: {
      select: (location: typeof router.state.location) => unknown
    }) => select(router.state.location),
    Link: ({
      to,
      params,
      search,
      state: _state,
      children,
      ...attributes
    }: AnchorHTMLAttributes<HTMLAnchorElement> & {
      to: string
      params?: Record<string, string>
      search?: Record<string, unknown>
      state?: unknown
    }) => {
      const query = new URLSearchParams(
        Object.entries(search ?? {})
          .filter(([, value]) => value !== undefined)
          .map(([key, value]) => [
            key,
            Array.isArray(value) ? value.join(',') : String(value),
          ])
      ).toString()
      return (
        <a
          {...attributes}
          href={`${to.replaceAll(/\$(\w+)/g, (_, name) => params?.[name] ?? '')}${
            query ? `?${query}` : ''
          }`}
        >
          {children}
        </a>
      )
    },
    getRouteApi: () => ({
      useSearch: () => useSyncExternalStore(url.subscribe, url.get),
      useNavigate:
        () =>
        (options: {
          search:
            | Record<string, unknown>
            | ((previous: Record<string, unknown>) => Record<string, unknown>)
        }) => {
          const next =
            typeof options.search === 'function'
              ? options.search(url.get())
              : options.search
          url.navigations.push({ ...options, search: next })
          url.set(next)
          return Promise.resolve()
        },
    }),
  }
})
// These panels have their own tests; here only their presence matters.
vi.mock('../summary-cards', () => ({
  SummaryCards: () => <section aria-label='Funds summary' />,
}))
vi.mock('../performance-health-panel', () => ({
  PerformanceHealthPanel: () => <section aria-label='Performance health' />,
}))
vi.mock('../announcements-panel', () => ({
  AnnouncementsPanel: () => <section aria-label='Announcements' />,
}))
vi.mock('../api-info-panel', () => ({ ApiInfoPanel: () => null }))
vi.mock('../faq-panel', () => ({ FAQPanel: () => null }))
vi.mock('../uptime-panel', () => ({ UptimePanel: () => null }))

const NOW = Math.floor(Date.now() / 1000)
type Row = Record<string, unknown>
const row = (overrides: Row): Row => ({
  id: 1,
  user_id: 1,
  created_at: NOW - 60,
  type: 2,
  content: 'PRIVATE CONTENT SENTINEL',
  token_name: 'Desktop Key',
  token_id: 21,
  model_name: 'synthetic-model',
  prompt_tokens: 10,
  completion_tokens: 5,
  use_time: 2,
  channel: 1,
  channel_name: 'Synthetic connection',
  request_id: 'REQ-OK',
  other: JSON.stringify({
    request_outcome: 'completed',
    usage_outcome: 'reported',
  }),
  ...overrides,
})

let requests: InternalAxiosRequestConfig[]
let logRows: Row[]
// Failures of the 24 hours that are older than the sampled latest rows.
let olderFailures: Row[]
let logFailures: number
let countFailures: boolean | 'failure-only'
let channelTotals: { all: number; enabled: number }
let channelItems: Row[]
let keyItems: Row[]
const originalAdapter = api.defaults.adapter
const clients: QueryClient[] = []

function setUser(role: number, grants: Record<string, boolean> = {}, id = 1) {
  useAuthStore.getState().auth.setUser({
    id,
    username: `user-${id}`,
    role,
    request_count: 3,
    permissions: { admin_permissions: { channel: grants } },
  })
}

beforeEach(() => {
  url.navigations = []
  url.set({})
  requests = []
  logRows = [row({})]
  olderFailures = []
  logFailures = 0
  countFailures = false
  channelTotals = { all: 3, enabled: 2 }
  channelItems = [
    { id: 1, type: 57, name: 'Account A link', status: 1, priority: 5 },
    { id: 2, type: 57, name: 'Account B link', status: 1, priority: 3 },
    { id: 3, type: 1, name: 'Metered link', status: 2, priority: 0 },
  ]
  keyItems = [
    {
      id: 21,
      name: 'Desktop Key',
      status: 1,
      group: 'default',
      remain_quota: 0,
      unlimited_quota: true,
      expired_time: -1,
    },
  ]
  const adapter: AxiosAdapter = async (config) => {
    requests.push(config)
    const requestUrl = config.url ?? ''
    const path = requestUrl.split('?')[0]
    const query = new URLSearchParams(requestUrl.split('?')[1] ?? '')
    let data: unknown = { success: true, data: {} }
    if (path === '/api/user/self') {
      data = { success: true, data: useAuthStore.getState().auth.user }
    } else if (path === '/api/log' || path === '/api/log/self') {
      // `result=failed` as the server applies it: error rows that are not a
      // settlement review and not rejected before sending.
      const matching =
        query.get('result') === 'failed'
          ? [...logRows, ...olderFailures].filter(
              (item) =>
                item.type === 5 &&
                !['usage_pending_review', 'usage_settlement_pending'].includes(
                  String(item.content)
                ) &&
                !String(item.other).includes('"preflight_rejected":true')
            )
          : logRows
      if (query.get('page_size') === '1') {
        const type = query.has('type') ? Number(query.get('type')) : null
        data =
          countFailures === true ||
          (countFailures === 'failure-only' && query.get('result') === 'failed')
            ? { success: false, message: 'private count detail' }
            : {
                success: true,
                data: {
                  items: [],
                  total: matching.filter(
                    (item) => type === null || item.type === type
                  ).length,
                },
              }
      } else if (query.get('result') === 'failed') {
        data = {
          success: true,
          data: { items: matching, total: matching.length },
        }
      } else if (logFailures > 0) {
        logFailures--
        data = { success: false, message: 'private upstream detail' }
      } else {
        data = {
          success: true,
          data: { items: logRows, total: logRows.length },
        }
      }
    } else if (path === '/api/channel') {
      const enabled = config.params?.status === 'enabled'
      data = {
        success: true,
        data: {
          items: enabled ? [] : channelItems,
          total: enabled ? channelTotals.enabled : channelTotals.all,
        },
      }
    } else if (path === '/api/channel/quota/changes') {
      data = {
        success: true,
        data: {
          items: [
            {
              channel_id: 1,
              series_id: 'a',
              name: 'Account A',
              account_label: 'Account A',
              metric_type: 'codex_rate_limit',
              unit: 'percent',
              status: 'success',
              window_type: 'five_hour',
              window_seconds: 18000,
              current_available: 18,
              observed_at: NOW - 30,
            },
            {
              channel_id: 2,
              series_id: 'b',
              name: 'Account B',
              account_label: 'Account B',
              metric_type: 'codex_rate_limit',
              unit: 'percent',
              status: 'success',
              window_type: 'weekly',
              window_seconds: 604800,
              current_available: 60,
              observed_at: NOW - 30,
            },
          ],
        },
      }
    } else if (path === '/pg/keys') {
      data = {
        success: true,
        data: {
          items: keyItems,
          total: keyItems.length,
          page: 1,
          page_size: 100,
        },
      }
    } else if (path === '/api/full-content-logs') {
      data = { success: true, data: { enabled: true, items: [], total: 0 } }
    }
    return { config, status: 200, statusText: 'OK', headers: {}, data }
  }
  api.defaults.adapter = adapter
})

afterEach(() => {
  clients.splice(0).forEach((client) => client.clear())
  api.defaults.adapter = originalAdapter
  useAuthStore.getState().auth.reset('idle')
  localStorage.clear()
  vi.restoreAllMocks()
})

function renderOverview(status: Record<string, unknown> = {}, withToaster = false) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  client.setQueryData(['status'], status)
  render(
    <QueryClientProvider client={client}>
      <OverviewPage />
      {withToaster && <Toaster />}
    </QueryClientProvider>
  )
  return client
}

const paths = () => requests.map((config) => (config.url ?? '').split('?')[0])
const board = () => screen.getByTestId('flow-board')
const core = () => screen.getByTestId('flow-core')
const node = (name: string) =>
  within(board())
    .getAllByRole('button')
    .find((button) => button.dataset.flowNode === name) as HTMLElement

function mockPhone() {
  vi.spyOn(window, 'matchMedia').mockImplementation(
    (query: string) =>
      ({
        matches: query === '(max-width: 1023px)',
        media: query,
        onchange: null,
        addEventListener: () => undefined,
        removeEventListener: () => undefined,
        addListener: () => undefined,
        removeListener: () => undefined,
        dispatchEvent: () => false,
      }) as MediaQueryList
  )
}

describe('overview for an ordinary user', () => {
  test('reads only its own call records, never channels, and shows only its Keys and requests', async () => {
    setUser(ROLE.USER)
    renderOverview()
    const recent = await screen.findByRole('region', {
      name: 'Recent requests',
    })
    expect(await within(recent).findByText('Desktop Key')).toBeVisible()
    expect(
      within(recent).queryByRole('columnheader', { name: 'Connection' })
    ).not.toBeInTheDocument()
    expect(screen.queryByText(/PRIVATE CONTENT/)).not.toBeInTheDocument()
    expect(paths().every((path) => !path.startsWith('/api/channel'))).toBe(true)
    expect(paths()).toContain('/api/log/self')
    expect(paths()).not.toContain('/api/log')
    // No upstream column, no account windows, no upstream actions.
    expect(
      within(board()).queryByRole('heading', { name: /Upstream/ })
    ).not.toBeInTheDocument()
    expect(within(board()).queryByRole('img')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('link', { name: 'Add connection' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Pending requests' })
    ).not.toBeInTheDocument()
    expect(await within(board()).findByText('Desktop Key')).toBeVisible()
  })

  test('a completed request without usage stays successful and invents no tokens', async () => {
    setUser(ROLE.USER)
    logRows = [
      row({
        type: 5,
        prompt_tokens: 0,
        completion_tokens: 0,
        other: JSON.stringify({
          request_outcome: 'completed',
          usage_outcome: 'missing',
        }),
      }),
    ]
    renderOverview()
    const recent = await screen.findByRole('region', {
      name: 'Recent requests',
    })
    expect(await within(recent).findByText('Request successful')).toBeVisible()
    expect(within(recent).queryByText(/0 Tokens/)).not.toBeInTheDocument()
    expect(
      within(within(recent).getByRole('table')).getByText(/Usage not provided/)
    ).toBeVisible()
    const attention = screen.getByRole('region', { name: 'Needs attention' })
    expect(
      within(attention).getByText('1 requests completed without a usage report')
    ).toBeVisible()
    expect(within(core()).getByText(/Usage not provided: 1/)).toBeVisible()
  })

  test('without Keys the board offers to create one from the safe list, never reading Key objects', async () => {
    setUser(ROLE.USER)
    keyItems = []
    logRows = []
    renderOverview()
    expect(await within(board()).findByText('No API Keys yet')).toBeVisible()
    expect(
      within(board()).getByRole('link', { name: 'Create API Key' })
    ).toHaveAttribute('href', '/keys')
    expect(paths()).toContain('/pg/keys')
    expect(paths().some((path) => path.startsWith('/api/token'))).toBe(false)
  })

  test('a failed read shows a generic retry without the server message, then the rows', async () => {
    setUser(ROLE.USER)
    logFailures = 1
    renderOverview()
    const recent = await screen.findByRole('region', {
      name: 'Recent requests',
    })
    expect(
      await within(recent).findByText('Unable to load recent requests')
    ).toBeVisible()
    expect(
      screen.queryByText(/private upstream detail/)
    ).not.toBeInTheDocument()
    // Counts that could not be read are unknown, not zero.
    expect(within(node('key-21')).getByText('Unknown')).toBeVisible()
    expect(within(core()).getAllByText('—').length).toBeGreaterThan(0)
    await userEvent
      .setup()
      .click(within(recent).getByRole('button', { name: 'Retry' }))
    expect(await within(recent).findByText('Desktop Key')).toBeVisible()
  })

  test('an unreadable 24-hour count is shown as unavailable, never 0', async () => {
    setUser(ROLE.USER)
    countFailures = true
    renderOverview()
    await waitFor(() =>
      expect(
        within(core()).getByText('Last 24 h').nextElementSibling
      ).toHaveTextContent('—')
    )
    expect(screen.queryByText(/private count detail/)).not.toBeInTheDocument()
  })

  test('an invalid timestamp degrades to an unknown time', async () => {
    setUser(ROLE.USER)
    logRows = [row({ created_at: Number.MAX_VALUE })]
    renderOverview()
    const recent = await screen.findByRole('region', {
      name: 'Recent requests',
    })
    await within(recent).findByText('Desktop Key')
    expect(within(recent).getByText('Unknown')).toBeVisible()
  })
})

describe('selecting a flow node', () => {
  beforeEach(() => {
    logRows = [
      row({ id: 3, token_id: 22, token_name: 'Laptop Key', request_id: 'R3' }),
      row({ id: 2, token_id: 21, request_id: 'R2', channel: 2 }),
      row({ id: 1, token_id: 21, request_id: 'R1' }),
    ]
    keyItems = [
      { id: 21, name: 'Desktop Key', status: 1 },
      { id: 22, name: 'Laptop Key', status: 1 },
    ]
  })

  test('counts each Key by its stable ID among the sampled requests', async () => {
    setUser(ROLE.USER)
    renderOverview()
    await waitFor(() =>
      expect(within(node('key-21')).getByText('2 requests')).toBeVisible()
    )
    expect(within(node('key-22')).getByText('1 requests')).toBeVisible()
  })

  test('selecting a Key writes it to the URL and filters the requests with a clearable chip', async () => {
    setUser(ROLE.USER)
    renderOverview()
    const recent = await screen.findByRole('region', {
      name: 'Recent requests',
    })
    await within(recent).findByText('Laptop Key')
    const user = userEvent.setup()
    await user.click(node('key-21'))
    expect(url.navigations.at(-1)).toMatchObject({
      search: { key: 21, connection: undefined },
      resetScroll: false,
    })
    expect(node('key-21')).toHaveAttribute('aria-pressed', 'true')
    expect(within(recent).queryByText('Laptop Key')).not.toBeInTheDocument()
    expect(within(recent).getAllByText('Desktop Key')).toHaveLength(2)
    expect(within(recent).getByTestId('flow-filter-chip')).toHaveTextContent(
      'Key: Desktop Key'
    )
    expect(
      within(recent).getByRole('link', { name: 'View call records' })
    ).toHaveAttribute('href', '/usage-logs/common?tokenId=21')

    await user.click(
      within(recent).getByRole('button', { name: 'Clear filter' })
    )
    expect(url.get()).toEqual({ key: undefined, connection: undefined })
    expect(node('key-21')).toHaveAttribute('aria-pressed', 'false')
    expect(within(recent).getByText('Laptop Key')).toBeVisible()
    expect(within(recent).queryByTestId('flow-filter-chip')).toBeNull()
  })

  test('selecting the same node again clears the filter', async () => {
    setUser(ROLE.USER)
    renderOverview()
    await waitFor(() => expect(node('key-21')).toBeDefined())
    const user = userEvent.setup()
    await user.click(node('key-21'))
    await user.click(node('key-21'))
    expect(url.get()).toEqual({ key: undefined, connection: undefined })
  })

  test('a shared or refreshed link restores the selected Key', async () => {
    url.set({ key: 22 })
    setUser(ROLE.USER)
    renderOverview()
    const recent = await screen.findByRole('region', {
      name: 'Recent requests',
    })
    expect(await within(recent).findByText('Laptop Key')).toBeVisible()
    expect(within(recent).queryByText('Desktop Key')).not.toBeInTheDocument()
    expect(node('key-22')).toHaveAttribute('aria-pressed', 'true')
  })

  test('an administrator filters by connection and the URL names it', async () => {
    setUser(ROLE.ADMIN, { read: true, write: true })
    url.set({ connection: 2 })
    renderOverview()
    const recent = await screen.findByRole('region', {
      name: 'Recent requests',
    })
    await waitFor(() =>
      expect(node('connection-2')).toHaveAttribute('aria-pressed', 'true')
    )
    expect(
      within(recent)
        .getAllByRole('link')
        .map((link) => link.getAttribute('href'))
    ).toEqual(
      expect.arrayContaining([
        '/usage-logs/request/R2',
        '/usage-logs/common?channel=2',
      ])
    )
    expect(
      within(recent).queryByRole('link', { name: /R1|R3/ })
    ).not.toBeInTheDocument()
    expect(within(recent).getByTestId('flow-filter-chip')).toHaveTextContent(
      'Upstream: Account B link'
    )
  })

  test('on a phone selecting a node brings the requests into view', async () => {
    mockPhone()
    const scroll = vi.spyOn(HTMLElement.prototype, 'scrollIntoView')
    setUser(ROLE.USER)
    renderOverview()
    await waitFor(() => expect(node('key-21')).toBeDefined())
    await userEvent.setup().click(node('key-21'))
    expect(scroll).toHaveBeenCalledTimes(1)
    expect(scroll.mock.contexts[0]).toBe(
      screen.getByRole('region', { name: 'Recent requests' })
    )
  })
})

describe('overview for a channel administrator', () => {
  test('shows connections with saved windows, failures and links them to filtered places', async () => {
    setUser(ROLE.ADMIN, { read: true, write: true })
    logRows = [
      row({
        id: 2,
        request_id: 'REQ-FAIL',
        type: 5,
        other: JSON.stringify({ request_outcome: 'failed' }),
      }),
      row({ id: 1 }),
    ]
    renderOverview()
    expect(await within(core()).findByText('50%')).toBeVisible()
    const attention = screen.getByRole('region', { name: 'Needs attention' })
    expect(
      await within(attention).findByText('1 connections are disabled')
    ).toBeVisible()
    expect(
      within(attention).getByRole('link', {
        name: /1 connections are disabled/,
      })
    ).toHaveAttribute('href', '/connections?status=disabled')
    // The exact 24-hour count and its link both use `result=failed`.
    expect(
      within(attention)
        .getByRole('link', { name: /1 requests failed in 24 hours/ })
        .getAttribute('href')
    ).toMatch(
      /^\/usage-logs\/common\?type=5&startTime=\d+&endTime=\d+&result=failed$/
    )
    const account = node('connection-1')
    expect(
      within(account).getByRole('img', { name: /82% used, 18% left/ })
    ).toHaveTextContent('82%')
    expect(within(node('connection-3')).getByText('Metered')).toBeVisible()
    expect(within(node('connection-3')).getByText('Disabled')).toBeVisible()
    const recent = screen.getByRole('region', { name: 'Recent requests' })
    // Every row opens its request's details directly.
    const links = within(recent)
      .getAllByRole('link')
      .map((link) => link.getAttribute('href'))
    expect(links).toContain('/usage-logs/request/REQ-FAIL')
    expect(
      screen.getByRole('link', { name: 'Add connection' })
    ).toHaveAttribute('href', '/connections')
  })

  test('hiding and undoing a disabled connection reminder keep failure and settlement links available', async () => {
    setUser(ROLE.SUPER_ADMIN, { read: true })
    logRows = [
      row({
        id: 2,
        request_id: 'REQ-FAIL',
        type: 5,
        other: JSON.stringify({ request_outcome: 'failed' }),
      }),
    ]
    const user = userEvent.setup()
    renderOverview({}, true)
    const hide = await screen.findByRole('button', { name: 'Hide disabled connection reminder' })
    await user.click(hide)
    expect(screen.queryByRole('link', { name: '1 connections are disabled' })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: '1 requests failed in 24 hours' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Pending requests' })).toBeVisible()
    expect(await screen.findByText('Disabled connection reminder hidden for 24 hours')).toBeVisible()
    const undo = screen.getByRole('button', { name: 'Undo' })
    undo.focus()
    await user.keyboard('{Enter}')
    expect(screen.getByRole('link', { name: '1 connections are disabled' })).toHaveAttribute('href', '/connections?status=disabled')
    expect(requests.every((request) => request.method === 'get')).toBe(true)
  })

  test('a dismissed reminder is scoped to the account and comes back after 24 hours', async () => {
    let now = NOW * 1000
    vi.spyOn(Date, 'now').mockImplementation(() => now)
    setUser(ROLE.SUPER_ADMIN, { read: true })
    const user = userEvent.setup()
    renderOverview()
    await user.click(await screen.findByRole('button', { name: 'Hide disabled connection reminder' }))
    cleanup()

    now += 23 * 60 * 60 * 1000
    const client = renderOverview()
    await screen.findByRole('button', { name: 'Pending requests' })
    await waitFor(() => expect(client.isFetching()).toBe(0))
    expect(screen.queryByRole('link', { name: '1 connections are disabled' })).not.toBeInTheDocument()

    act(() => setUser(ROLE.SUPER_ADMIN, { read: true }, 2))
    expect(await screen.findByRole('link', { name: '1 connections are disabled' })).toBeVisible()
    cleanup()

    now += 60 * 60 * 1000
    setUser(ROLE.SUPER_ADMIN, { read: true })
    renderOverview()
    expect(await screen.findByRole('link', { name: '1 connections are disabled' })).toBeVisible()
  })

  test('a fresh disabled count invalidates the previous dismissal for future visits', async () => {
    setUser(ROLE.ADMIN, { read: true })
    const user = userEvent.setup()
    const client = renderOverview()
    await user.click(await screen.findByRole('button', { name: 'Hide disabled connection reminder' }))
    channelTotals = { all: 3, enabled: 1 }
    await act(async () => {
      await client.invalidateQueries({ queryKey: ['overview', 'connections'] })
    })
    expect(await screen.findByRole('link', { name: '2 connections are disabled' })).toBeVisible()
    channelTotals = { all: 3, enabled: 2 }
    await act(async () => {
      await client.invalidateQueries({ queryKey: ['overview', 'connections'] })
    })
    expect(await screen.findByRole('link', { name: '1 connections are disabled' })).toBeVisible()
    cleanup()
    renderOverview()
    expect(await screen.findByRole('link', { name: '1 connections are disabled' })).toBeVisible()
  })

  test('a malformed connection total is unavailable, never a fabricated zero', async () => {
    setUser(ROLE.ADMIN, { read: true })
    channelTotals = { all: -1, enabled: 0 }
    renderOverview()
    expect(
      await within(board()).findByText('Connections could not be loaded.')
    ).toBeVisible()
    expect(
      within(board()).getByRole('heading', { name: 'Upstream' })
    ).toBeVisible()
    expect(
      screen.queryByText(/connections are disabled/)
    ).not.toBeInTheDocument()
  })

  test('without channel read permission no channel or window is requested', async () => {
    setUser(ROLE.ADMIN, { read: false })
    renderOverview()
    await screen.findByRole('region', { name: 'Recent requests' })
    await waitFor(() => expect(paths()).toContain('/api/user/self'))
    expect(paths().some((path) => path.startsWith('/api/channel'))).toBe(false)
    expect(
      within(board()).queryByRole('heading', { name: /Upstream/ })
    ).not.toBeInTheDocument()
  })
})

describe('gateway core card by edition', () => {
  test.each([
    'https://gateway.example.test/tenant/v1',
    ' https://gateway.example.test/tenant/v1/// ',
  ])(
    'configured access address %s uses the same single version suffix as Key delivery',
    (configured) => {
      setUser(ROLE.USER)
      renderOverview({ server_address: configured, product_edition: 'full' })
      expect(
        within(core()).getByText('https://gateway.example.test/tenant/v1')
      ).toBeVisible()
      expect(
        within(core()).getByText('Configured server address')
      ).toBeVisible()
      expect(
        within(core()).queryByText('https://gateway.example.test/tenant/v1/v1')
      ).not.toBeInTheDocument()
    }
  )

  test('Lite shows the current access address and that it was opened on this computer', async () => {
    setUser(ROLE.USER)
    renderOverview({
      product_edition: 'lite',
      version: '0.2.0-beta.26',
      capabilities: Object.fromEntries(
        PRODUCT_CAPABILITIES.map((capability) => [capability, false])
      ),
    })
    await userEvent.click(
      screen.getByRole('button', { name: 'Request flow and statistics' })
    )
    const card = core()
    expect(within(card).getByText(`${window.location.origin}/v1`)).toBeVisible()
    expect(within(card).getByText('Current access address')).toBeVisible()
    expect(
      within(card).getByText(
        /Lite · 0\.2\.0-beta\.26 · Opened on this computer/
      )
    ).toBeVisible()
  })

  test('Full shows the configured server address and no local access mode', async () => {
    setUser(ROLE.USER)
    renderOverview({
      server_address: 'https://gateway.example.test/',
      version: '0.2.0-beta.26',
    })
    const card = core()
    expect(
      within(card).getByText('https://gateway.example.test/v1')
    ).toBeVisible()
    expect(within(card).getByText('Configured server address')).toBeVisible()
    expect(within(card).getByText(/Full · 0\.2\.0-beta\.26/)).toBeVisible()
    expect(
      within(card).queryByText(/Opened on this computer/)
    ).not.toBeInTheDocument()
  })

  test('a missing version is said to be missing', () => {
    setUser(ROLE.USER)
    renderOverview()
    expect(within(core()).getByText(/Version not provided/)).toBeVisible()
  })
})

describe('Lite access tasks and optional flow details', () => {
  test('an administrator opens existing management pages, copies the real address and expands the existing flow with the keyboard', async () => {
    setUser(ROLE.ADMIN, { read: true, write: true })
    const user = userEvent.setup()
    const copy = vi
      .spyOn(navigator.clipboard, 'writeText')
      .mockResolvedValue(undefined)
    renderOverview({
      product_edition: 'lite',
      server_address: 'https://gateway.example.test/team',
    })
    const tasks = screen.getByRole('region', { name: 'Start using MyAPI' })
    expect(
      await within(tasks).findByRole('link', { name: 'Open connections' })
    ).toHaveAttribute('href', '/connections')
    expect(
      within(tasks).getByRole('link', { name: 'Open API Keys' })
    ).toHaveAttribute('href', '/keys')
    expect(
      within(tasks).getByRole('link', { name: 'Choose a Key' })
    ).toHaveAttribute('href', '/keys')
    expect(
      within(tasks).getByText(
        'Select a Key, then open its Delivery tab to copy the address and Key or import a client configuration.'
      )
    ).toBeVisible()
    await user.click(
      within(tasks).getByRole('button', { name: 'Copy Base URL' })
    )
    expect(copy).toHaveBeenCalledWith('https://gateway.example.test/team/v1')
    await within(board()).findByText('Account A link')
    await screen.findByText('Account A')
    const toggle = screen.getByRole('button', {
      name: 'Request flow and statistics',
    })
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    expect(core()).not.toBeVisible()
    expect(
      screen.queryByRole('complementary', { name: 'Desktop window and tray' })
    ).not.toBeInTheDocument()
    const beforeOpen = requests.length
    act(() => toggle.focus())
    await user.keyboard('{Enter}')
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    expect(core()).toBeVisible()
    expect(await within(board()).findByText('Account A link')).toBeVisible()
    expect(within(core()).getByText('Last 24 h')).toBeVisible()
    expect(within(board()).getByText(/Node counts cover all/)).toBeVisible()
    expect(url.navigations.at(-1)).toMatchObject({
      search: { flow: 'expanded' },
      replace: true,
      resetScroll: false,
    })
    expect(requests).toHaveLength(beforeOpen)
    await user.keyboard(' ')
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    expect(core()).not.toBeVisible()
    expect(
      paths().some((path) => /\/test|\/models|\/api\/token/.test(path))
    ).toBe(false)
    expect(requests.every((request) => request.method === 'get')).toBe(true)
  })

  test('without connection permission the task has no connection link, and hidden Key navigation has no substitute action', async () => {
    setUser(ROLE.USER)
    renderOverview({
      product_edition: 'lite',
      SidebarModulesAdmin: JSON.stringify({ console: { token: false } }),
    })
    const tasks = screen.getByRole('region', { name: 'Start using MyAPI' })
    expect(
      within(tasks).queryByRole('link', { name: 'Open connections' })
    ).not.toBeInTheDocument()
    expect(
      within(tasks).queryByRole('link', { name: 'Open API Keys' })
    ).not.toBeInTheDocument()
    expect(
      within(tasks).queryByRole('link', { name: 'Choose a Key' })
    ).not.toBeInTheDocument()
    expect(
      within(tasks).getAllByText('This task is not available for this account.')
    ).toHaveLength(3)
    expect(
      within(tasks).getByText(
        'Ask an administrator to configure a connection for this account.'
      )
    ).toBeVisible()
    expect(
      within(tasks).getAllByText(
        'Ask an administrator how to obtain an API Key.'
      )
    ).toHaveLength(2)
    expect(
      within(tasks).queryByText(
        'Open connections to review saved upstream settings.'
      )
    ).not.toBeInTheDocument()
    expect(
      within(tasks).queryByText(
        'Open API Keys to create a Key or select an existing one.'
      )
    ).not.toBeInTheDocument()
    await screen.findByRole('region', { name: 'Recent requests' })
    expect(paths().some((path) => path.startsWith('/api/channel'))).toBe(false)
  })

  test('unavailable counts stay outside the closed flow and explicit recovery reuses the saved-record read', async () => {
    setUser(ROLE.USER)
    countFailures = true
    const client = renderOverview({ product_edition: 'lite' })
    const status = screen.getByRole('region', { name: 'Saved data status' })
    expect(
      await within(status).findByText('24-hour request counts are unavailable.')
    ).toBeVisible()
    expect(within(status).getByRole('status')).toHaveClass('bg-warning-muted')
    expect(core()).not.toBeVisible()
    expect(screen.queryByText(/private count detail/)).not.toBeInTheDocument()
    countFailures = false
    await userEvent.click(
      within(status).getByRole('button', { name: 'View details and retry' })
    )
    expect(core()).toBeVisible()
    await waitFor(() =>
      expect(
        within(core()).getByText('Last 24 h').nextElementSibling
      ).toHaveTextContent('1')
    )
    expect(paths().some((path) => path.startsWith('/api/token'))).toBe(false)
    countFailures = 'failure-only'
    await act(async () => {
      await client.refetchQueries({ queryKey: ['overview', 'request-counts'] })
    })
    expect(
      await within(status).findByText('Failure count is unavailable.')
    ).toBeVisible()
    expect(
      within(status).queryByText('24-hour request counts are unavailable.')
    ).not.toBeInTheDocument()
    expect(
      within(core()).getByText('Last 24 h').nextElementSibling
    ).toHaveTextContent('1')
    expect(within(status).getByRole('status')).toHaveClass('bg-warning-muted')
  })

  test('window and Key read failures remain visible while flow details are closed', async () => {
    setUser(ROLE.ADMIN, { read: true })
    const adapter = api.defaults.adapter as AxiosAdapter
    api.defaults.adapter = async (config) => {
      if (
        config.url?.startsWith('/api/channel/quota/changes') ||
        config.url === '/pg/keys'
      ) {
        requests.push(config)
        return {
          config,
          status: 200,
          statusText: 'OK',
          headers: {},
          data: { success: false, message: 'private fixture details' },
        }
      }
      return adapter(config)
    }
    renderOverview({ product_edition: 'lite' })
    const status = screen.getByRole('region', { name: 'Saved data status' })
    expect(
      await within(status).findByText('API Keys could not be loaded.')
    ).toBeVisible()
    const failures = await within(status).findAllByText(
      'Account windows could not be read'
    )
    failures.forEach((item) => expect(item).toBeVisible())
    expect(core()).not.toBeVisible()
    expect(
      screen.queryByText('private fixture details')
    ).not.toBeInTheDocument()
  })

  test('unsupported Codex balance history does not inflate the number of failed accounts', async () => {
    setUser(ROLE.ADMIN, { read: true })
    const saved = [
      {
        channel_id: 1,
        name: 'Legacy generic balance',
        series_id: 'legacy-codex-balance',
        metric_type: 'balance',
        unit: 'usd',
        source: 'channel_type_57',
        status: 'error',
        observed_at: NOW - 20,
      },
      {
        channel_id: 2,
        name: 'Real WHAM failure',
        series_id: 'failed-window',
        metric_type: 'codex_rate_limit',
        unit: 'percent',
        source: 'codex_wham_usage',
        status: 'error',
        observed_at: NOW - 10,
      },
    ]
    const adapter = api.defaults.adapter as AxiosAdapter
    api.defaults.adapter = async (config) => {
      if (config.url?.startsWith('/api/channel/quota/changes')) {
        return {
          config,
          status: 200,
          statusText: 'OK',
          headers: {},
          data: { success: true, data: { items: saved } },
        }
      }
      return adapter(config)
    }
    renderOverview({ product_edition: 'full' })
    expect(await screen.findByText('Accounts with failed samples: 1')).toBeVisible()
    expect(screen.queryByText('Accounts with failed samples: 2')).not.toBeInTheDocument()
  })

  test('saved remaining windows, observation times and existing attention remain outside closed details', async () => {
    setUser(ROLE.ADMIN, { read: true })
    const observation = (
      channel: number,
      series: string,
      overrides: Row = {}
    ): Row => ({
      channel_id: channel,
      series_id: series,
      name: 'Shared account',
      account_label: 'Shared account',
      metric_type: 'codex_rate_limit',
      unit: 'percent',
      status: 'success',
      source: 'codex_wham_usage_snapshot',
      window_type: 'five_hour',
      window_seconds: 18000,
      current_available: 60,
      observed_at: NOW - 30,
      ...overrides,
    })
    const saved = [
      observation(1, 'new-success', { current_available: 18 }),
      observation(1, 'older-error', {
        status: 'error',
        source: 'codex_wham_usage_error',
        observed_at: NOW - 90,
      }),
      observation(1, 'unavailable-balance', {
        metric_type: 'balance',
        unit: 'USD',
        source: 'saved_balance',
        status: 'unavailable',
      }),
      observation(1, 'success-balance', {
        metric_type: 'balance',
        unit: 'EUR',
        source: 'saved_balance',
        current_available: 5,
      }),
      observation(2, 'other-connection'),
      observation(3, 'third-connection'),
      observation(4, 'unsupported-connection', { status: 'unsupported' }),
      observation(5, 'fifth-connection'),
      observation(6, 'sixth-connection'),
      observation(7, 'unshown-error', { status: 'error' }),
      observation(0, 'unassigned-error', { status: 'error' }),
    ]
    const adapter = api.defaults.adapter as AxiosAdapter
    api.defaults.adapter = async (config) => {
      if (config.url?.startsWith('/api/channel/quota/changes')) {
        requests.push(config)
        return {
          config,
          status: 200,
          statusText: 'OK',
          headers: {},
          data: { success: true, data: { items: saved } },
        }
      }
      return adapter(config)
    }
    renderOverview({ product_edition: 'lite' })
    const status = screen.getByRole('region', { name: 'Saved data status' })
    const evidence = await within(status).findByRole('region', {
      name: 'Saved quota evidence',
    })
    await within(evidence).findByRole('region', { name: 'Account A link (#1)' })
    await within(evidence).findByRole('region', { name: 'Account B link (#2)' })
    const first = within(evidence).getByRole('region', {
      name: 'Account A link (#1)',
    })
    const second = within(evidence).getByRole('region', {
      name: 'Account B link (#2)',
    })
    expect(within(first).getAllByRole('listitem')).toHaveLength(2)
    expect(within(first).getAllByText('Shared account')).toHaveLength(2)
    expect(
      within(first).getByText('Historical saved sample error')
    ).toBeVisible()
    expect(within(first).getByText(/Balance query: Unknown/)).toBeVisible()
    expect(within(first).queryByText(/18% left/)).not.toBeInTheDocument()
    expect(within(second).getByText(/60% left/)).toBeVisible()
    expect(
      within(second).queryByText(/Historical saved sample error/)
    ).not.toBeInTheDocument()
    expect(within(second).queryByText(/USD|EUR/)).not.toBeInTheDocument()
    expect(within(first).getAllByText(/Observed /)).toHaveLength(2)
    expect(within(evidence).getAllByRole('region')).toHaveLength(6)
    expect(
      within(evidence).getByRole('region', { name: 'Connection #6' })
    ).toBeVisible()
    expect(
      within(evidence).queryByRole('region', { name: 'Connection #7' })
    ).not.toBeInTheDocument()
    expect(
      within(evidence).getByText(
        'Showing 6 of 7 read connections. Unshown connections are not assumed safe.'
      )
    ).toBeVisible()
    expect(
      within(evidence).getByText('Read observations marked as failed: 3')
    ).toBeVisible()
    expect(
      within(evidence).getByText(
        'Connection ownership is unknown for 1 read observations. Review the complete saved records.'
      )
    ).toBeVisible()
    expect(
      within(evidence).queryByRole('region', { name: 'Connection #0' })
    ).not.toBeInTheDocument()
    expect(
      within(evidence)
        .getAllByRole('link', { name: 'View all saved windows' })
        .every((link) => link.getAttribute('href') === '/upstream-accounts')
    ).toBe(true)
    const unsupported = within(evidence).getByRole('region', {
      name: 'Connection #4',
    })
    expect(
      within(unsupported).getByText('Window reporting unsupported')
    ).not.toHaveClass('text-warning', 'text-destructive')
    expect(await screen.findByText('1 connections are disabled')).toBeVisible()
    expect(core()).not.toBeVisible()
    const user = userEvent.setup()
    const toggle = within(first).getByRole('button', {
      name: 'Saved observations (4)',
    })
    const beforeOpen = requests.length
    act(() => toggle.focus())
    await user.keyboard('{Enter}')
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    expect(within(first).getByText(/18% left/)).toBeVisible()
    expect(within(first).getByText(/5 EUR/)).toBeVisible()
    expect(within(second).queryByText(/5 EUR|18% left/)).not.toBeInTheDocument()
    expect(within(first).getByText(/not marked resolved/)).toBeVisible()
    expect(requests).toHaveLength(beforeOpen)
  })

  test('a pending safe Key read is named before the optional details and does not become a completed task', async () => {
    setUser(ROLE.USER)
    let release!: () => void
    const pending = new Promise<void>((resolve) => {
      release = resolve
    })
    const adapter = api.defaults.adapter as AxiosAdapter
    api.defaults.adapter = async (config) => {
      if (config.url === '/pg/keys') await pending
      return adapter(config)
    }
    renderOverview({ product_edition: 'lite' })
    const status = screen.getByRole('region', { name: 'Saved data status' })
    expect(within(status).getByText('Loading API Keys...')).toBeVisible()
    expect(within(status).getByRole('status')).toHaveClass('bg-muted')
    expect(within(status).getByRole('status')).not.toHaveClass(
      'bg-warning-muted'
    )
    expect(core()).not.toBeVisible()
    await act(async () => release())
    await waitFor(() =>
      expect(
        within(status).queryByText('Loading API Keys...')
      ).not.toBeInTheDocument()
    )
    expect(screen.getByRole('link', { name: 'Choose a Key' })).toHaveAttribute(
      'href',
      '/keys'
    )
    expect(screen.queryByText(/Setup complete/)).not.toBeInTheDocument()
  })

  test('unsupported or incomplete saved windows remain explicit outside the flow without fabricated remaining quota', async () => {
    setUser(ROLE.ADMIN, { read: true })
    const adapter = api.defaults.adapter as AxiosAdapter
    api.defaults.adapter = async (config) => {
      if (config.url?.startsWith('/api/channel/quota/changes')) {
        requests.push(config)
        return {
          config,
          status: 200,
          statusText: 'OK',
          headers: {},
          data: {
            success: true,
            data: {
              source_complete: false,
              items: [
                {
                  channel_id: 1,
                  series_id: 'unsupported',
                  name: 'Account A',
                  metric_type: 'codex_rate_limit',
                  unit: 'percent',
                  status: 'unsupported',
                  window_type: 'weekly',
                  current_available: 0,
                  observed_at: NOW - 30,
                },
              ],
            },
          },
        }
      }
      return adapter(config)
    }
    renderOverview({ product_edition: 'lite' })
    const status = screen.getByRole('region', { name: 'Saved data status' })
    expect(
      await within(status).findByText(/Saved quota evidence is incomplete/)
    ).toBeVisible()
    expect(
      within(status).getByText(/Window reporting unsupported/)
    ).toBeVisible()
    expect(within(status).queryByText(/0% left/)).not.toBeInTheDocument()
    expect(core()).not.toBeVisible()
  })

  test('a selected Key opens its restored details unless the URL explicitly keeps them collapsed', async () => {
    setUser(ROLE.USER)
    url.set({ key: 21, activity: 'failed' })
    renderOverview({ product_edition: 'lite' })
    const toggle = screen.getByRole('button', {
      name: 'Request flow and statistics',
    })
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    await userEvent.click(toggle)
    expect(url.get()).toEqual({
      key: 21,
      activity: 'failed',
      flow: 'collapsed',
    })
    expect(core()).not.toBeVisible()
  })

  test('a Lite root operator reaches pending request reviews without opening flow details', async () => {
    setUser(ROLE.SUPER_ADMIN, { read: true })
    renderOverview({ product_edition: 'lite' })
    const attention = await screen.findByRole('region', {
      name: 'Needs attention',
    })
    expect(
      within(attention).getByRole('button', { name: 'Pending requests' })
    ).toBeVisible()
    expect(core()).not.toBeVisible()
  })

  test('a new session for the same actor removes the previous request data from the Lite overview', async () => {
    setUser(ROLE.USER)
    const session = {
      sid: 'session-a',
      current: true,
      login_method: 'password',
      ip: '',
      user_agent: '',
      created_at: 1,
      last_active_at: 1,
      expires_at: 2,
    }
    useAuthStore.setState((state) => ({ auth: { ...state.auth, session } }))
    logRows = [row({ token_name: 'Previous session request' })]
    renderOverview({ product_edition: 'lite' })
    expect(
      await within(
        screen.getByRole('region', { name: 'Recent requests' })
      ).findByText('Previous session request')
    ).toBeVisible()
    logRows = [row({ token_name: 'Current session request' })]
    act(() =>
      useAuthStore.setState((state) => ({
        auth: { ...state.auth, session: { ...session, sid: 'session-b' } },
      }))
    )
    expect(
      screen.queryByText('Previous session request')
    ).not.toBeInTheDocument()
    expect(
      await within(
        screen.getByRole('region', { name: 'Recent requests' })
      ).findByText('Current session request')
    ).toBeVisible()
  })

  test('Desktop guidance uses only the existing electron flag and exposes no service controls', async () => {
    setUser(ROLE.USER)
    const previous = Object.getOwnPropertyDescriptor(window, 'electron')
    Object.defineProperty(window, 'electron', {
      configurable: true,
      value: { isElectron: true },
    })
    try {
      renderOverview({ product_edition: 'lite' })
      const guide = screen.getByRole('complementary', {
        name: 'Desktop window and tray',
      })
      expect(
        within(guide).getByText(
          /Manage the bundled service from the tray\. Closing this window leaves it running/
        )
      ).toBeVisible()
      expect(
        within(guide).getByText(/This page does not change the local service/)
      ).toBeVisible()
      expect(within(guide).queryByRole('button')).not.toBeInTheDocument()
      expect(
        screen.queryByRole('button', { name: /Stop service|LAN/ })
      ).not.toBeInTheDocument()
    } finally {
      if (previous) Object.defineProperty(window, 'electron', previous)
      else Reflect.deleteProperty(window, 'electron')
    }
  })

  test('Full keeps its flow visible and has no Lite setup or Desktop service panel', () => {
    setUser(ROLE.USER)
    renderOverview({ product_edition: 'full' })
    expect(core()).toBeVisible()
    expect(core()).toHaveClass('bg-card', 'text-card-foreground')
    expect(core()).not.toHaveClass('bg-core')
    expect(
      screen.queryByRole('region', { name: 'Start using MyAPI' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Request flow and statistics' })
    ).not.toBeInTheDocument()
  })
})

describe('edition, funding and module boundaries', () => {
  const funding = (mode: 'disabled' | 'enabled' | 'retirement') => ({
    user_funding_mode: mode,
    user_funding_capabilities: { mode, epoch: 3, ready: true },
  })

  test.each([
    ['enabled', true],
    ['retirement', true],
    ['disabled', false],
  ] as const)('confirmed %s funding shows funds: %s', async (mode, shown) => {
    setUser(ROLE.USER)
    renderOverview(funding(mode))
    await screen.findByRole('region', { name: 'Recent requests' })
    expect(
      Boolean(screen.queryByRole('region', { name: 'Funds summary' }))
    ).toBe(shown)
  })

  test('a cached commercial status is not trusted before the server confirms it', async () => {
    setUser(ROLE.USER)
    localStorage.setItem('status', JSON.stringify(funding('enabled')))
    let release!: () => void
    const held = new Promise<void>((resolve) => {
      release = resolve
    })
    const adapter = api.defaults.adapter as AxiosAdapter
    api.defaults.adapter = async (config) => {
      if (config.url === '/api/status') {
        await held
        return {
          config,
          status: 200,
          statusText: 'OK',
          headers: {},
          data: { success: true, data: funding('disabled') },
        }
      }
      return adapter(config)
    }
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    clients.push(client)
    render(
      <QueryClientProvider client={client}>
        <OverviewPage />
      </QueryClientProvider>
    )
    await screen.findByRole('region', { name: 'Recent requests' })
    expect(
      screen.queryByRole('region', { name: 'Funds summary' })
    ).not.toBeInTheDocument()
    await act(async () => release())
    await waitFor(() =>
      expect(client.getQueryData(['status'])).toMatchObject(funding('disabled'))
    )
    expect(
      screen.queryByRole('region', { name: 'Funds summary' })
    ).not.toBeInTheDocument()
  })

  test('Lite hides site content and performance panels even when their switches are on', async () => {
    setUser(ROLE.ADMIN, { read: true })
    renderOverview({
      announcements_enabled: true,
      product_edition: 'lite',
      capabilities: Object.fromEntries(
        PRODUCT_CAPABILITIES.map((capability) => [capability, false])
      ),
    })
    await screen.findByRole('region', { name: 'Recent requests' })
    expect(
      screen.queryByRole('region', { name: 'Announcements' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('region', { name: 'Performance health' })
    ).not.toBeInTheDocument()
  })

  test('Full keeps them for administrators', async () => {
    setUser(ROLE.ADMIN, { read: true })
    renderOverview({ announcements_enabled: true })
    expect(
      await screen.findByRole('region', { name: 'Announcements' })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('region', { name: 'Performance health' })
    ).toBeInTheDocument()
  })

  test('module exclusions remove the Key, connection and review actions', async () => {
    setUser(ROLE.SUPER_ADMIN, { read: true, write: true })
    renderOverview({
      SidebarModulesAdmin: JSON.stringify({
        console: { token: false, log: false },
        admin: { channel: false },
      }),
    })
    await screen.findByRole('region', { name: 'Recent requests' })
    expect(
      screen.queryByRole('link', { name: 'Create API Key' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('link', { name: 'Add connection' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Pending requests' })
    ).not.toBeInTheDocument()
  })

  test('a root operator reaches pending reviews from the overview', async () => {
    setUser(ROLE.SUPER_ADMIN, { read: true })
    renderOverview()
    const attention = await screen.findByRole('region', {
      name: 'Needs attention',
    })
    expect(
      within(attention).getByRole('button', { name: 'Pending requests' })
    ).toBeVisible()
  })

  test('switching accounts removes the previous administrator data', async () => {
    setUser(ROLE.ADMIN, { read: true })
    logRows = [row({ token_name: 'Admin-only Key', token_id: 77 })]
    renderOverview()
    const recent = await screen.findByRole('region', {
      name: 'Recent requests',
    })
    expect(await within(recent).findByText('Admin-only Key')).toBeVisible()
    logRows = [row({ token_name: 'Second user Key', user_id: 2 })]
    act(() => setUser(ROLE.USER, {}, 2))
    expect(await screen.findAllByText('Second user Key')).not.toHaveLength(0)
    expect(screen.queryByText('Admin-only Key')).not.toBeInTheDocument()
    expect(requests.at(-1)?.url).not.toBe(undefined)
  })
})

describe('request failures follow the call records rule (result=failed)', () => {
  const failureRows = () => [
    row({
      id: 4,
      request_id: 'REQ-FAIL',
      type: 5,
      content: 'status_code=502',
      other: JSON.stringify({ request_outcome: 'failed' }),
    }),
    row({
      id: 3,
      request_id: 'REQ-REVIEW',
      type: 5,
      content: 'usage_pending_review',
      other: JSON.stringify({ settlement_status: 'pending_review' }),
    }),
    row({
      id: 2,
      request_id: 'REQ-REJECTED',
      type: 5,
      content: 'input limit',
      other: JSON.stringify({
        request_outcome: 'rejected',
        preflight_rejected: true,
      }),
    }),
    row({ id: 1 }),
  ]

  test('the failure rate and the attention count leave out reviews and rejections before sending', async () => {
    setUser(ROLE.ADMIN, { read: true })
    logRows = failureRows()
    renderOverview()
    // 1 failure among 4 request records.
    expect(await within(core()).findByText('25%')).toBeVisible()
    const attention = screen.getByRole('region', { name: 'Needs attention' })
    expect(
      await within(attention).findByRole('link', {
        name: '1 requests failed in 24 hours',
      })
    ).toHaveAttribute('href', expect.stringContaining('result=failed'))
    expect(
      requests.some(
        (config) =>
          config.url?.startsWith('/api/log?') &&
          config.url.includes('page_size=1') &&
          config.url.includes('result=failed')
      )
    ).toBe(true)
  })

  test('the Failed filter of recent requests lists the result=failed records and links to them', async () => {
    setUser(ROLE.ADMIN, { read: true })
    logRows = failureRows()
    olderFailures = [
      row({
        id: 9,
        created_at: NOW - 20 * 3600,
        request_id: 'REQ-OLDER-FAIL',
        type: 5,
        content: 'status_code=500',
        other: JSON.stringify({ request_outcome: 'failed' }),
      }),
    ]
    renderOverview()
    const recent = await screen.findByRole('region', {
      name: 'Recent requests',
    })
    await within(recent).findByText('Request successful')
    await userEvent.click(
      within(recent).getByRole('button', { name: 'Failed' })
    )
    await waitFor(() =>
      expect(
        within(recent)
          .getAllByRole('link')
          .map((link) => link.getAttribute('href'))
      ).toContain('/usage-logs/request/REQ-FAIL')
    )
    // A failure older than the sampled rows is listed too: the filter reads
    // the server's failures, not the sample.
    expect(
      within(recent)
        .getAllByRole('link')
        .map((link) => link.getAttribute('href'))
    ).toContain('/usage-logs/request/REQ-OLDER-FAIL')
    const hrefs = within(recent)
      .getAllByRole('link')
      .map((link) => link.getAttribute('href') ?? '')
    expect(hrefs).not.toContain('/usage-logs/request/REQ-REVIEW')
    expect(hrefs).not.toContain('/usage-logs/request/REQ-REJECTED')
    expect(
      requests.some(
        (config) =>
          config.url?.includes('result=failed') &&
          !config.url.includes('page_size=1')
      )
    ).toBe(true)
    expect(
      within(recent).getByRole('link', { name: 'View call records' })
    ).toHaveAttribute('href', expect.stringMatching(/type=5.*result=failed/))
  })

  test('the All filter keeps the sampled rows and the link without result', async () => {
    setUser(ROLE.ADMIN, { read: true })
    logRows = failureRows()
    renderOverview()
    const recent = await screen.findByRole('region', {
      name: 'Recent requests',
    })
    await within(recent).findByText('Request successful')
    expect(
      within(recent).getByRole('link', { name: 'View call records' })
    ).toHaveAttribute('href', '/usage-logs/common')
  })
})
