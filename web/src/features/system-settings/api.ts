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
import { api, type ApiRequestConfig } from '@/lib/api'

import type {
  ConfirmPaymentComplianceResponse,
  FetchUpstreamRatiosRequest,
  LogCleanupTask,
  PaymentFundingOptionsUpdateRequest,
  SystemOptionsResponse,
  SystemTaskListResponse,
  SystemTaskResponse,
  TypedBulkOptionsUpdateRequest,
  TypedBulkOptionsUpdateResponse,
  TypedBulkRevisionResponse,
  UpdateOptionRequest,
  UpdateOptionResponse,
  UpstreamChannelsResponse,
  UpstreamRatiosResponse,
} from './types'

export async function getSystemOptions() {
  const res = await api.get<SystemOptionsResponse>('/api/option/')
  return res.data
}

export async function updateSystemOption(request: UpdateOptionRequest) {
  const res = await api.put<UpdateOptionResponse>('/api/option/', request, { skipAuthRefresh: true })
  return res.data
}

export async function getOptionsTypedBulkRevision() {
  const res = await api.get<TypedBulkRevisionResponse>(
    '/api/option/typed-bulk/revision'
  )
  return res.data
}

export async function updateOptionsTypedBulk(
  request: TypedBulkOptionsUpdateRequest
) {
  // skipErrorHandler: the mutation hook owns 409/400 presentation so the
  // global interceptor does not double-toast.
  const res = await api.put<TypedBulkOptionsUpdateResponse>(
    '/api/option/typed-bulk',
    request,
    { skipErrorHandler: true, skipBusinessError: true, skipAuthRefresh: true }
  )
  return res.data
}

export async function updatePaymentFundingOptions(
  request: PaymentFundingOptionsUpdateRequest
) {
  const res = await api.put<UpdateOptionResponse>(
    '/api/option/payment-funding',
    request,
    { skipAuthRefresh: true }
  )
  return res.data
}

export async function confirmPaymentCompliance() {
  const res = await api.post<ConfirmPaymentComplianceResponse>(
    '/api/option/payment_compliance',
    { confirmed: true },
    { skipAuthRefresh: true }
  )
  return res.data
}

export async function startLogCleanupTask(targetTimestamp: number) {
  const res = await api.post<SystemTaskResponse<LogCleanupTask>>(
    '/api/system-task/log-cleanup',
    null,
    {
      params: { target_timestamp: targetTimestamp },
      skipAuthRefresh: true,
    }
  )
  return res.data
}

export async function getCurrentLogCleanupTask() {
  const res = await api.get<SystemTaskResponse<LogCleanupTask | null>>(
    '/api/system-task/current',
    {
      params: { type: 'log_cleanup' },
    }
  )
  return res.data
}

export async function getSystemTask(taskId: string) {
  const res = await api.get<SystemTaskResponse<LogCleanupTask>>(
    `/api/system-task/${taskId}`
  )
  return res.data
}

export async function listSystemTasks(limit = 20, config?: ApiRequestConfig) {
  const res = await api.get<SystemTaskListResponse>('/api/system-task/list', {
    ...config,
    params: { ...config?.params, limit },
  })
  return res.data
}

export async function resetModelRatios() {
  const res = await api.post<UpdateOptionResponse>(
    '/api/option/rest_model_ratio',
    undefined,
    { skipAuthRefresh: true }
  )
  return res.data
}

export async function getUpstreamChannels() {
  const res = await api.get<UpstreamChannelsResponse>(
    '/api/ratio_sync/channels'
  )
  return res.data
}

export async function fetchUpstreamRatios(request: FetchUpstreamRatiosRequest) {
  const res = await api.post<UpstreamRatiosResponse>(
    '/api/ratio_sync/fetch',
    request
  )
  return res.data
}
