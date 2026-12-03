import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import i18next from 'i18next'
import { afterEach, expect, test, vi } from 'vitest'

import chinese from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { CONNECTION, mountConnections } from './connections-page-fixture'

vi.mock('@/hooks/use-sidebar-config', () => ({ useIsSidebarModuleVisible: () => true }))
const originalAuth = useAuthStore.getState()
const originalAdapter = api.defaults.adapter
const originalMatchMedia = Object.getOwnPropertyDescriptor(window, 'matchMedia')
let teardown: (() => void) | undefined
afterEach(async () => {
  await i18next.changeLanguage('en')
  i18next.removeResourceBundle('zhCN', 'translation')
  teardown?.()
  api.defaults.adapter = originalAdapter
  useAuthStore.setState(originalAuth)
  if (originalMatchMedia) Object.defineProperty(window, 'matchMedia', originalMatchMedia)
  else Reflect.deleteProperty(window, 'matchMedia')
  vi.restoreAllMocks()
})

test.each([
  { entry: '/connections', language: 'en', weight: 'Weight', increment: 'Increment', decrement: 'Decrement', saved: 'Saved' },
  { entry: '/connections/7?tab=routing', language: 'en', weight: 'Weight', increment: 'Increment', decrement: 'Decrement', saved: 'Saved' },
  { entry: '/connections', language: 'zhCN', weight: '权重', increment: '增加', decrement: '减少', saved: '已保存' },
  { entry: '/connections/7?tab=routing', language: 'zhCN', weight: '权重', increment: '增加', decrement: '减少', saved: '已保存' },
])('routing fields at $entry in $language edit directly while preserving the location and avoiding provider work', async ({ entry, language, weight, increment, decrement, saved }) => {
  i18next.addResourceBundle('zhCN', 'translation', chinese.translation)
  await i18next.changeLanguage(language)
  const fixture = await mountConnections({ entry })
  teardown = fixture.teardown
  const group = await screen.findByRole('group', { name: weight })
  expect(within(group).getByRole('button', { name: decrement })).toBeDisabled()
  const put = vi.spyOn(api, 'put').mockImplementation(async (_url, data) => {
    fixture.state.items = [{ ...CONNECTION, ...(data as { weight: number }) }]
    return { data: { success: true, committed: true, data: fixture.state.items[0] } }
  })
  const location = fixture.router.state.location.href
  fireEvent.click(within(group).getByRole('button', { name: increment }))
  expect(put).not.toHaveBeenCalled()
  await act(async () => fireEvent.blur(within(group).getByRole('button', { name: '1' }), { relatedTarget: document.body }))
  await waitFor(() => expect(within(group).getByText(saved, { exact: true })).toBeVisible())
  expect(put).toHaveBeenCalledExactlyOnceWith('/api/channel/', { id: 7, weight: 1 }, expect.objectContaining({ skipAuthRefresh: true }))
  expect(fixture.router.state.location.href).toBe(location)
  expect(fixture.requests.some((request) => request.method !== 'get' || /\/test\//.test(request.path))).toBe(false)
})

test.each(['/connections', '/connections/7?tab=routing'])('fresh read-only access at %s keeps routing values visible and prevents edits', async (entry) => {
  const fixture = await mountConnections({ entry, write: false })
  teardown = fixture.teardown
  const group = await screen.findByRole('group', { name: 'Weight' })
  expect(within(group).getByRole('button', { name: '0' })).toBeDisabled()
  expect(within(group).getByRole('button', { name: 'Increment' })).toBeDisabled()
  expect(fixture.requests.every((request) => request.method === 'get')).toBe(true)
})
