import { render, screen } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { expect, test } from 'vitest'

import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'

import { DynamicPricingBreakdown } from '../dynamic-pricing-breakdown'

test.each([
  { language: 'en', resource: en, name: 'Full input length' },
  { language: 'zh', resource: zh, name: '完整输入长度' },
])('pricing tiers display the complete input length and exact threshold in $language', async ({ language, resource, name }) => {
  const i18n = createInstance()
  await i18n.init({ lng: language, resources: { [language]: resource }, fallbackLng: false })
  render(
    <I18nextProvider i18n={i18n}>
      <DynamicPricingBreakdown billingExpr='len <= 200000 ? tier("short", p * 2.5 + c * 15) : tier("long", p * 5 + c * 20)' />
    </I18nextProvider>
  )
  expect(screen.getAllByText(`${name} ≤ 200K`)).toHaveLength(2)
})
