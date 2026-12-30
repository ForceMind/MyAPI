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
import { getGroups as getUserGroups } from '@/features/users/api'
import { api, type ApiRequestConfig } from '@/lib/api'

import type {
  AddChannelRequest,
  BatchDeleteParams,
  BatchSetTagParams,
  Channel,
  ChannelBalanceResponse,
  ChannelMutationResponse,
  ChannelQuotaChangesResponse,
  ChannelQuotaAlertDeliveryEventsResponse,
  ChannelQuotaAlertDeliveryRunResponse,
  ChannelQuotaAlertDeliveryStatusResponse,
  ChannelQuotaHistoryGranularity,
  ChannelQuotaHistoryRange,
  ChannelQuotaSamplingStatusResponse,
  ChannelOpsResponse,
  ChannelModelDiscoveryResponse,
  ChannelRoutingPreviewParams,
  ChannelRoutingPreviewResponse,
  ChannelQuotaHistoryResponse,
  ChannelTestResponse,
  CopyChannelParams,
  CopyChannelResponse,
  FetchModelsResponse,
  GetChannelResponse,
  GetChannelsParams,
  GetChannelsResponse,
  MultiKeyManageParams,
  MultiKeyStatusResponse,
  SearchChannelsParams,
  SearchChannelsResponse,
  TagOperationParams,
  CodexLocalAuthStatus,
} from './types'

const channelActionConfig = (
  config: ApiRequestConfig = {}
): ApiRequestConfig => ({
  ...config,
  skipBusinessError: true,
  skipErrorHandler: true,
})

export type CodexUsageResponse = {
  success: boolean
  message?: string
  upstream_status?: number
  data?: Record<string, unknown>
}

/** A persisted Codex rate-limit observation. Percentages are usage (0-100). */
export type CodexUsageHistoryPoint = {
  timestamp: number
  primary_used_percent?: number | null
  secondary_used_percent?: number | null
  primary_reset_at?: number | null
  secondary_reset_at?: number | null
  status?: string
}

export type CodexUsageHistoryData = {
  channel_id?: number
  series_id?: string
  identity_quality?: 'provider_confirmed' | 'credential_scoped' | 'unavailable'
  data_quality?: {
    identity_unavailable_count?: number
    success_count?: number
    error_count?: number
    unsupported_count?: number
    span_seconds?: number
  }
  start?: number
  end?: number
  points: CodexUsageHistoryPoint[]
  current?: CodexUsageHistoryPoint | null
  summary?: {
    primary_change_percent?: number | null
    secondary_change_percent?: number | null
  }
}

export type CodexUsageHistoryResponse = {
  success: boolean
  message?: string
  code?: string
  data?: CodexUsageHistoryData
}

export type CodexOAuthStartResponse = {
  success: boolean
  message?: string
  data?: {
    authorize_url?: string
  }
}

export type CodexOAuthCompleteResponse = {
  success: boolean
  message?: string
  data?: {
    channel_id?: number
    account_id?: string
    email?: string
    expires_at?: string
    last_refresh?: string
  }
}

export type CodexResetCreditsResponse = CodexUsageResponse

export type CodexUsageResetResponse = CodexUsageResponse

export type CodexCredentialRefreshResponse = {
  success: boolean
  message?: string
  data?: {
    expires_at?: string
    last_refresh?: string
    account_id?: string
    email?: string
    channel_id?: number
    channel_type?: number
    channel_name?: string
  }
}

export type CodexLocalAuthStatusResponse = {
  success: boolean
  code?: string
  message?: string
  data?: CodexLocalAuthStatus
}

export type CodexLocalAuthImportResponse = {
  success: boolean
  code?: string
  message?: string
  data?: {
    channel_id?: number
    operation?: 'created' | 'updated'
    account_hint?: string
    email_hint?: string
    last_refresh?: string
    can_refresh?: boolean
  }
}

// ============================================================================
// Base Channel CRUD Operations
// ============================================================================

