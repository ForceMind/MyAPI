import { expect, it } from 'vitest'

import {
  applyResolutionSelection,
  buildPriceSyncUpdates,
} from '../upstream-ratio-sync-helpers'

const modes = 'billing_setting.billing_mode'
const expressions = 'billing_setting.billing_expr'
const current = { ModelRatio: { fixture: 2 }, [modes]: {}, [expressions]: {} }
const tiered = { ...current, [modes]: { fixture: 'tiered_expr' } }

it('rejects an incomplete tier before saving any changed ratio', () => {
  for (const expr of ['', '  ', 'same']) {
    expect(buildPriceSyncUpdates(current, {
      ...tiered, ModelRatio: { fixture: 3 }, [expressions]: { fixture: expr },
    })).toBeNull()
  }
  expect(buildPriceSyncUpdates(current, tiered)).toBeNull()
})

it('keeps the mode and expression together without copying unrelated prices', () => {
  const expr = 'tier("base", p * 2)'
  const updates = buildPriceSyncUpdates(current, {
    ...tiered, [expressions]: { fixture: expr },
  })
  expect(updates).toEqual([
    { key: modes, value: JSON.stringify(tiered[modes]) },
    { key: expressions, value: JSON.stringify({ fixture: expr }) },
  ])
  expect(buildPriceSyncUpdates(current, { ...current, ModelRatio: { fixture: 4 } }))
    .toEqual([{ key: 'ModelRatio', value: '{"fixture":4}' }])
})

it('does not pair a new source with the previous selection’s expression', () => {
  const result = applyResolutionSelection(
    { fixture: { billing_mode: 'tiered_expr', billing_expr: 'tier("old", p)' } },
    { fixture: { billing_mode: { current: null, upstreams: { other: 'tiered_expr' }, confidence: {} } } },
    { model: 'fixture', sourceName: 'other', ratioType: 'billing_mode', value: 'tiered_expr' }
  )
  expect(result.fixture).toEqual({ billing_mode: 'tiered_expr' })
})
