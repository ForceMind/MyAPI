/*
Copyright (C) 2026 ForceMind

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { getCoreRowModel, useReactTable } from '@tanstack/react-table'
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { DataTableView } from '@/components/data-table/core/data-table-view'
import { TooltipProvider } from '@/components/ui/tooltip'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { apiKeySchema } from '../../types'
import { useApiKeysColumns } from '../api-keys-columns'
import { ApiKeysDialogs } from '../api-keys-dialogs'
import { ApiKeysProvider, useApiKeys } from '../api-keys-provider'

const keys = [
  apiKeySchema.parse({
    id: 21,
    name: 'Owner fixture',
    key: 'masked',
    status: 1,
    remain_quota: 100,
    used_quota: 0,
    unlimited_quota: false,
    expired_time: -1,
    created_time: 1,
    accessed_time: 1,
    group: 'default',
    model_limits_enabled: false,
  }),
]
const originalAuth = useAuthStore.getState()
const originalConfig = useSystemConfigStore.getState()
let client: QueryClient

function KeysTableFixture() {
  // The real table consumes this context and rebuilds columns when reveal state changes.
  useApiKeys()
  const columns = useApiKeysColumns(1_700_000_000_000)
  const table = useReactTable({
    data: keys,
    columns,
    getCoreRowModel: getCoreRowModel(),
  })
  return <DataTableView table={table} />
}

function renderKeys() {
  return render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <ApiKeysProvider>
          <KeysTableFixture />
          <ApiKeysDialogs />
        </ApiKeysProvider>
      </TooltipProvider>
    </QueryClientProvider>
  )
}

function deferredReveal() {
  let resolve!: (value: {
    data: { success: boolean; data?: { key: string } }
  }) => void
  let reject!: (reason: Error) => void
  const promise = new Promise<{
    data: { success: boolean; data?: { key: string } }
  }>((accept, deny) => {
    resolve = accept
    reject = deny
  })
  return { promise, resolve, reject }
}

beforeEach(() => {
  localStorage.clear()
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  useAuthStore
    .getState()
    .auth.setUser({ id: 2, role: 1, username: 'owner-fixture' })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/status') {
      return { data: { success: true, data: { chats: [] } } }
    }
    if (url === '/api/user/self/groups') {
      return {
        data: {
          success: true,
          data: { default: { desc: 'Default', ratio: 1 } },
        },
      }
    }
    if (url === '/api/token/21/access') {
      return {
        data: {
          success: true,
          data: {
            token_id: 21,
            assigned: true,
            user_revision: 1,
            token_revision: 1,
            models: [
              { model: 'owner-public-model', allowed: true, reasons: [] },
            ],
          },
        },
      }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
})
afterEach(() => {
  cleanup()
  client.clear()
  useAuthStore.setState(originalAuth)
  useSystemConfigStore.setState(originalConfig)
  localStorage.clear()
  vi.restoreAllMocks()
})

test('opening the action menu and assigned access never reads the full Key', async () => {
  const user = userEvent.setup()
  const post = vi.spyOn(api, 'post')
  renderKeys()
  await screen.findByText('1x')
  expect(post).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: 'Open menu' }))
  expect(post).not.toHaveBeenCalled()
  expect(screen.getByRole('button', { name: 'Open menu' })).toHaveAttribute(
    'aria-expanded',
    'true'
  )
  await user.click(
    await screen.findByRole('menuitem', { name: 'Assigned access' })
  )
  await user.click(await screen.findByRole('button', { name: 'Available models (1)' }))
  expect(await screen.findByText('owner-public-model')).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Save assignment' })
  ).not.toBeInTheDocument()
  expect(post).not.toHaveBeenCalled()
  expect(screen.getByRole('dialog', { name: 'Assigned access' })).toBeVisible()
})

test.each(['succeeds', 'fails'] as const)(
  'an open menu retains keyboard selection when an explicit copy %s',
  async (outcome) => {
    const user = userEvent.setup()
    const reveal = deferredReveal()
    const post = vi.spyOn(api, 'post').mockReturnValue(reveal.promise)
    renderKeys()
    await screen.findByText('1x')
    await user.click(screen.getByRole('button', { name: 'Copy Key' }))
    expect(post).toHaveBeenCalledExactlyOnceWith('/api/token/21/key', undefined, {
      skipErrorHandler: true,
      skipBusinessError: true,
      skipAuthRefresh: true,
    })
    const trigger = screen.getByRole('button', { name: 'Open menu' })
    trigger.focus()
    await user.keyboard('{ArrowDown}')
    await user.keyboard('{ArrowDown}')
    const assignment = await screen.findByRole('menuitem', {
      name: 'Assigned access',
    })
    expect(assignment).toHaveFocus()
    await act(async () => {
      if (outcome === 'succeeds') {
        reveal.resolve({
          data: { success: true, data: { key: 'synthetic-secret' } },
        })
      } else reveal.reject(new Error('fixture reveal unavailable'))
    })
    expect(screen.getByRole('button', { name: 'Open menu' })).toHaveAttribute(
      'aria-expanded',
      'true'
    )
    expect(
      screen.getByRole('menuitem', { name: 'Assigned access' })
    ).toHaveFocus()
    await user.keyboard('{Enter}')
    await user.click(await screen.findByRole('button', { name: 'Available models (1)' }))
    expect(await screen.findByText('owner-public-model')).toBeVisible()
  }
)

test('budget action in the menu selects this Key without revealing its secret', async () => {
  const user = userEvent.setup()
  const post = vi.spyOn(api, 'post')
  renderKeys()
  await user.click(screen.getByRole('button', { name: 'Open menu' }))
  const budget = await screen.findByRole('menuitem', { name: 'Usage budgets' })
  expect(budget).toHaveTextContent('Usage budgets')
  await user.click(budget)
  expect(
    await screen.findByRole('dialog', { name: 'API Key usage budgets' })
  ).toBeVisible()
  expect(api.get).toHaveBeenCalledWith(
    '/api/token/21/budget',
    expect.objectContaining({ signal: expect.any(AbortSignal) })
  )
  expect(post).not.toHaveBeenCalled()
})

test('the edit drawer opens model scope directly, protects unsaved changes, and returns to this Key', async () => {
  const user = userEvent.setup()
  const revision = 'a'.repeat(64)
  let key = keys[0]
  let scope = {
    token_id: key.id,
    token_name: key.name,
    model_limits_enabled: true,
    models: ['original-model'],
    revision,
  }
  const fallback = vi.mocked(api.get).getMockImplementation()
  vi.mocked(api.get).mockImplementation(async (url, config) => {
    if (url === '/api/token/21') return { data: { success: true, data: key } }
    if (url === '/api/token/21/model-limits') return { data: { success: true, data: scope } }
    if (url === '/api/token/auto-groups') return { data: { success: true, data: { groups: [], max_count: 5 } } }
    if (url === '/api/user/models') return { data: { success: true, data: ['original-model', 'added-model'] } }
    if (fallback) return fallback(url, config)
    throw new Error(`Unexpected GET ${url}`)
  })
  const put = vi.spyOn(api, 'put').mockImplementation(async (url, body) => {
    if (url === '/api/token/') {
      key = { ...key, name: (body as { name: string }).name }
      scope = { ...scope, token_name: key.name }
      return { data: { success: true, data: key } }
    }
    if (url === '/api/token/21/model-limits') {
      const command = body as { models: string[] }
      scope = { ...scope, models: command.models, revision: 'b'.repeat(64) }
      key = { ...key, model_limits_enabled: true, model_limits: command.models.join(',') }
      return { data: { success: true, data: scope } }
    }
    throw new Error(`Unexpected PUT ${url}`)
  })
  renderKeys()
  await user.click(await screen.findByRole('button', { name: 'Edit' }))
  const drawer = () => screen.findByRole('dialog', { name: 'Update API Key' })
  const editScope = async () => {
    const panel = within(await drawer())
    const advanced = panel.getByRole('button', { name: /Advanced Settings/ })
    if (advanced.getAttribute('aria-expanded') === 'false') await user.click(advanced)
    const button = panel.getByRole('button', { name: 'Edit model scope' })
    await waitFor(() => expect(button).toBeEnabled())
    await user.click(button)
  }
  await editScope()
  const cleanScope = await screen.findByRole('dialog', { name: 'Model scope' })
  await user.click(within(cleanScope).getByRole('button', { name: 'Cancel' }))
  const name = within(await drawer()).getByRole('textbox', { name: 'Name' })
  await waitFor(() => expect(name).toHaveValue('Owner fixture'))
  await user.clear(name)
  await user.type(name, 'Renamed fixture')
  await editScope()
  expect(await screen.findByText('Unsaved changes')).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Keep editing' }))
  expect(name).toHaveValue('Renamed fixture')
  expect(put).not.toHaveBeenCalled()

  await editScope()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  const scopeDialog = within(await screen.findByRole('dialog', { name: 'Model scope' }))
  expect(put).toHaveBeenCalledWith(
    '/api/token/',
    expect.objectContaining({ id: 21, name: 'Renamed fixture' }),
    expect.any(Object)
  )
  expect(put.mock.calls[0][1]).not.toHaveProperty('model_limits_enabled')
  expect(put.mock.calls[0][1]).not.toHaveProperty('model_limits')
  await user.click(await scopeDialog.findByRole('button', { name: 'added-model' }))
  await user.click(scopeDialog.getByRole('button', { name: 'Save model scope' }))
  expect(put).toHaveBeenCalledWith(
    '/api/token/21/model-limits',
    { expected_revision: revision, model_limits_enabled: true, models: ['original-model', 'added-model'] },
    expect.any(Object)
  )
  const reopened = within(await drawer())
  expect(await reopened.findByDisplayValue('Renamed fixture')).toBeVisible()
  expect(await reopened.findByText('original-model,added-model')).toBeVisible()
})