/**
 * Get paginated list of channels
 */
export async function getChannels(
  params: GetChannelsParams = {},
  requestConfig: ApiRequestConfig = {}
): Promise<GetChannelsResponse> {
  const res = await api.get('/api/channel', { ...requestConfig, params })
  return res.data
}

/**
 * Search channels with filters
 */
export async function searchChannels(
  params: SearchChannelsParams,
  requestConfig: ApiRequestConfig = {}
): Promise<SearchChannelsResponse> {
  const res = await api.get('/api/channel/search', { ...requestConfig, params })
  return res.data
}

/**
 * Get single channel by ID
 */
export async function getChannel(
  id: number,
  requestConfig: ApiRequestConfig = {}
): Promise<GetChannelResponse> {
  const res = await api.get(`/api/channel/${id}`, requestConfig)
  return res.data
}

/**
 * Get channel operations summary for administrators
 */
export async function getChannelOps(): Promise<ChannelOpsResponse> {
  const res = await api.get('/api/channel/ops', channelActionConfig())
  return res.data
}

/**
 * Preview the read-only runtime routing tiers for one explicit group and model.
 */
export async function getChannelRoutingPreview(
  params: ChannelRoutingPreviewParams,
  requestConfig: ApiRequestConfig = {}
): Promise<ChannelRoutingPreviewResponse> {
  const res = await api.get(
    '/api/channel/routing-preview',
    channelActionConfig({ ...requestConfig, params })
  )
  return res.data
}

export interface DistributionQuery {
  group: string
  model: string
  start_time: number
  end_time: number
}

export interface ChannelDistributionData {
  channels: {
    channel_id: number
    name?: string
    weighted: number
    reused: number
    switched: number
    specified: number
    expected: number
  }[]
  unrecorded: number
  other: number
}

export interface CodexRefreshEvent {
  id: number
  time: number
  source: 'scheduled' | 'manual' | 'on_demand'
  result: 'success' | 'failed' | 'reused'
  reason?: 'timeout' | 'persistence' | 'upstream' | 'unavailable'
  expires?: number
}

export async function getChannelDistribution(params: DistributionQuery, signal: AbortSignal) {
  const res = await api.get<{ success: boolean; data?: ChannelDistributionData }>(
    '/api/channel/distribution',
    channelActionConfig({ params, signal, disableDuplicate: true })
  )
  if (!res.data.success || !res.data.data || !Array.isArray(res.data.data.channels)) {
    throw new Error('distribution_unavailable')
  }
  return res.data.data
}

export async function getCodexRefreshHistory(channelId: number, signal: AbortSignal) {
  const res = await api.get<{ success: boolean; data?: { events: CodexRefreshEvent[]; more: boolean } }>(
    `/api/channel/${channelId}/codex/refresh/history`,
    channelActionConfig({ signal, disableDuplicate: true })
  )
  if (!res.data.success || !res.data.data || !Array.isArray(res.data.data.events)) {
    throw new Error('refresh_history_unavailable')
  }
  return res.data.data
}

/**
 * Create new channel(s)
 * Supports single, batch, and multi-key modes
 */
export async function createChannel(
  data: AddChannelRequest,
  operationKey?: string
): Promise<ChannelMutationResponse<{ ids: number[]; replayed: boolean }>> {
  const res = await api.post(
    '/api/channel',
    data,
    channelActionConfig({
      skipAuthRefresh: true,
      headers: operationKey ? { 'Idempotency-Key': operationKey } : undefined,
    })
  )
  return res.data
}

/**
 * Update existing channel
 */
export async function updateChannel(
  id: number,
  data: Partial<Channel>
): Promise<ChannelMutationResponse<Channel>> {
  const res = await api.put(
    '/api/channel/',
    { id, ...data },
    channelActionConfig({ skipAuthRefresh: true })
  )
  return res.data
}

/**
 * Update channel enabled/disabled status.
 */
