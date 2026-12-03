/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import type { i18n as I18nInstance } from 'i18next'

export const AVAILABLE_INTERFACE_LANGUAGE_OPTIONS = [
  { code: 'zhCN', label: '简体中文' },
  { code: 'en', label: 'English' },
] as const

export type InterfaceLanguageCode =
  (typeof AVAILABLE_INTERFACE_LANGUAGE_OPTIONS)[number]['code']

export function normalizeInterfaceLanguage(
  value?: string | null
): InterfaceLanguageCode {
  if (typeof value !== 'string') return 'en'
  const tag = value.trim().replaceAll('_', '-').toLowerCase()
  if (tag === 'zhcn') return 'zhCN'
  if (tag !== 'zh' && !tag.startsWith('zh-')) return 'en'

  try {
    const locale = new Intl.Locale(tag).maximize()
    return locale.script === 'Hans' ? 'zhCN' : 'en'
  } catch {
    return 'en'
  }
}

/**
 * Convert an interface language code (the values i18next uses, such as `zhCN` /
 * `zhTW`) into a valid BCP-47 locale tag that the `Intl.*` APIs accept.
 *
 * `new Intl.NumberFormat('zhCN')` throws `RangeError: Invalid language tag`, so
 * any locale derived from `i18n.language` / `i18n.resolvedLanguage` MUST be run
 * through this before it reaches an `Intl` constructor. Unknown values fall back
 * to `undefined`, which makes `Intl` use the runtime default locale.
 */
export function toIntlLocale(value?: string | null): string | undefined {
  if (!value) return undefined
  switch (value) {
    case 'zhCN':
      return 'zh-CN'
    case 'zhTW':
      return 'zh-TW'
    default:
      break
  }
  try {
    return Intl.getCanonicalLocales(value)[0]
  } catch {
    return undefined
  }
}

/**
 * Convert an interface language code into the BCP-47 tag written to
 * `<html lang>`. Chinese uses script subtags (`zh-Hans` / `zh-Hant`) because
 * the script, not the region, decides which CJK glyphs and font stack apply
 * (see the `:lang()` blocks in styles/theme.css).
 */
export function toDocumentLanguage(value?: string | null): string {
  if (value === 'zhCN') return 'zh-Hans'
  if (value === 'zhTW') return 'zh-Hant'
  return toIntlLocale(value) ?? 'en'
}

/**
 * Keep `<html lang>` equal to the interface language: screen readers pick
 * pronunciation from it, and the CSS font stacks are selected with `:lang()`.
 * Applies the current language immediately (i18next may already have
 * initialised) and then follows every language change.
 */
export function syncDocumentLanguage(instance: I18nInstance): void {
  if (typeof document === 'undefined') return
  const apply = (language?: string) => {
    document.documentElement.lang = toDocumentLanguage(
      instance.resolvedLanguage ?? language
    )
  }
  apply(instance.language)
  instance.on('languageChanged', apply)
}
