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
import * as z from 'zod'

// ============================================================================
// API Key Schema & Types
// ============================================================================

export const apiKeySchema = z.object({
  id: z.number(),
  name: z.string(),
  key: z.string(),
  status: z.number(), // 1: enabled, 2: disabled, 3: expired, 4: exhausted
  remain_quota: z
    .number()
    .int()
    .min(Number.MIN_SAFE_INTEGER)
    .max(Number.MAX_SAFE_INTEGER),
  used_quota: z.number().int().min(0).max(Number.MAX_SAFE_INTEGER),
  quota_version: z.string().optional(),
  metadata_fingerprint: z.string().optional(),
  unlimited_quota: z.boolean(),
  expired_time: z.number(), // -1 for never expires
  created_time: z.number(),
  accessed_time: z.number(),
  group: z.string().nullish().default(''),
  access_profile_id: z.string().nullish().default('standard'),
  auto_groups: z.array(z.string()).nullish().default(null),
  cross_group_retry: z
    .preprocess((v) => {
      if (v === 1) return true
      if (v === 0) return false
      return v
    }, z.boolean())
    .optional()
    .default(false),
  access_profile: z
    .object({
      id: z.string(),
      kind: z.string().optional(),
      label: z.string().optional(),
      description: z.string().optional(),
      route_groups: z.array(z.string()).optional(),
      model_allowlist: z.array(z.string()).optional(),
      fallback_profiles: z.array(z.string()).optional(),
      enabled: z.boolean().optional(),
    })
    .nullish(),
  model_limits_enabled: z.boolean(),
  model_limits: z.string().nullish().default(''),
  allow_ips: z.string().nullish().default(''),
})

export type ApiKey = z.infer<typeof apiKeySchema>

export const apiKeyCreationIdentitySchema = z.object({
  id: z.number().int().positive().max(2147483647),
})
export type ApiKeyCreationIdentity = z.infer<typeof apiKeyCreationIdentitySchema>

// ============================================================================
// API Request/Response Types
// ============================================================================

export interface ApiResponse<T = unknown> {
  success: boolean
  message?: string
  data?: T
}

export interface AccessProfileMetadata {
  id: string
  kind?: string
  label?: string
  description?: string
  route_groups?: string[]
  model_allowlist?: string[]
  fallback_profiles?: string[]
  enabled?: boolean
}

export interface GetApiKeysParams {
  p?: number
  size?: number
}

export interface GetApiKeysResponse {
  success: boolean
  message?: string
  data?: {
    items: ApiKey[]
    total: number
    page: number
    page_size: number
  }
}

export interface SearchApiKeysParams {
  keyword?: string
  token?: string
  exactName?: boolean
  p?: number
  size?: number
}

export interface ApiKeyFormData {
  name: string
  remain_quota: number
  expired_time: number
  unlimited_quota: boolean
  model_limits_enabled: boolean
  model_limits: string
  allow_ips: string
  group: string
  access_profile_id: string
  auto_groups: string[]
  cross_group_retry: boolean
}

type ApiKeyMetadataUpdateData = Omit<
  ApiKeyFormData,
  'remain_quota' | 'model_limits_enabled' | 'model_limits'
> & {
  id: number
  remain_quota?: never
  model_limits_enabled?: never
  model_limits?: never
  request_id?: never
  quota_version?: never
  metadata_fingerprint?: never
}

type ApiKeyQuotaUpdateData = ApiKeyFormData & {
  id: number
  request_id: string
  quota_version: string
  metadata_fingerprint: string
}

export type ApiKeyUpdateData = ApiKeyMetadataUpdateData | ApiKeyQuotaUpdateData

export interface TokenAutoGroupsConfig {
  groups: string[]
  max_count: number
}

// ============================================================================
// Dialog Types
// ============================================================================

export type ApiKeysDialogType =
  | 'create'
  | 'update'
  | 'delete'
  | 'batch-delete'
  | 'cc-switch'
  | 'budget'
  | 'subscription-share'
  | 'access-policy'
  | 'model-scope'
  | 'model-scope-from-update'