export async function updateChannelStatus(
  id: number,
  status: number
): Promise<ChannelMutationResponse<boolean>> {
  const res = await api.post(
    `/api/channel/${id}/status`,
    { status },
    channelActionConfig({ skipAuthRefresh: true })
  )
  return res.data
}

/**
 * Batch update channel enabled/disabled status.
 */
export async function batchUpdateChannelStatus(
  ids: number[],
  status: number
): Promise<ChannelMutationResponse<number>> {
  const res = await api.post(
    '/api/channel/status/batch',
    { ids, status },
    channelActionConfig({ skipAuthRefresh: true })
  )
  return res.data
}

/**
 * Delete single channel
 */
export async function deleteChannel(
  id: number
): Promise<ChannelMutationResponse> {
  const res = await api.delete(`/api/channel/${id}`, channelActionConfig({ skipAuthRefresh: true }))
  return res.data
}

/**
 * Batch delete channels
 */
export async function batchDeleteChannels(
  data: BatchDeleteParams
): Promise<ChannelMutationResponse<number>> {
  const res = await api.post('/api/channel/batch', data, channelActionConfig({ skipAuthRefresh: true }))
  return res.data
}

/**
 * Batch set tag for channels
 */
export async function batchSetChannelTag(
  data: BatchSetTagParams
): Promise<ChannelMutationResponse<number>> {
  const res = await api.post(
    '/api/channel/batch/tag',
    data,
    channelActionConfig({ skipAuthRefresh: true })
  )
  return res.data
}

// ============================================================================
// Channel Operations
// ============================================================================

/**
 * Test channel connectivity
 */
export async function testChannel(
  id: number,
  params?: { model?: string; endpoint_type?: string; stream?: boolean }
): Promise<ChannelTestResponse> {
  if (params?.model) {
    const res = await api.post(
      `/api/channel/test/${id}`,
      params,
      channelActionConfig({ skipAuthRefresh: true })
    )
    return res.data
  }
  const res = await api.get(
    `/api/channel/test/${id}`,
    channelActionConfig({ params, skipAuthRefresh: true })
  )
  return res.data
}

/**
 * Update channel balance
 */
export async function updateChannelBalance(
  id: number
): Promise<ChannelBalanceResponse> {
  const res = await api.get(
    `/api/channel/update_balance/${id}`,
    channelActionConfig({ skipAuthRefresh: true })
  )
  return res.data
}

/** Fetch bounded historical quota observations for a channel. */
export async function getChannelQuotaHistory(
  id: number,
  params: {
    series_id?: string
    range?: ChannelQuotaHistoryRange
    start?: string
    end?: string
    metric_type?: string
    window_type?: string
    source?: string
    plan_type?: string
    unit?: string
    currency?: string
    window_seconds?: number
    granularity?: ChannelQuotaHistoryGranularity
    timezone_offset?: number
    rate_window?: string | number
    ewma_half_life?: string | number
    limit?: number
  } = {},
  requestConfig: ApiRequestConfig = {}
): Promise<ChannelQuotaHistoryResponse> {
  const res = await api.get(`/api/channel/${id}/quota/history`, {
    ...channelActionConfig(requestConfig),
    params,
  })
  return res.data
}

/** Resolve Codex windows independently of other providers' movement ranking. */
export async function getCodexQuotaSeries(
  params: {
    range?: ChannelQuotaHistoryRange
    start?: string
    end?: string
    rate_window?: string | number
    ewma_half_life?: string | number
    limit?: number
  } = {}
): Promise<ChannelQuotaChangesResponse> {
  return getChannelQuotaChanges({
    ...params,
    metric_type: 'codex_rate_limit',
    limit: params.limit ?? 2000,
    sort: 'observed_desc',
  })
}

