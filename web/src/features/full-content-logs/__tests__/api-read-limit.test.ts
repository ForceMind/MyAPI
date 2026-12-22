import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { getFullContentLogDetail, getFullContentLogs } from '../api'
import { EMPTY_FULL_CONTENT_FILTERS } from '../lib/list-state'

afterEach(() => vi.restoreAllMocks())

test('filters saved summaries on the server without opening their bodies', async () => {
  const get = vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: {} } })
  await getFullContentLogs({
    page: 2,
    pageSize: 20,
    filters: { ...EMPTY_FULL_CONTENT_FILTERS, modelConsistency: 'variant' },
  })
  expect(get).toHaveBeenCalledExactlyOnceWith('/api/full-content-logs', expect.objectContaining({
    params: expect.objectContaining({ p: 2, page_size: 20, model_consistency: 'variant' }),
  }))
})

test.each([
  ['default preview', undefined, 1024 * 1024],
  ['explicit larger read', 16 * 1024 * 1024, 16 * 1024 * 1024],
] as const)('%s retains a finite same-request body read budget', async (_name, requested, expected) => {
  const get = vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: {} } })
  await getFullContentLogDetail('saved/request-id', undefined, requested)
  expect(get).toHaveBeenCalledExactlyOnceWith('/api/full-content-logs/saved%2Frequest-id', expect.objectContaining({ params: { max_response_bytes: expected } }))
})
