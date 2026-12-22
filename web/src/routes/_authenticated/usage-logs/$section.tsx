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
import { createFileRoute, redirect } from '@tanstack/react-router'
import z from 'zod'

import { connectionKeyContextSchema } from '@/features/connections/key-context'
import {
  keyRequestContextSchema,
  savedKeyIdSchema,
} from '@/features/keys/key-request-context'
import { UsageLogs } from '@/features/usage-logs'
import {
  legacyRequestLinkTarget,
  legacyRequestTabSchema,
} from '@/features/usage-logs/lib/request-page-search'
import {
  isUsageLogsSectionId,
  USAGE_LOGS_DEFAULT_SECTION,
} from '@/features/usage-logs/section-registry'

const logTypeValues = ['0', '1', '2', '3', '4', '5', '6', '7'] as const
const logTypeSearchSchema = z
  .preprocess((value) => {
    if (value == null || value === '') return undefined
    return Array.isArray(value) ? value : [value]
  }, z.array(z.enum(logTypeValues)).optional())
  .catch([])

const usageLogsSearchSchema = z.object({
  tokenId: savedKeyIdSchema.optional(),
  keyReturn: keyRequestContextSchema.optional().catch(undefined),
  returnToKeys: z.boolean().optional().catch(undefined),
  connectionContext: connectionKeyContextSchema.optional().catch(undefined),
  page: z.number().optional().catch(1),
  pageSize: z.number().optional().catch(undefined),
  type: logTypeSearchSchema.optional(),
  // Request failures only (`/api/log?result=failed`): no settlement reviews
  // and no rejections before sending.
  result: z.enum(['failed']).optional().catch(undefined),
  filter: z.string().optional().catch(''),
  model: z.string().optional().catch(''),
  token: z.string().optional().catch(''),
  channel: z.string().optional().catch(''),
  group: z.string().optional().catch(''),
  username: z.string().optional().catch(''),
  requestId: z.string().optional().catch(''),
  modelConsistency: z.string().optional().catch(''),
  upstreamRequestId: z.string().optional().catch(''),
  // Earlier links that opened `requestId` in the request inspector; the
  // route sends them to the request page.
  inspect: z.literal('request').optional().catch(undefined),
  requestTab: legacyRequestTabSchema,
  // Explicitly cleared range; absence still means the initial default range.
  allTime: z.boolean().optional().catch(undefined),
  startTime: z.number().optional(),
  endTime: z.number().optional(),
})

export const Route = createFileRoute('/_authenticated/usage-logs/$section')({
  beforeLoad: ({ params, search }) => {
    const request = legacyRequestLinkTarget(search)
    if (request) {
      throw redirect({
        to: '/usage-logs/request/$requestId',
        params: { requestId: request.requestId },
        search: request.search,
        replace: true,
      })
    }
    if (!isUsageLogsSectionId(params.section)) {
      throw redirect({
        to: '/usage-logs/$section',
        params: { section: USAGE_LOGS_DEFAULT_SECTION },
      })
    }
    // type 仅 common 使用，非 common 时清掉 URL 里的 type
    const hasTypeSearch = Array.isArray(search?.type)
      ? search.type.length > 0
      : search?.type != null && search.type !== ''
    if (params.section !== 'common' && hasTypeSearch) {
      throw redirect({
        to: '/usage-logs/$section',
        params: { section: params.section },
        search: { ...search, type: undefined },
        replace: true,
      })
    }
  },
  validateSearch: usageLogsSearchSchema,
  component: UsageLogs,
})