/** Fetch the latest provider-account quota changes across channels. */
export async function getChannelQuotaChanges(
  params: {
    range?: ChannelQuotaHistoryRange
    start?: string
    end?: string
    limit?: number
    sort?:
      | 'abs_change_per_minute'
      | 'change_desc'
      | 'change_asc'
      | 'observed_desc'
      | 'channel'
    metric_type?: string
    window_type?: string
    source?: string
    channel_ids?: string
    rate_window?: string | number
    ewma_half_life?: string | number
    overview_points?: number
  } = {},
  requestConfig: ApiRequestConfig = {}
): Promise<ChannelQuotaChangesResponse> {
  const res = await api.get('/api/channel/quota/changes', {
    ...channelActionConfig(requestConfig),
    params: {
      range: '24h',
      limit: 20,
      sort: 'abs_change_per_minute',
      ...params,
    },
  })
  return res.data
}

/** Read the effective background quota sampler settings. */
export async function getChannelQuotaSamplingStatus(
  requestConfig: ApiRequestConfig = {}
): Promise<ChannelQuotaSamplingStatusResponse> {
  const res = await api.get('/api/channel/quota/status', {
    ...channelActionConfig(requestConfig),
  })
  return res.data
}

export async function getChannelQuotaAlertDeliveryEvents(
  params: {
    p?: number
    page_size?: number
    state?: string
  } = {}
): Promise<ChannelQuotaAlertDeliveryEventsResponse> {
  const res = await api.get('/api/channel/quota/alerts', {
    ...channelActionConfig(),
    params,
  })
  return res.data
}

export async function getChannelQuotaAlertDeliveryStatus(): Promise<ChannelQuotaAlertDeliveryStatusResponse> {
  const res = await api.get(
    '/api/channel/quota/alerts/delivery',
    channelActionConfig()
  )
  return res.data
}

export async function updateChannelQuotaAlertDeliverySettings(request: {
  webhook_url: string
  webhook_secret: string
}): Promise<ChannelQuotaAlertDeliveryStatusResponse> {
  const res = await api.put(
    '/api/channel/quota/alerts/delivery',
    request,
    channelActionConfig({ skipAuthRefresh: true })
  )
  return res.data
}

export async function runChannelQuotaAlertDelivery(): Promise<ChannelQuotaAlertDeliveryRunResponse> {
  const res = await api.post(
    '/api/channel/quota/alerts/delivery/run',
    undefined,
    channelActionConfig({ skipAuthRefresh: true })
  )
  return res.data
}

/**
 * Fetch available models from upstream provider
 */
export async function fetchUpstreamModels(
  id: number
): Promise<FetchModelsResponse> {
  const res = await api.get(
    `/api/channel/fetch_models/${id}`,
    channelActionConfig({ skipAuthRefresh: true })
  )
  return res.data
}

/**
 * Copy/clone a channel
 */
export async function copyChannel(
  id: number,
  params: CopyChannelParams = {}
): Promise<CopyChannelResponse> {
  const { operation_key: operationKey, ...queryParams } = params
  const res = await api.post(
    `/api/channel/copy/${id}`,
    null,
    channelActionConfig({
      skipAuthRefresh: true,
      params: queryParams,
      headers: operationKey ? { 'Idempotency-Key': operationKey } : undefined,
    })
  )
  return res.data
}

/**
 * Fix channel abilities
 */
export async function fixChannelAbilities(): Promise<
  ChannelMutationResponse<{ success: number; fails: number }>
> {
  const res = await api.post(
    '/api/channel/fix',
    undefined,
    channelActionConfig({ skipAuthRefresh: true })
  )
  return res.data
}

/**
 * Delete all disabled channels
 */
export async function deleteDisabledChannels(): Promise<
  ChannelMutationResponse<number>
> {
  const res = await api.delete('/api/channel/disabled', channelActionConfig({ skipAuthRefresh: true }))
  return res.data
}

/**
 * Get channel key (requires 2FA verification)
 */
