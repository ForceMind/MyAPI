import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { afterEach, expect, it, vi } from 'vitest'

import { LanguageSwitcher } from '@/components/language-switcher'
import { LanguagePreferencesCard } from '@/features/profile/components/language-preferences-card'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

afterEach(() => {
  useAuthStore.getState().auth.reset()
  localStorage.clear()
  vi.restoreAllMocks()
})

it('offers the same two choices in both controls and saves only explicit selections', async () => {
  await import('../config')
  await i18next.changeLanguage('en')
  useAuthStore.getState().auth.setUser({ id: 1, username: 'test', role: 1 })
  const put = vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } })
  const refresh = vi.fn()
  const user = userEvent.setup()
  render(<><LanguageSwitcher /><LanguagePreferencesCard onProfileUpdate={refresh} /></>)
  await user.click(screen.getByRole('button'))
  const menu = screen.getByRole('menu')
  expect(within(menu).getAllByRole('menuitemradio').map(item => item.textContent)).toEqual(['简体中文', 'English'])
  expect(put).not.toHaveBeenCalled()
  await user.click(within(menu).getByRole('menuitemradio', { name: '简体中文' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
  expect(put).toHaveBeenNthCalledWith(1, '/api/user/self', { language: 'zhCN' }, { skipAuthRefresh: true })
  expect(screen.getByRole('combobox')).toHaveTextContent('简体中文')
  expect(localStorage.getItem('i18nextLng')).toBe('zhCN')
  await user.click(screen.getByRole('combobox'))
  const list = screen.getByRole('listbox')
  expect(within(list).getAllByRole('option').map(item => item.textContent)).toEqual(['简体中文', 'English'])
  await user.click(within(list).getByRole('option', { name: 'English' }))
  await waitFor(() => expect(refresh).toHaveBeenCalledTimes(1))
  expect(put).toHaveBeenCalledTimes(2)
  expect(put).toHaveBeenNthCalledWith(2, '/api/user/self', { language: 'en' }, { skipAuthRefresh: true })
  expect(localStorage.getItem('i18nextLng')).toBe('en')
  await i18next.changeLanguage()
  expect(i18next.resolvedLanguage).toBe('en')
})
