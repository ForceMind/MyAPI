import i18next from 'i18next'
import { afterEach, beforeAll, expect, it, vi } from 'vitest'

import { restoreAccountLanguage } from '@/features/auth/lib/auth-redirect'

import { toDocumentLanguage, toIntlLocale } from '../languages'

beforeAll(async () => {
  await import('../config')
})

afterEach(() => {
  localStorage.clear()
  vi.restoreAllMocks()
})

it('uses the same bilingual resources for Full and the embedded Lite interface', async () => {
  const full = await import('../config')
  const lite = await import('../config.minimal')
  expect(lite.default).toBe(full.default)
  expect(Object.keys(full.resources).sort()).toEqual(['en', 'zhCN'])
})

it.each([
  ['zhCN', 'zhCN'], ['zh-CN', 'zhCN'], ['zh_Hans_SG', 'zhCN'],
  ['zh-SG', 'zhCN'], ['zh', 'zhCN'], ['en-GB', 'en'],
  ['zhTW', 'en'], ['zh-TW', 'en'], ['zh-Hant-HK', 'en'],
  ['fr', 'en'], ['ru', 'en'], ['ja', 'en'], ['vi', 'en'],
])('restores a saved %s preference as %s before consulting the browser', async (stored, expected) => {
  vi.spyOn(navigator, 'languages', 'get').mockReturnValue(['zh-CN'])
  localStorage.setItem('i18nextLng', stored)
  await i18next.changeLanguage()
  expect(i18next.resolvedLanguage).toBe(expected)
  const locale = toIntlLocale(i18next.resolvedLanguage)
  const tag = expected === 'zhCN' ? 'zh-CN' : 'en'
  expect(new Intl.DateTimeFormat(locale).resolvedOptions().locale).toBe(tag)
  expect(new Intl.NumberFormat(locale).resolvedOptions().locale).toBe(tag)
  expect(toDocumentLanguage(i18next.resolvedLanguage)).toBe(expected === 'zhCN' ? 'zh-Hans' : 'en')
})

it.each([['zh-Hans', 'zhCN'], ['fr-FR', 'en']])(
  'detects %s as %s on the first visit',
  async (browser, expected) => {
    localStorage.removeItem('i18nextLng')
    vi.spyOn(navigator, 'languages', 'get').mockReturnValue([browser])
    await i18next.changeLanguage()
    expect(i18next.resolvedLanguage).toBe(expected)
  }
)

it('restores an account preference without rewriting the saved settings', async () => {
  const user = { id: 1, username: 'test', role: 1 }
  await i18next.changeLanguage('zhCN')
  const legacy = { ...user, setting: '{"language":"fr"}' }
  await restoreAccountLanguage(legacy)
  expect(i18next.resolvedLanguage).toBe('en')
  expect(legacy.setting).toBe('{"language":"fr"}')
  await restoreAccountLanguage({ ...user, language: '', setting: { language: 'zh-CN' } })
  await restoreAccountLanguage(user)
  expect(i18next.resolvedLanguage).toBe('zhCN')
})