export async function getChannelKey(
  id: number,
  proofToken?: string
): Promise<{ success: boolean; message?: string; data?: { key: string } }> {
  const res = await api.post(
    `/api/channel/${id}/key`,
    undefined,
    channelActionConfig({
      skipAuthRefresh: true,
      headers: proofToken ? { 'X-Security-Proof': proofToken } : undefined,
    })
  )
  return res.data
}

// ============================================================================
// Codex Channel Operations
// ============================================================================

export async function startCodexOAuth(
  channelId?: number
): Promise<CodexOAuthStartResponse> {
  const path = channelId
    ? `/api/channel/${channelId}/codex/oauth/start`
    : '/api/channel/codex/oauth/start'
  const res = await api.post(path, {}, channelActionConfig({ skipAuthRefresh: true }))
  return res.data
}

export async function completeCodexOAuth(
  input: string,
  channelId?: number,
  create?: AddChannelRequest
): Promise<CodexOAuthCompleteResponse> {
  const path = channelId
    ? `/api/channel/${channelId}/codex/oauth/complete`
    : '/api/channel/codex/oauth/complete'
  const res = await api.post(path, { input, create }, channelActionConfig({ skipAuthRefresh: true }))
  return res.data
}

export async function refreshCodexCredential(
  channelId: number
): Promise<CodexCredentialRefreshResponse> {
  const res = await api.post(
    `/api/channel/${channelId}/codex/refresh`,
    {},
    channelActionConfig({ skipAuthRefresh: true })
  )
  return res.data
}

export async function getCodexLocalAuthStatus(): Promise<CodexLocalAuthStatusResponse> {
  const res = await api.get(
    '/api/channel/codex/local-auth/status',
    channelActionConfig({ disableDuplicate: true })
  )
  return res.data
}

export async function importCodexLocalAuthForNewChannel(
  data: AddChannelRequest,
  proofToken?: string
): Promise<CodexLocalAuthImportResponse> {
  const res = await api.post(
    '/api/channel/codex/local-auth/import',
    data,
    channelActionConfig({
      skipAuthRefresh: true,
      headers: proofToken ? { 'X-Security-Proof': proofToken } : undefined,
    })
  )
  return res.data
}

export async function importCodexLocalAuthForChannel(
  channelId: number,
  proofToken?: string
): Promise<CodexLocalAuthImportResponse> {
  const res = await api.post(
    `/api/channel/${channelId}/codex/local-auth/import`,
    undefined,
    channelActionConfig({
      skipAuthRefresh: true,
      headers: proofToken ? { 'X-Security-Proof': proofToken } : undefined,
    })
  )
  return res.data
}

export async function getCodexUsage(
  channelId: number
): Promise<CodexUsageResponse> {
  const res = await api.get(
    `/api/channel/${channelId}/codex/usage`,
    channelActionConfig({ disableDuplicate: true, skipAuthRefresh: true })
  )
  return res.data
}

/** Fetch persisted Codex usage observations; this endpoint is read-only. */
export async function getCodexUsageHistory(
  channelId: number,
  params: {
    range?: '24h' | '7d' | '30d' | '90d'
    limit?: number
    series_id?: string
  } = {}
): Promise<CodexUsageHistoryResponse> {
  const res = await api.get(
    `/api/channel/${channelId}/codex/usage/history`,
    channelActionConfig({
      disableDuplicate: true,
      params: { range: '30d', limit: 500, ...params },
    })
  )
  return res.data
}

export async function getCodexResetCredits(
  channelId: number
): Promise<CodexResetCreditsResponse> {
  const res = await api.get(
    `/api/channel/${channelId}/codex/usage/reset-credits`,
    channelActionConfig({ disableDuplicate: true, skipAuthRefresh: true })
  )
  return res.data
}

export async function resetCodexUsage(
  channelId: number
): Promise<CodexUsageResetResponse> {
  const res = await api.post(
    `/api/channel/${channelId}/codex/usage/reset`,
    {},
    channelActionConfig({ disableDuplicate: true, skipAuthRefresh: true })
  )
  return res.data
}

// ============================================================================
// Multi-Key Management
// ============================================================================

/**
 * Manage multi-key channel operations
 */
export async function manageMultiKeys(
  params: MultiKeyManageParams
): Promise<MultiKeyStatusResponse | { success: boolean; message?: string }> {
  const res = await api.post(
    '/api/channel/multi_key/manage',
    params,
    channelActionConfig(params.action === 'get_key_status' ? {} : { skipAuthRefresh: true })
  )
  return res.data
}

/**
 * Get key status for multi-key channel
 */
export async function getMultiKeyStatus(
  channelId: number,
  page = 1,
  pageSize = 50,
  status?: number
): Promise<MultiKeyStatusResponse> {
  return manageMultiKeys({
    channel_id: channelId,
    action: 'get_key_status',
    page,
    page_size: pageSize,
    status,
  }) as Promise<MultiKeyStatusResponse>
}

/**
 * Enable a specific key in multi-key channel
 */
export async function enableMultiKey(
  channelId: number,
  keyIndex: number
): Promise<ChannelMutationResponse> {
  return manageMultiKeys({
    channel_id: channelId,
    action: 'enable_key',
    key_index: keyIndex,
  }) as Promise<ChannelMutationResponse>
}

/**
 * Disable a specific key in multi-key channel
 */
export async function disableMultiKey(
  channelId: number,
  keyIndex: number
): Promise<ChannelMutationResponse> {
  return manageMultiKeys({
    channel_id: channelId,
    action: 'disable_key',
    key_index: keyIndex,
  }) as Promise<ChannelMutationResponse>
}

/**
 * Delete a specific key in multi-key channel
 */
export async function deleteMultiKey(
  channelId: number,
  keyIndex: number
): Promise<ChannelMutationResponse> {
  return manageMultiKeys({
    channel_id: channelId,
    action: 'delete_key',
    key_index: keyIndex,
  }) as Promise<ChannelMutationResponse>
}

/**
 * Enable all keys in multi-key channel
 */
export async function enableAllMultiKeys(
  channelId: number
): Promise<ChannelMutationResponse> {
  return manageMultiKeys({
    channel_id: channelId,
    action: 'enable_all_keys',
  }) as Promise<ChannelMutationResponse>
}

/**
 * Disable all keys in multi-key channel
 */
export async function disableAllMultiKeys(
  channelId: number
): Promise<ChannelMutationResponse> {
  return manageMultiKeys({
    channel_id: channelId,
    action: 'disable_all_keys',
  }) as Promise<ChannelMutationResponse>
}

/**
 * Delete all disabled keys in multi-key channel
 */
export async function deleteDisabledMultiKeys(
  channelId: number
): Promise<ChannelMutationResponse<number>> {
  return manageMultiKeys({
    channel_id: channelId,
    action: 'delete_disabled_keys',
  }) as Promise<ChannelMutationResponse<number>>
}

// ============================================================================
// Tag Operations
// ============================================================================

/**
 * Enable all channels with a specific tag
 */
export async function enableTagChannels(
  tag: string
): Promise<ChannelMutationResponse> {
  const res = await api.post(
    '/api/channel/tag/enabled',
    { tag },
    channelActionConfig({ skipAuthRefresh: true })
  )
  return res.data
}

/**
 * Disable all channels with a specific tag
 */
export async function disableTagChannels(
  tag: string
): Promise<ChannelMutationResponse> {
  const res = await api.post(
    '/api/channel/tag/disabled',
    { tag },
    channelActionConfig({ skipAuthRefresh: true })
  )
  return res.data
}

/**
 * Edit all channels with a specific tag
 */
export async function editTagChannels(
  params: TagOperationParams
): Promise<ChannelMutationResponse> {
  const res = await api.put('/api/channel/tag', params, channelActionConfig({ skipAuthRefresh: true }))
  return res.data
}

/**
 * Get models for a specific tag
 */
export async function getTagModels(
  tag: string
): Promise<{ success: boolean; message?: string; data?: string }> {
  const res = await api.get('/api/channel/tag/models', { params: { tag } })
  return res.data
}

// ============================================================================
// Utility Functions
// ============================================================================

/**
 * Fetch models from the current unsaved channel form configuration.
 */
export async function fetchModels(data: {
  base_url: string
  type: number
  key?: string
  channel_id?: number
  advanced_custom?: string
  header_override?: string
  proxy?: string
}): Promise<FetchModelsResponse> {
  const res = await api.post(
    '/api/channel/fetch_models',
    data,
    channelActionConfig({ skipAuthRefresh: true })
  )
  return res.data
}

/**
 * Delete an Ollama model from a channel
 */
export async function deleteOllamaModel(params: {
  channel_id: number
  model_name: string
}): Promise<{ success: boolean; message?: string }> {
  const res = await api.delete(
    '/api/channel/ollama/delete',
    channelActionConfig({ data: params, skipAuthRefresh: true })
  )
  return res.data
}

/**
 * Test all enabled channels
 */
export async function testAllChannels(): Promise<{
  success: boolean
  message?: string
}> {
  const res = await api.get('/api/channel/test', channelActionConfig({ skipAuthRefresh: true }))
  return res.data
}

/**
 * Update balance for all enabled channels
 */
export async function updateAllChannelsBalance(): Promise<{
  success: boolean
  message?: string
}> {
  const res = await api.get(
    '/api/channel/update_balance',
    channelActionConfig({ skipAuthRefresh: true })
  )
  return res.data
}

/**
 * Get all available models
 */
export async function getAllModels(): Promise<{
  success: boolean
  message?: string
  data?: Array<{ id: string; [key: string]: unknown }>
}> {
  const res = await api.get('/api/channel/models')
  return res.data
}

/**
 * Get all enabled models
 */
export async function getEnabledModels(): Promise<{
  success: boolean
  message?: string
  data?: string[]
}> {
  const res = await api.get('/api/channel/models_enabled')
  return res.data
}

// ============================================================================
// Ollama Utilities
// ============================================================================

/**
 * Check Ollama version for a given channel
 */
export async function getOllamaVersion(
  channelId: number
): Promise<{ success: boolean; message?: string; data?: { version: string } }> {
  const res = await api.get(`/api/channel/ollama/version/${channelId}`)
  return res.data
}

// ============================================================================
// Group Management
// ============================================================================

/**
 * Get all available groups (re-exported from users API for convenience)
 */
export const getGroups = getUserGroups

// ============================================================================
// Prefill Groups (Model Groups)
// ============================================================================

/**
 * Get prefill groups for quick model selection
 */
export async function getPrefillGroups(
  type: 'model' | 'group' = 'model'
): Promise<{
  success: boolean
  message?: string
  data?: Array<{ id: number; name: string; items: string | string[] }>
}> {
  const res = await api.get('/api/prefill_group', { params: { type } })
  return res.data
}

export async function getChannelModelDiscovery(
  id: number
): Promise<ChannelModelDiscoveryResponse> {
  const res = await api.get(
    `/api/channel/model-discovery/${id}`,
    channelActionConfig()
  )
  return res.data
}

export async function refreshChannelModelDiscovery(
  id: number
): Promise<ChannelModelDiscoveryResponse> {
  const res = await api.post(
    `/api/channel/model-discovery/${id}`,
    undefined,
    channelActionConfig({ skipAuthRefresh: true })
  )
  return res.data
}

export async function getChannelQuotaEvents(
  params: { p: number; page_size: number; status?: string },
  signal?: AbortSignal
): Promise<ChannelQuotaAlertDeliveryEventsResponse> {
  const res = await api.get('/api/channel/quota/events', {
    ...channelActionConfig(),
    params,
    signal,
  })
  return res.data
}
