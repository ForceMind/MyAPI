#!/usr/bin/env node

// Initializes only a fresh, explicitly selected loopback SQLite test instance.
// No credentials, cookies or API response bodies are returned in the report.
import { randomBytes } from 'node:crypto'
import { execFileSync } from 'node:child_process'
import { readFileSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { runRuntimeProbe } from './auth-probe.mjs'
import { verifySQLiteRestore, withRestoredSQLite } from './sqlite-restore-smoke.mjs'

export function validateSmokeTarget(baseUrl, edition, sha) {
  let target
  try { target = new URL(baseUrl) } catch { throw new Error('INVALID_ISOLATED_SMOKE_TARGET') }
  if (target.protocol !== 'http:' || target.hostname !== '127.0.0.1' || !target.port || Number(target.port) <= 0 ||
      target.username || target.password || target.pathname !== '/' || target.search || target.hash ||
      !['full', 'lan'].includes(edition) || !/^[a-f0-9]{40}$/.test(sha || '')) {
    throw new Error('INVALID_ISOLATED_SMOKE_TARGET')
  }
  return target.origin
}

export function personalSmokeWebRateLimit({ baseUrl, edition, sha, isolated, personal } = {}) {
  if (isolated !== true || personal !== true || edition !== 'full') throw new Error('INVALID_ISOLATED_SMOKE_TARGET')
  validateSmokeTarget(baseUrl, edition, sha)
  // This cold-cache fixture makes 7 document loads: setup, two sign-ins,
  // the config and persistence reloads, Users, and System Info. Its required
  // Playwright origin guard disables HTTP caching. The 0973fbf Full bundle
  // contains 159 non-HTML resources (including unused font formats and routes).
  // Budgeting the entire catalog + HTML per document is a conservative bound,
  // not a measurement of what each page loads. Production stays at 120/180s;
  // this does not change API, authentication, search, or relay limits.
  return 7 * 160
}

const fixture = Object.freeze({
  userName: 'smokeuser',
  userDisplayName: 'Smoke User',
  userPasswordBytes: 9,
  tokenName: 'smoke-restricted-key',
  channelName: 'smoke-openai-channel',
  model: 'smoke-model',
  walletQuota: 1_000_000,
  usageQuota: 15,
})

function validateFixtureUpstreamTarget(value) {
  let target
  try { target = new URL(value) } catch { throw new Error('INVALID_SMOKE_UPSTREAM_TARGET') }
  if (target.protocol !== 'http:' || target.hostname !== '127.0.0.1' || target.port !== '19090' ||
      target.username || target.password || target.pathname !== '/' || target.search || target.hash) {
    throw new Error('INVALID_SMOKE_UPSTREAM_TARGET')
  }
  return target.origin
}

function fixtureSuccess(response) {
  return response.status >= 200 && response.status < 300 && response.body?.success === true
}

function fixturePageItems(response) {
  return Array.isArray(response.body?.data?.items) ? response.body.data.items : []
}

export function hasAppliedSettlementProof(settlement) {
  if (settlement?.state !== 'applied' || !Number.isInteger(settlement.fact_id) || settlement.fact_id <= 0) return false
  if (!Object.hasOwn(settlement, 'intent_id')) return true
  return Number.isInteger(settlement.intent_id) && settlement.intent_id > 0
}

// Both relay paths write their response before final settlement/statistics.
// Only a valid empty page can be retried; no relay request is retried here.
async function waitForConsumeLog(success, code, requestId, headers) {
  let result
  for (let attempt = 0; attempt < 50; attempt += 1) {
    result = await success(code, `/api/log/self?type=2&request_id=${encodeURIComponent(requestId)}&p=1&page_size=100`, { headers })
    const data = result.body.data
    if (!Array.isArray(data?.items)) throw new Error(code)
    if (data.total !== 0 || data.items.length !== 0) return result
    if (attempt < 49) await new Promise((resolve) => setTimeout(resolve, 100))
  }
  throw new Error(code)
}

function findFixtureItem(items, predicate) {
  const matches = items.filter(predicate)
  return matches.length === 1 ? matches[0] : null
}

/**
 * Exercise the smallest real billed relay path against an isolated fake
 * OpenAI upstream. Credentials and response bodies remain in process memory.
 */
export async function probeRelayFixture({
  baseUrl,
  edition,
  sha,
  username,
  password,
  isolated = false,
  fetchImpl = globalThis.fetch,
  upstreamBaseUrl,
  fullContentExpected = false,
  verifyBeforeRelay,
  verifyPersistence,
} = {}) {
  if (!isolated) throw new Error('ISOLATED_SMOKE_OPT_IN_REQUIRED')
  const origin = validateSmokeTarget(baseUrl, edition, sha)
  const upstreamOrigin = validateFixtureUpstreamTarget(upstreamBaseUrl)
  const controlUrl = upstreamOrigin + '/__smoke__/control'
  if (typeof fetchImpl !== 'function' || !username || !password) throw new Error('SMOKE_FIXTURE_AUTH_UNAVAILABLE')

  const localFetch = (pathname, options = {}) => fetchImpl(origin + pathname, {
    ...options,
    redirect: 'error',
    signal: AbortSignal.timeout(10_000),
  })
  const json = async (pathname, options = {}) => {
    const response = await localFetch(pathname, options)
    const body = await response.json().catch(() => null)
    return { status: response.status, body, headers: response.headers }
  }
  const expectSuccess = async (code, pathname, options = {}) => {
    const response = await json(pathname, options)
    if (!fixtureSuccess(response)) throw new Error(code)
    return response
  }
  const readControl = async () => {
    const response = await fetchImpl(controlUrl, { redirect: 'error', signal: AbortSignal.timeout(10_000) })
    return { status: response.status, body: await response.json().catch(() => null) }
  }
  const beforeControl = await readControl()
  if (beforeControl.status !== 200 || beforeControl.body?.count !== 0 || beforeControl.body?.path_ok !== false ||
      beforeControl.body?.model_ok !== false || beforeControl.body?.max_tokens_ok !== false || beforeControl.body?.stream_ok !== false ||
      beforeControl.body?.bearer_ok !== false || beforeControl.body?.request_ok !== false) {
    throw new Error('SMOKE_FIXTURE_UPSTREAM_NOT_FRESH')
  }
  const rootLogin = await expectSuccess('SMOKE_FIXTURE_ROOT_LOGIN_FAILED', '/api/user/login', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ username, password }),
  })
  const rootToken = rootLogin.body.data?.access_token
  if (typeof rootToken !== 'string' || rootToken.length === 0) throw new Error('SMOKE_FIXTURE_ROOT_LOGIN_FAILED')
  const rootHeaders = { Authorization: `Bearer ${rootToken}`, 'Content-Type': 'application/json' }

  const status = await expectSuccess('SMOKE_FIXTURE_BATCH_MODE_UNSAFE', '/api/status')
  if (status.body.data?.enable_batch_update !== false) throw new Error('SMOKE_FIXTURE_BATCH_MODE_UNSAFE')

  for (const [key, value] of [
    ['ModelRatio', JSON.stringify({ [fixture.model]: 1 })],
    ['CompletionRatio', JSON.stringify({ [fixture.model]: 1 })],
    ['GroupRatio', JSON.stringify({ default: 1 })],
    ['GroupGroupRatio', '{}'],
    ['LogConsumeEnabled', 'true'],
  ]) {
    await expectSuccess('SMOKE_FIXTURE_RATIO_CONFIG_FAILED', '/api/option/', {
      method: 'PUT', headers: rootHeaders, body: JSON.stringify({ key, value }),
    })
  }

  const fixtureUserPassword = randomBytes(fixture.userPasswordBytes).toString('hex')
  await expectSuccess('SMOKE_FIXTURE_USER_CREATE_FAILED', '/api/user/', {
    method: 'POST', headers: rootHeaders, body: JSON.stringify({
      username: fixture.userName,
      password: fixtureUserPassword,
      display_name: fixture.userDisplayName,
      role: 1,
    }),
  })

  const userSearch = await expectSuccess('SMOKE_FIXTURE_USER_LOOKUP_FAILED', `/api/user/search?keyword=${fixture.userName}&p=1&page_size=10`, { headers: rootHeaders })
  const user = findFixtureItem(fixturePageItems(userSearch), (item) => item?.username === fixture.userName && item?.role === 1)
  if (!Number.isInteger(user?.id) || user.id <= 0) throw new Error('SMOKE_FIXTURE_USER_LOOKUP_FAILED')
  await expectSuccess('SMOKE_FIXTURE_WALLET_OVERRIDE_FAILED', '/api/user/manage', {
    method: 'POST', headers: rootHeaders,
    body: JSON.stringify({ id: user.id, action: 'add_quota', mode: 'override', value: fixture.walletQuota, request_id: `smoke-wallet-${sha}-${user.id}` }),
  })
  const userLogin = await expectSuccess('SMOKE_FIXTURE_USER_LOGIN_FAILED', '/api/user/login', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: fixture.userName, password: fixtureUserPassword }),
  })
  const userToken = userLogin.body.data?.access_token
  if (typeof userToken !== 'string' || userToken.length === 0) throw new Error('SMOKE_FIXTURE_USER_LOGIN_FAILED')
  const userHeaders = { Authorization: `Bearer ${userToken}`, 'Content-Type': 'application/json' }

  await expectSuccess('SMOKE_FIXTURE_KEY_CREATE_FAILED', '/api/token/', {
    method: 'POST', headers: userHeaders, body: JSON.stringify({
      name: fixture.tokenName,
      remain_quota: fixture.walletQuota,
      unlimited_quota: false,
      model_limits_enabled: true,
      model_limits: fixture.model,
      group: 'default',
      expired_time: -1,
    }),
  })
  const tokenList = await expectSuccess('SMOKE_FIXTURE_KEY_LOOKUP_FAILED', `/api/token/search?keyword=${fixture.tokenName}&p=1&page_size=10`, { headers: userHeaders })
  const apiKey = findFixtureItem(fixturePageItems(tokenList), (item) => item?.name === fixture.tokenName)
  if (!Number.isInteger(apiKey?.id) || apiKey.id <= 0) throw new Error('SMOKE_FIXTURE_KEY_LOOKUP_FAILED')
  const keyResult = await expectSuccess('SMOKE_FIXTURE_KEY_RETRIEVE_FAILED', `/api/token/${apiKey.id}/key`, {
    method: 'POST', headers: userHeaders,
  })
  const apiKeyValue = keyResult.body.data?.key
  if (typeof apiKeyValue !== 'string' || apiKeyValue.length === 0) throw new Error('SMOKE_FIXTURE_KEY_RETRIEVE_FAILED')

  await expectSuccess('SMOKE_FIXTURE_CHANNEL_CREATE_FAILED', '/api/channel/', {
    method: 'POST', headers: rootHeaders, body: JSON.stringify({
      mode: 'single',
      channel: {
        type: 1,
        key: 'synthetic-upstream-key',
        status: 1,
        name: fixture.channelName,
        models: fixture.model,
        group: 'default',
        base_url: upstreamOrigin,
      },
    }),
  })
  const channelList = await expectSuccess('SMOKE_FIXTURE_CHANNEL_LOOKUP_FAILED', `/api/channel/search?keyword=${fixture.channelName}&p=1&page_size=10`, { headers: rootHeaders })
  const channel = findFixtureItem(channelList.body.data?.items || [], (item) => item?.name === fixture.channelName && item?.type === 1)
  if (!Number.isInteger(channel?.id) || channel.id <= 0) throw new Error('SMOKE_FIXTURE_CHANNEL_LOOKUP_FAILED')

  // This optional CI continuation snapshots the fully configured fixture
  // before the first billable request creates settlement history.
  if (verifyBeforeRelay) await verifyBeforeRelay({
    username, password, userName: fixture.userName, userPassword: fixtureUserPassword,
  })

  const relay = await json('/v1/chat/completions', {
    method: 'POST', headers: { Authorization: `Bearer ${apiKeyValue}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ model: fixture.model, messages: [{ role: 'user', content: 'synthetic smoke request' }], api_key: 'synthetic-request-log-value', max_tokens: 8, stream: false }),
  })
  if (relay.status !== 200 || relay.body?.usage?.prompt_tokens !== 10 || relay.body?.usage?.completion_tokens !== 5 || relay.body?.usage?.total_tokens !== 15) {
    throw new Error('SMOKE_FIXTURE_RELAY_FAILED')
  }
  const requestId = relay.headers.get('x-myapi-request-id') || relay.headers.get('x-oneapi-request-id')
  if (typeof requestId !== 'string' || requestId.length === 0) throw new Error('SMOKE_FIXTURE_REQUEST_ID_MISSING')

  const logs = await waitForConsumeLog(expectSuccess, 'SMOKE_FIXTURE_CONSUME_LOG_MISMATCH', requestId, userHeaders)
  const consumeLogs = fixturePageItems(logs)
  const consumeLog = consumeLogs.length === 1 ? consumeLogs[0] : null
  let other
  try { other = JSON.parse(consumeLog?.other || '{}') } catch { throw new Error('SMOKE_FIXTURE_CONSUME_LOG_MISMATCH') }
  if (logs.body.data?.total !== 1 || !consumeLog || consumeLog.user_id !== user.id || consumeLog.token_id !== apiKey.id ||
      consumeLog.channel !== channel.id || consumeLog.request_id !== requestId || consumeLog.quota !== fixture.usageQuota ||
      consumeLog.prompt_tokens !== 10 || consumeLog.completion_tokens !== 5 || Object.hasOwn(other, 'admin_info')) {
    throw new Error('SMOKE_FIXTURE_CONSUME_LOG_MISMATCH')
  }
  const rootLogs = await expectSuccess('SMOKE_FIXTURE_SETTLEMENT_PROOF_MISMATCH', `/api/log/?type=2&request_id=${encodeURIComponent(requestId)}&p=1&page_size=100`, { headers: rootHeaders })
  const rootLog = fixturePageItems(rootLogs)[0]
  let rootOther
  try { rootOther = JSON.parse(rootLog?.other || '{}') } catch { throw new Error('SMOKE_FIXTURE_SETTLEMENT_PROOF_MISMATCH') }
  const settlement = rootOther?.admin_info?.billing_settlement
  if (rootLogs.body.data?.total !== 1 || fixturePageItems(rootLogs).length !== 1 || rootLog?.request_id !== requestId ||
      !hasAppliedSettlementProof(settlement)) {
    throw new Error('SMOKE_FIXTURE_SETTLEMENT_PROOF_MISMATCH')
  }

  const userState = await expectSuccess('SMOKE_FIXTURE_USAGE_MISMATCH', `/api/user/${user.id}`, { headers: rootHeaders })
  const tokenState = await expectSuccess('SMOKE_FIXTURE_USAGE_MISMATCH', `/api/token/${apiKey.id}`, { headers: userHeaders })
  const channelState = await expectSuccess('SMOKE_FIXTURE_USAGE_MISMATCH', `/api/channel/${channel.id}`, { headers: rootHeaders })
  const usedChannel = channelState.body.data
  if (userState.body.data?.quota !== fixture.walletQuota - fixture.usageQuota ||
      userState.body.data?.used_quota !== fixture.usageQuota || userState.body.data?.request_count !== 1 ||
      tokenState.body.data?.remain_quota !== fixture.walletQuota - fixture.usageQuota ||
      tokenState.body.data?.used_quota !== fixture.usageQuota || usedChannel?.used_quota !== fixture.usageQuota) {
    throw new Error('SMOKE_FIXTURE_USAGE_MISMATCH')
  }

  const fullContent = await json(`/api/full-content-logs/${encodeURIComponent(requestId)}`, { headers: userHeaders })
  if (fullContent.status !== 403) throw new Error('SMOKE_FIXTURE_FULL_CONTENT_ACCESS_MISMATCH')
  let fullContentCheck = { name: 'full-content response-body handling', ok: true, covered: false, reason: 'FULL_CONTENT_LOG_NOT_ENABLED' }
  if (fullContentExpected) {
    const rootFullContent = await expectSuccess('SMOKE_FIXTURE_FULL_CONTENT_REDACTION_MISMATCH',
      `/api/full-content-logs/${encodeURIComponent(requestId)}`, { headers: rootHeaders })
    const detail = rootFullContent.body.data
    const headerValue = (headers, key) => {
      const entry = Object.entries(headers || {}).find(([name]) => name.toLowerCase() === key)
      return entry?.[1]
    }
    const requestAuthorization = headerValue(detail?.request_headers, 'authorization')
    const responseApiKey = headerValue(detail?.response_headers, 'x-api-key')
    if (!Array.isArray(requestAuthorization) || requestAuthorization.some((value) => value !== '[REDACTED]') ||
        !Array.isArray(responseApiKey) || responseApiKey.some((value) => value !== '[REDACTED]') ||
        !String(detail?.request_body || '').includes('[REDACTED]') || String(detail?.request_body || '').includes('synthetic-request-log-value') ||
        !String(detail?.response_body || '').includes('synthetic fixed response') || String(detail?.response_body || '').includes('[REDACTED]')) {
      throw new Error('SMOKE_FIXTURE_FULL_CONTENT_REDACTION_MISMATCH')
    }
    fullContentCheck = { name: 'full-content request/header redaction and fixed response-body contract', ok: true, covered: true }
  }

  const anonymous = await json('/v1/chat/completions', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ model: fixture.model, messages: [], stream: false }),
  })
  if (![401, 403].includes(anonymous.status)) throw new Error('SMOKE_FIXTURE_ANONYMOUS_RELAY_NOT_REJECTED')
  const control = await readControl()
  if (control.status !== 200 || control.body?.count !== 1 || control.body?.path_ok !== true ||
      control.body?.model_ok !== true || control.body?.max_tokens_ok !== true || control.body?.stream_ok !== true ||
      control.body?.bearer_ok !== true || control.body?.request_ok !== true) {
    throw new Error('SMOKE_FIXTURE_UPSTREAM_MISMATCH')
  }

  // Optional CI-only continuation keeps synthetic credentials in memory.
  // They must never become part of the serializable report.
  const persistence = verifyPersistence ? await verifyPersistence({ username, password, userName: fixture.userName, userPassword: fixtureUserPassword }) : null
  return { passed: true, checks: [
    { name: 'synthetic ordinary user wallet, key and channel usage', ok: true },
    { name: 'single associated consume log hides admin metadata', ok: true },
    { name: 'ordinary user full-content log access rejected', ok: true, status: fullContent.status },
    fullContentCheck,
    { name: 'anonymous relay rejected without upstream request', ok: true, status: anonymous.status },
    { name: 'synthetic upstream request contract', ok: true },
    ...(persistence ? [persistence] : []),
  ] }
}

// The ordinary wallet fixture above stays intact. This separate request proves
// the R1 zero-wallet admission path against the same isolated application.
export async function probeSelfUseRelayFixture({ baseUrl, edition, sha, username, password, isolated = false, upstreamBaseUrl, fetchImpl = globalThis.fetch } = {}) {
  if (!isolated) throw new Error('ISOLATED_SMOKE_OPT_IN_REQUIRED')
  const origin = validateSmokeTarget(baseUrl, edition, sha)
  const upstream = validateFixtureUpstreamTarget(upstreamBaseUrl)
  if (!username || !password) throw new Error('SMOKE_FIXTURE_AUTH_UNAVAILABLE')
  const json = async (pathname, options = {}) => {
    const response = await fetchImpl(origin + pathname, { ...options, redirect: 'error', signal: AbortSignal.timeout(10_000) })
    return { status: response.status, body: await response.json().catch(() => null), headers: response.headers }
  }
  const success = async (code, pathname, options) => {
    const result = await json(pathname, options)
    if (!fixtureSuccess(result)) throw new Error(code)
    return result
  }
  const control = async () => {
    const response = await fetchImpl(upstream + '/__smoke__/control', { redirect: 'error', signal: AbortSignal.timeout(10_000) })
    if (response.status !== 200) throw new Error('SMOKE_SELF_USE_UPSTREAM_MISMATCH')
    return response.json()
  }
  if ((await control()).count !== 1) throw new Error('SMOKE_SELF_USE_UPSTREAM_MISMATCH')
  const login = await success('SMOKE_FIXTURE_ROOT_LOGIN_FAILED', '/api/user/login', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ username, password }),
  })
  const accessToken = login.body.data?.access_token
  if (typeof accessToken !== 'string' || !accessToken) throw new Error('SMOKE_FIXTURE_ROOT_LOGIN_FAILED')
  const headers = { Authorization: `Bearer ${accessToken}`, 'Content-Type': 'application/json' }
  const status = await success('SMOKE_SELF_USE_POLICY_MISMATCH', '/api/status')
  const before = await success('SMOKE_SELF_USE_POLICY_MISMATCH', '/api/user/self', { headers })
  const user = before.body.data
  if (status.body.data?.user_funding_mode !== 'disabled' || !Number.isInteger(user?.id) || user.id <= 0 ||
      user.role !== 100 || user.quota !== 0 || user.self_use_no_balance !== true || user.used_quota !== 0 || user.request_count !== 0) {
    throw new Error('SMOKE_SELF_USE_POLICY_MISMATCH')
  }
  const keyName = 'smoke-self-use-key'
  const keyLimit = 1000 // Above the existing 500-token pre-consume floor.
  await success('SMOKE_FIXTURE_KEY_CREATE_FAILED', '/api/token/', { method: 'POST', headers,
    body: JSON.stringify({ name: keyName, remain_quota: keyLimit, unlimited_quota: false, model_limits_enabled: true,
      model_limits: fixture.model, group: 'default', expired_time: -1 }),
  })
  const listed = await success('SMOKE_FIXTURE_KEY_LOOKUP_FAILED', `/api/token/search?keyword=${keyName}&p=1&page_size=10`, { headers })
  const key = findFixtureItem(fixturePageItems(listed), (item) => item.name === keyName)
  if (!Number.isInteger(key?.id) || key.id <= 0) throw new Error('SMOKE_FIXTURE_KEY_LOOKUP_FAILED')
  const keyResult = await success('SMOKE_FIXTURE_KEY_RETRIEVE_FAILED', `/api/token/${key.id}/key`, { method: 'POST', headers })
  const secret = keyResult.body.data?.key
  if (typeof secret !== 'string' || !secret) throw new Error('SMOKE_FIXTURE_KEY_RETRIEVE_FAILED')
  const relay = await json('/v1/chat/completions', { method: 'POST', headers: { Authorization: `Bearer ${secret}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ model: fixture.model, messages: [{ role: 'user', content: 'synthetic zero-wallet request' }], max_tokens: 8, stream: false }),
  })
  if (relay.status !== 200 || relay.body?.usage?.prompt_tokens !== 10 || relay.body?.usage?.completion_tokens !== 5 || relay.body?.usage?.total_tokens !== 15) throw new Error('SMOKE_SELF_USE_RELAY_FAILED')
  const requestId = relay.headers.get('x-myapi-request-id') || relay.headers.get('x-oneapi-request-id')
  if (typeof requestId !== 'string' || !requestId) throw new Error('SMOKE_FIXTURE_REQUEST_ID_MISSING')
  const logs = await waitForConsumeLog(success, 'SMOKE_SELF_USE_LOG_MISMATCH', requestId, headers)
  const rows = fixturePageItems(logs)
  let other
  try { other = JSON.parse(rows[0]?.other || '{}') } catch { throw new Error('SMOKE_SELF_USE_LOG_MISMATCH') }
  if (logs.body.data?.total !== 1 || rows.length !== 1 || rows[0].request_id !== requestId || rows[0].user_id !== user.id ||
      rows[0].token_id !== key.id || rows[0].quota !== fixture.usageQuota || other.billing_source !== 'self_use') throw new Error('SMOKE_SELF_USE_LOG_MISMATCH')
  const after = await success('SMOKE_SELF_USE_USAGE_MISMATCH', '/api/user/self', { headers })
  const token = await success('SMOKE_SELF_USE_USAGE_MISMATCH', `/api/token/${key.id}`, { headers })
  if (after.body.data?.quota !== 0 || after.body.data?.self_use_no_balance !== true) throw new Error('SMOKE_SELF_USE_WALLET_MISMATCH')
  if (after.body.data?.used_quota !== fixture.usageQuota || after.body.data?.request_count !== 1) throw new Error('SMOKE_SELF_USE_COUNTER_MISMATCH')
  if (token.body.data?.remain_quota !== keyLimit - fixture.usageQuota || token.body.data?.used_quota !== fixture.usageQuota) throw new Error('SMOKE_SELF_USE_KEY_MISMATCH')
  const observed = await control()
  if (observed.count !== 2 || observed.request_ok !== true) throw new Error('SMOKE_SELF_USE_UPSTREAM_MISMATCH')
  return { passed: true, checks: [
    { name: 'fresh Root uses explicit zero-wallet policy with commercial funding disabled', ok: true },
    { name: 'zero-wallet relay keeps user balance zero and debits finite Key allowance once', ok: true },
    { name: 'one self-use consume log and one additional synthetic upstream request', ok: true },
  ] }
}

// Runs only before any relay in an owned fresh SQLite fixture. Use the public
// transition/drain contract, never a DB update or an accounting-gate override.
export async function preparePersonalWriterFixture({ baseUrl, edition, sha, username, password,
  writer, isolated = false, fetchImpl = globalThis.fetch } = {}) {
  if (!isolated || !['legacy', 'authoritative'].includes(writer) || !username || !password) throw new Error('SMOKE_PERSONAL_WRITER_SCOPE')
  const origin = validateSmokeTarget(baseUrl, edition, sha)
  const request = async (pathname, options = {}) => {
    const response = await fetchImpl(origin + pathname, { ...options, redirect: 'error', signal: AbortSignal.timeout(10_000) })
    const body = await response.json().catch(() => null)
    if (response.status < 200 || response.status >= 300 || body?.success !== true) throw new Error('SMOKE_PERSONAL_WRITER_API')
    return body.data
  }
  const login = await request('/api/user/login', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ username, password }) })
  if (typeof login?.access_token !== 'string' || !login.access_token) throw new Error('SMOKE_PERSONAL_WRITER_API')
  const headers = { Authorization: `Bearer ${login.access_token}`, 'Content-Type': 'application/json' }
  const user = await request('/api/user/self', { headers })
  if (user?.role !== 100 || user.quota !== 0 || user.used_quota !== 0 || user.request_count !== 0) throw new Error('SMOKE_PERSONAL_WRITER_NOT_FRESH')
  const readState = async () => {
    const status = await request('/api/quota-writer/status', { headers })
    if (status?.inflight_sessions !== 0 || !Number.isSafeInteger(status?.state?.epoch) || status.state.epoch <= 0) throw new Error('SMOKE_PERSONAL_WRITER_STATE')
    return status.state
  }
  let state = await readState()
  if (state.mode !== 'legacy') throw new Error('SMOKE_PERSONAL_WRITER_NOT_FRESH')
  if (writer === 'authoritative') {
    for (const target of ['bridge', 'authoritative']) {
      const drain = await request('/api/quota-writer/drain?budget=10', { method: 'POST', headers })
      if (drain?.complete !== true) throw new Error('SMOKE_PERSONAL_WRITER_DRAIN')
      const plan = await request(`/api/quota-writer/plan?target=${target}`, { headers })
      const audit = plan?.audit
      const allowedMissing = target === 'bridge' ? ['cluster_drain_ack', 'redis_epoch'] : ['cluster_drain_ack']
      const allowedValidation = target === 'bridge' ? ['cluster_drain_ack'] : ['durable_write_audit_failed']
      if (plan?.current?.mode !== state.mode || plan.current.epoch !== state.epoch || plan.target_mode !== target || plan.proposed_epoch !== state.epoch + 1 ||
          !Array.isArray(plan.validation) || plan.validation.some(value => !allowedValidation.includes(value)) ||
          !audit || !Array.isArray(audit.missing_or_failed_checks || []) || (audit.missing_or_failed_checks || []).some(value => !allowedMissing.includes(value)) ||
          audit.inflight_zero !== true || audit.batch_queue_empty !== true || audit.balance_drain_inflight_zero !== true ||
          audit.maintenance_backfill_done !== true || audit.all_writers_migrated !== true || audit.projection_pending !== 0 ||
          (target === 'authoritative' && audit.redis_epoch_consistent !== true)) throw new Error('SMOKE_PERSONAL_WRITER_AUDIT')
      // The real apply endpoint records this acknowledgement before its own
      // audit. It describes only this single owned fresh test process.
      const result = await request('/api/quota-writer/apply', { method: 'POST', headers,
        body: JSON.stringify({ target_mode: target, expected_epoch: state.epoch, ack_note: 'isolated fresh single-instance fixture; no relay admitted' }) })
      if (result?.status !== 'succeeded' || result.to_mode !== target || result.from_epoch !== state.epoch || result.to_epoch !== state.epoch + 1) throw new Error('SMOKE_PERSONAL_WRITER_APPLY')
      const next = await readState()
      if (next.mode !== target || next.epoch !== result.to_epoch) throw new Error('SMOKE_PERSONAL_WRITER_STATE')
      state = next
    }
  }
  return { name: 'isolated fresh application writer selected through audited APIs', ok: true, writer: state.mode, epoch: state.epoch }
}

export async function probeFreshSQLite({
  baseUrl, edition, sha, isolated = false, relayFixture = false, fullContentExpected = false,
  upstreamBaseUrl, fetchImpl = globalThis.fetch, restoreFixture, setupFixture, personalFixture, writer = 'legacy',
}) {
  if (!isolated) throw new Error('ISOLATED_SMOKE_OPT_IN_REQUIRED')
  const origin = validateSmokeTarget(baseUrl, edition, sha)
  if (!['legacy', 'authoritative'].includes(writer) ||
      (setupFixture !== undefined && typeof setupFixture !== 'function') ||
      (personalFixture !== undefined && (typeof personalFixture !== 'function' || typeof setupFixture !== 'function' || !relayFixture)) ||
      (writer !== 'legacy' && typeof personalFixture !== 'function')) throw new Error('SMOKE_PERSONAL_WRITER_SCOPE')
  // Fail before setup writes when the billed relay fixture has no literal
  // loopback upstream. The downstream probe validates it again defensively.
  if (relayFixture) validateFixtureUpstreamTarget(upstreamBaseUrl)
  const localFetch = (url, options = {}) => {
    if (new URL(url).origin !== origin) throw new Error('SMOKE_ORIGIN_MISMATCH')
    return fetchImpl(url, { ...options, redirect: 'error' })
  }
  const json = async (pathname, options = {}) => {
    const response = await localFetch(origin + pathname, { ...options, signal: AbortSignal.timeout(10_000) })
    const body = await response.json().catch(() => null)
    return { status: response.status, body }
  }
  const setup = await json('/api/setup')
  if (setup.status !== 200 || setup.body?.success !== true || setup.body?.data?.status !== false ||
      setup.body?.data?.root_init !== false || setup.body?.data?.database_type !== 'sqlite') {
    throw new Error('SMOKE_REQUIRES_FRESH_SQLITE')
  }

  const username = 'smokeadmin'
  const password = randomBytes(24).toString('hex')
  let setupCheck
  if (setupFixture) {
    setupCheck = await setupFixture({ baseUrl: origin, edition, sha, username, password, isolated, writer })
    const completed = await json('/api/setup')
    if (setupCheck?.ok !== true || completed.status !== 200 || completed.body?.success !== true || completed.body.data?.status !== true) throw new Error('SMOKE_SETUP_FAILED')
  } else {
    const created = await json('/api/setup', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username, password, confirmPassword: password,
        SelfUseModeEnabled: edition === 'lan', DemoSiteEnabled: false }),
    })
    if (created.status !== 200 || created.body?.success !== true) throw new Error('SMOKE_SETUP_FAILED')
  }
  const anonymous = await localFetch(origin + '/api/user/self', { signal: AbortSignal.timeout(10_000) })
  await anonymous.arrayBuffer()
  if (![401, 403].includes(anonymous.status)) throw new Error('SMOKE_ANONYMOUS_ACCESS_NOT_REJECTED')
  const status = await json('/api/status')
  if (status.status !== 200 || status.body?.success !== true || status.body?.data?.setup !== true ||
      status.body?.data?.self_use_mode_enabled !== (edition === 'lan')) {
    throw new Error('SMOKE_RUNTIME_MODE_MISMATCH')
  }
  const writerCheck = personalFixture
    ? await preparePersonalWriterFixture({ baseUrl: origin, edition, sha, username, password, writer, isolated, fetchImpl })
    : null
  const probe = await runRuntimeProbe({ baseUrl: origin, username, password, fetchImpl: localFetch })
  if (!probe.passed) {
    return { command: 'docker:smoke', sha, edition, database: 'fresh-sqlite', passed: false, checks: [
      { name: 'fresh SQLite initialization', ok: true },
      { name: 'anonymous self rejected', ok: true, status: anonymous.status },
      { name: 'runtime self-use mode', ok: true },
      ...probe.checks,
    ] }
  }
  const relay = relayFixture
    ? await probeRelayFixture({ baseUrl: origin, edition, sha, username, password, isolated, fetchImpl, fullContentExpected, upstreamBaseUrl })
    : null
  const selfUse = relayFixture
    ? await probeSelfUseRelayFixture({ baseUrl: origin, edition, sha, username, password, isolated, fetchImpl, upstreamBaseUrl })
    : null
  const restoreCheck = relayFixture && restoreFixture
    ? await restoreFixture({ baseUrl: origin, edition, sha, username, password, fetchImpl })
    : null
  const personal = personalFixture
    ? await personalFixture({ baseUrl: origin, edition, sha, username, password, writer, isolated, upstreamBaseUrl, fetchImpl })
    : null
  if (personalFixture && personal?.passed !== true) throw new Error('SMOKE_PERSONAL_STATE_MISMATCH')
  return { command: 'docker:smoke', sha, edition, database: 'fresh-sqlite',
    ...(personal ? { personal } : {}),
    passed: probe.passed && (relay?.passed ?? true) && (selfUse?.passed ?? true) && (personal?.passed ?? true), checks: [
      { name: 'fresh SQLite initialization', ok: true },
      { name: 'anonymous self rejected', ok: true, status: anonymous.status },
      { name: 'runtime self-use mode', ok: true },
      ...probe.checks,
      ...(relay?.checks || []),
      ...(selfUse?.checks || []),
      ...(restoreCheck ? [restoreCheck] : []),
      ...(setupCheck ? [setupCheck] : []),
      ...(writerCheck ? [writerCheck] : []),
      ...(personal?.checks || []),
    ] }
}

const frontendStages = new Set(['frontend-evidence', 'frontend-launch', 'frontend-document', 'frontend-form', 'frontend-build', 'frontend-close'])
const frontendErrorCodes = new Set(['SMOKE_BROWSER_MODULE_REQUIRED', 'SMOKE_FRONTEND_BROWSER_FAILED',
  'SMOKE_FRONTEND_BROWSER_CLOSE_FAILED', 'SMOKE_FRONTEND_HTTP_FAILED', 'SMOKE_FRONTEND_FORM_TIMEOUT',
  'SMOKE_FRONTEND_FORM_UNAVAILABLE', 'SMOKE_FRONTEND_BUILD_MISMATCH', 'SMOKE_FRONTEND_RUNTIME_ERROR'])
const frontendDiagnosticCategories = new Set(['document', 'asset', 'auth', 'bootstrap', 'other'])

function frontendRequestCategory(request, origin) {
  const url = new URL(request.url())
  if (url.origin !== origin) return undefined
  if (url.pathname === '/sign-in' || request.resourceType?.() === 'document') return 'document'
  if (['/api/user/login', '/api/user/auth/refresh', '/api/user/auth/logout', '/api/user/self'].includes(url.pathname)) return 'auth'
  if (['/api/status', '/api/setup'].includes(url.pathname)) return 'bootstrap'
  if (['script', 'stylesheet', 'font', 'image'].includes(request.resourceType?.())) return 'asset'
  return 'other'
}

function frontendDiagnosticCollector(origin) {
  const values = new Map()
  return {
    record(request, httpStatus) {
      try {
        const category = frontendRequestCategory(request, origin)
        if (!category || !(httpStatus === 0 || Number.isInteger(httpStatus) && httpStatus >= 400 && httpStatus <= 599)) return
        const key = `${category}:${httpStatus}`
        if (!values.has(key) && values.size >= 8) return
        const previous = values.get(key) || { category, httpStatus, count: 0 }
        previous.count = Math.min(previous.count + 1, 16)
        values.set(key, previous)
      } catch {} // Diagnostics never replace the frontend contract result.
    },
    snapshot() { return [...values.values()].map(value => ({ ...value })) },
  }
}

function safeFrontendDiagnostics(value) {
  if (!Array.isArray(value)) return undefined
  const safe = value.slice(0, 8).filter(item => item && frontendDiagnosticCategories.has(item.category) &&
    (item.httpStatus === 0 || Number.isInteger(item.httpStatus) && item.httpStatus >= 400 && item.httpStatus <= 599) &&
    Number.isInteger(item.count) && item.count >= 1 && item.count <= 16)
    .map(({ category, httpStatus, count }) => ({ category, httpStatus, count }))
  return safe.length ? safe : undefined
}

export function validatePersonalFrontendEvidence(personal, { sha, version } = {}) {
  const evidence = personal?.frontend
  const valid = personal?.passed === true && personal?.sha === sha && /^[a-f0-9]{40}$/.test(sha || '') &&
    typeof version === 'string' && version.length > 0 && typeof evidence?.revision === 'string' &&
    evidence.revision.length <= 160 && /^[0-9A-Za-z._-]+$/.test(evidence.revision) &&
    evidence.revision.startsWith(`rv.${version}.${sha}.`) &&
    Array.isArray(evidence.roles) && evidence.roles.length === 2 &&
    evidence.roles[0] === 'Root' && evidence.roles[1] === 'owner' &&
    evidence.role_revisions?.Root === evidence.revision && evidence.role_revisions?.owner === evidence.revision &&
    evidence.form_verified === true && evidence.metadata_verified === true && evidence.runtime_errors === 0
  if (!valid) {
    const error = new Error('SMOKE_PERSONAL_FRONTEND_EVIDENCE')
    error.stage = 'frontend-evidence'
    throw error
  }
  return { name: 'real frontend sign-in form and revision', ok: true, revision: evidence.revision,
    roles: [...evidence.roles], form_verified: true, metadata_verified: true, runtime_errors: 0 }
}

export async function probeFrontend(baseUrl, sha, version, modulePath) {
  let stage = 'frontend-launch'
  let browser
  let result
  let failure
  const origin = new URL(baseUrl).origin
  const diagnostics = frontendDiagnosticCollector(origin)
  try {
    if (!modulePath) throw new Error('SMOKE_BROWSER_MODULE_REQUIRED')
    const module = typeof modulePath === 'string' ? await import(modulePath) : modulePath
    if (typeof module?.chromium?.launch !== 'function') throw new Error('SMOKE_FRONTEND_BROWSER_FAILED')
    browser = await module.chromium.launch({ headless: true })
    const page = await browser.newPage({ locale: 'en-US' })
    page.setDefaultTimeout(20_000)
    let errors = 0
    page.on('pageerror', () => { errors += 1 })
    page.on('response', response => {
      try { diagnostics.record(response.request(), response.status()) } catch {}
    })
    page.on('requestfailed', request => diagnostics.record(request, 0))
    await page.route('**/*', (route) => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
    stage = 'frontend-document'
    const response = await page.goto(origin + '/sign-in', { waitUntil: 'domcontentloaded', timeout: 30_000 })
    if (response?.status() !== 200) {
      const error = new Error('SMOKE_FRONTEND_HTTP_FAILED')
      error.httpStatus = response?.status()
      throw error
    }
    // A loading/error boundary can contain text and metadata too. Require the
    // real, editable sign-in form shared by both editions before accepting it.
    stage = 'frontend-form'
    const username = page.locator('form input[name="username"]')
    const password = page.locator('form input[name="password"][type="password"]')
    const submit = page.locator('form button[type="submit"]')
    await username.waitFor({ state: 'visible' })
    await password.waitFor({ state: 'visible' })
    await submit.waitFor({ state: 'visible' })
    if (!await username.isEditable() || !await password.isEditable() || !await submit.isEnabled()) {
      throw new Error('SMOKE_FRONTEND_FORM_UNAVAILABLE')
    }
    stage = 'frontend-build'
    const metadata = await page.evaluate(() => ({
      global: window.__APP_BUILD__?.rev,
      html: document.documentElement.getAttribute('data-build-rev'),
      meta: document.querySelector('meta[name="build-id"]')?.getAttribute('content'),
    }))
    if (errors > 0) throw new Error('SMOKE_FRONTEND_RUNTIME_ERROR')
    if (!metadata.global?.startsWith(`rv.${version}.${sha}.`) || metadata.global !== metadata.html ||
        metadata.global !== metadata.meta) throw new Error('SMOKE_FRONTEND_BUILD_MISMATCH')
    result = { name: 'real frontend sign-in form and revision', ok: true, revision: metadata.global }
  } catch (error) {
    const code = error?.name === 'TimeoutError' && stage === 'frontend-form'
      ? 'SMOKE_FRONTEND_FORM_TIMEOUT'
      : frontendErrorCodes.has(error?.message) ? error.message : 'SMOKE_FRONTEND_BROWSER_FAILED'
    failure = new Error(code)
    failure.stage = stage
    failure.diagnostics = diagnostics.snapshot()
    if (Number.isInteger(error?.httpStatus) && error.httpStatus >= 100 && error.httpStatus <= 599) failure.httpStatus = error.httpStatus
  } finally {
    if (browser) {
      stage = 'frontend-close'
      try { await browser.close() } catch {
        if (!failure) {
          failure = new Error('SMOKE_FRONTEND_BROWSER_CLOSE_FAILED')
          failure.stage = stage
          failure.diagnostics = diagnostics.snapshot()
        }
      }
    }
  }
  if (failure) throw failure
  return result
}

export async function appendFrontendAcceptance(report, { personalEnabled, baseUrl, sha, version, playwrightModule }) {
  if (!report?.passed) return report
  const check = personalEnabled
    ? validatePersonalFrontendEvidence(report.personal, { sha, version })
    : await probeFrontend(baseUrl, sha, version, playwrightModule)
  report.checks.push(check)
  return report
}

export function smokeExecutionMode({ browser = '0', personal = '0', apiOnly = '0', restore = '0', edition } = {}) {
  if (![browser, personal, apiOnly, restore].every(value => value === '0' || value === '1') ||
      personal === '1' && browser !== '1' ||
      apiOnly === '1' && (browser !== '0' || personal !== '0' || restore !== '1' || edition !== 'full')) {
    throw new Error('SMOKE_EXECUTION_MODE_REJECTED')
  }
  return { runBrowser: browser === '1', personalEnabled: personal === '1', apiOnly: apiOnly === '1' }
}

export async function probeStaticFrontend({ baseUrl, edition, sha, fetchImpl = globalThis.fetch }) {
  const origin = validateSmokeTarget(baseUrl, edition, sha)
  const response = await fetchImpl(origin + '/', { redirect: 'error', signal: AbortSignal.timeout(5000) })
  if (response.status !== 200 || !/^text\/html\b/i.test(response.headers.get('content-type') || '')) {
    throw new Error('SMOKE_FRONTEND_STATIC_FAILED')
  }
  const html = await response.text()
  const assets = new Map()
  for (const match of html.matchAll(/<(?:script|link)\b[^>]*\b(?:src|href)=["']([^"']+)["'][^>]*>/gi)) {
    const url = new URL(match[1], origin)
    if (!/\.(js|css)$/.test(url.pathname)) continue
    if (url.origin !== origin || url.username || url.password || url.hash) throw new Error('SMOKE_FRONTEND_STATIC_FAILED')
    assets.set(url.href, url.pathname.endsWith('.css') ? 'css' : 'js')
  }
  if (![...assets.values()].includes('js')) throw new Error('SMOKE_FRONTEND_STATIC_FAILED')
  for (const [url, kind] of assets) {
    const asset = await fetchImpl(url, { redirect: 'error', signal: AbortSignal.timeout(5000) })
    const type = asset.headers.get('content-type') || ''
    if (asset.status !== 200 || !(kind === 'css' ? /^text\/css\b/i.test(type) : /javascript|ecmascript/i.test(type)) ||
        (await asset.arrayBuffer()).byteLength === 0) throw new Error('SMOKE_FRONTEND_STATIC_FAILED')
  }
  return { name: 'embedded HTML and same-origin JS/CSS are served over HTTP (no browser rendering)', ok: true, assets: assets.size }
}

export async function restartOwnedSmokeContainer({ sha, edition, baseUrl, env = process.env,
  runDocker = args => execFileSync('docker', args, { encoding: 'utf8', timeout: 30_000, maxBuffer: 1024 * 1024 }).trim(),
  fetchImpl = globalThis.fetch, wait = delay } = {}) {
  if (env.GITHUB_ACTIONS !== 'true' || env.MYAPI_ISOLATED_SMOKE !== '1' || env.MYAPI_SMOKE_API_ONLY !== '1' ||
      edition !== 'full' || !/^[a-f0-9]{40}$/.test(sha || '') || baseUrl !== 'http://127.0.0.1:18080' ||
      !path.isAbsolute(env.RUNNER_TEMP || '') || !/^sha256:[a-f0-9]{64}$/.test(env.SMOKE_APP_IMAGE_ID || '')) {
    throw new Error('SMOKE_RESTART_SCOPE_REJECTED')
  }
  const source = `myapi-smoke-full-${sha}`
  const data = path.join(env.RUNNER_TEMP, `myapi-smoke-data-full-${sha}`)
  if (env.SMOKE_CONTAINER !== source || env.SMOKE_DATA_DIR !== data ||
      runDocker(['inspect', '--format', '{{index .Config.Labels "io.myapi.smoke.sha"}}', source]) !== sha ||
      runDocker(['inspect', '--format', '{{.Image}}', source]) !== env.SMOKE_APP_IMAGE_ID ||
      runDocker(['inspect', '--format', '{{range .Mounts}}{{if eq .Destination "/data"}}{{.Type}}:{{.Source}}{{end}}{{end}}', source]) !== `bind:${data}`) {
    throw new Error('SMOKE_RESTART_SCOPE_REJECTED')
  }
  runDocker(['restart', source])
  for (let attempt = 0; attempt < 60; attempt += 1) {
    try {
      const response = await fetchImpl(baseUrl + '/api/status', { redirect: 'error', signal: AbortSignal.timeout(2000) })
      const body = await response.json()
      if (response.status === 200 && body?.success === true && body.data?.setup === true) {
        return { name: 'owned container restarts with initialized persistent SQLite before exact-state restore verification', ok: true }
      }
    } catch { /* Readiness reads cannot replay fixture writes. */ }
    await wait(1000)
  }
  throw new Error('SMOKE_RESTART_READINESS_FAILED')
}

async function main() {
  try {
    if (process.env.GITHUB_ACTIONS !== 'true' || process.env.MYAPI_ISOLATED_SMOKE !== '1') {
      throw new Error('ISOLATED_CI_SMOKE_ONLY')
    }
    const baseUrl = process.env.MYAPI_SMOKE_BASE_URL
    const sha = process.env.GITHUB_SHA
    const edition = process.env.MYAPI_SMOKE_EDITION
    const upstreamBaseUrl = process.env.MYAPI_FAKE_UPSTREAM_URL
    const mode = smokeExecutionMode({ browser: process.env.MYAPI_SMOKE_BROWSER || '0',
      personal: process.env.MYAPI_SMOKE_PERSONAL || '0', apiOnly: process.env.MYAPI_SMOKE_API_ONLY || '0',
      restore: process.env.MYAPI_SMOKE_RESTORE || '0', edition })
    const personalEnabled = mode.personalEnabled
    let restartCheck
    const personalOptions = personalEnabled ? {
      playwrightModule: process.env.MYAPI_PLAYWRIGHT_MODULE,
      artifactDir: process.env.MYAPI_PERSONAL_ARTIFACT_DIR,
      advancedModelScope: true,
    } : null
    const personalDriver = personalEnabled ? await import('./personal-browser.mjs') : null
    const report = await probeFreshSQLite({ baseUrl, sha, edition, isolated: true, relayFixture: true,
      writer: personalEnabled ? process.env.MYAPI_SMOKE_WRITER : 'legacy',
      setupFixture: personalDriver ? args => personalDriver.browserSetup({ ...args, ...personalOptions }) : undefined,
      personalFixture: personalDriver ? args => personalDriver.probePersonalBrowserJourney({ ...args, ...personalOptions }) : undefined,
      fullContentExpected: process.env.MYAPI_SMOKE_FULL_CONTENT === '1', upstreamBaseUrl,
      restoreFixture: process.env.MYAPI_SMOKE_RESTORE === '1'
        ? async (args) => {
          if (mode.apiOnly) restartCheck = await restartOwnedSmokeContainer({ sha, edition, baseUrl })
          return verifySQLiteRestore({ ...args, restore: (verify) => withRestoredSQLite({ sha, edition, verify }) })
        }
        : undefined })
    // Preserve the complete personal journey before any independent follow-up
    // check can fail. This artifact remains a stage result, not overall success.
    if (personalEnabled && report.personal) writeFileSync(path.join(personalOptions.artifactDir, 'qualification.json'), JSON.stringify(report.personal, null, 2))
    const version = readFileSync(new URL('../../VERSION', import.meta.url), 'utf8').trim()
    report.version = version
    report.test_deployment = mode.apiOnly
    if (mode.runBrowser) {
      await appendFrontendAcceptance(report, { personalEnabled, baseUrl, sha, version,
        playwrightModule: process.env.MYAPI_PLAYWRIGHT_MODULE })
      report.browser = report.passed ? 'verified' : 'not_run'
    } else {
      report.browser = 'not_run'
      if (report.passed) report.checks.push(await probeStaticFrontend({ baseUrl, sha, edition }))
    }
    if (mode.apiOnly && report.passed) {
      if (!restartCheck?.ok) throw new Error('SMOKE_RESTART_READINESS_FAILED')
      report.checks.push(restartCheck)
    }
    console.log(JSON.stringify(report, null, 2))
    if (!report.passed) process.exitCode = 1
  } catch (error) {
    // Only our fixed error codes may be printed; external exception text may
    // contain URLs, request bodies or credentials.
    const safeCodes = new Set(['INVALID_ISOLATED_SMOKE_TARGET', 'ISOLATED_SMOKE_OPT_IN_REQUIRED',
      'SMOKE_EXECUTION_MODE_REJECTED', 'SMOKE_FRONTEND_STATIC_FAILED',
      'SMOKE_RESTART_SCOPE_REJECTED', 'SMOKE_RESTART_READINESS_FAILED',
      'SMOKE_ORIGIN_MISMATCH', 'SMOKE_REQUIRES_FRESH_SQLITE', 'SMOKE_SETUP_FAILED',
      'SMOKE_ANONYMOUS_ACCESS_NOT_REJECTED', 'SMOKE_RUNTIME_MODE_MISMATCH',
      'INVALID_SMOKE_UPSTREAM_TARGET', 'SMOKE_FIXTURE_AUTH_UNAVAILABLE',
      'SMOKE_FIXTURE_ROOT_LOGIN_FAILED', 'SMOKE_FIXTURE_BATCH_MODE_UNSAFE',
      'SMOKE_FIXTURE_RATIO_CONFIG_FAILED', 'SMOKE_FIXTURE_USER_CREATE_FAILED',
      'SMOKE_FIXTURE_USER_LOOKUP_FAILED', 'SMOKE_FIXTURE_WALLET_OVERRIDE_FAILED',
      'SMOKE_FIXTURE_USER_LOGIN_FAILED', 'SMOKE_FIXTURE_KEY_CREATE_FAILED',
      'SMOKE_FIXTURE_KEY_LOOKUP_FAILED', 'SMOKE_FIXTURE_KEY_RETRIEVE_FAILED',
      'SMOKE_FIXTURE_CHANNEL_CREATE_FAILED', 'SMOKE_FIXTURE_CHANNEL_LOOKUP_FAILED',
      'SMOKE_FIXTURE_RELAY_FAILED', 'SMOKE_FIXTURE_REQUEST_ID_MISSING',
      'SMOKE_FIXTURE_USAGE_MISMATCH', 'SMOKE_FIXTURE_CONSUME_LOG_MISMATCH',
      'SMOKE_FIXTURE_FULL_CONTENT_ACCESS_MISMATCH', 'SMOKE_FIXTURE_ANONYMOUS_RELAY_NOT_REJECTED',
      'SMOKE_FIXTURE_FULL_CONTENT_REDACTION_MISMATCH',
      'SMOKE_FIXTURE_UPSTREAM_NOT_FRESH',
      'SMOKE_FIXTURE_UPSTREAM_MISMATCH',
      'SMOKE_SELF_USE_POLICY_MISMATCH', 'SMOKE_SELF_USE_RELAY_FAILED', 'SMOKE_SELF_USE_USAGE_MISMATCH',
      'SMOKE_SELF_USE_LOG_MISMATCH', 'SMOKE_SELF_USE_UPSTREAM_MISMATCH',
      'SMOKE_SELF_USE_WALLET_MISMATCH', 'SMOKE_SELF_USE_COUNTER_MISMATCH', 'SMOKE_SELF_USE_KEY_MISMATCH',
      'SMOKE_RESTORE_SCOPE_REJECTED', 'SMOKE_RESTORE_DOCKER_FAILED', 'SMOKE_RESTORE_DATABASE_MISSING',
      'SMOKE_RESTORE_COPY_MISMATCH', 'SMOKE_RESTORE_API_FAILED', 'SMOKE_RESTORE_STATE_MISMATCH',
      'SMOKE_RESTORE_SETTLEMENT_PROOF_MISMATCH', 'SMOKE_RESTORE_READINESS_FAILED',
      'SMOKE_BROWSER_MODULE_REQUIRED', 'SMOKE_FRONTEND_BROWSER_FAILED', 'SMOKE_FRONTEND_BROWSER_CLOSE_FAILED',
      'SMOKE_FRONTEND_HTTP_FAILED', 'SMOKE_FRONTEND_FORM_TIMEOUT',
      'SMOKE_FRONTEND_BUILD_MISMATCH', 'SMOKE_FRONTEND_RUNTIME_ERROR',
      'SMOKE_FRONTEND_FORM_UNAVAILABLE', 'ISOLATED_CI_SMOKE_ONLY',
      'SMOKE_PERSONAL_WRITER_SCOPE', 'SMOKE_PERSONAL_WRITER_API', 'SMOKE_PERSONAL_WRITER_NOT_FRESH',
      'SMOKE_PERSONAL_WRITER_STATE', 'SMOKE_PERSONAL_WRITER_DRAIN', 'SMOKE_PERSONAL_WRITER_AUDIT', 'SMOKE_PERSONAL_WRITER_APPLY',
      'SMOKE_PERSONAL_SCOPE_REJECTED', 'SMOKE_PERSONAL_AUTH_UNAVAILABLE', 'SMOKE_PERSONAL_BROWSER_FAILED',
      'SMOKE_PERSONAL_BROWSER_CLOSE_FAILED', 'SMOKE_PERSONAL_TIMEOUT', 'SMOKE_PERSONAL_SETUP_FAILED', 'SMOKE_PERSONAL_HTTP_FAILED', 'SMOKE_PERSONAL_LOGIN_FAILED',
      'SMOKE_PERSONAL_RUNTIME_ERROR', 'SMOKE_PERSONAL_BUILD_MISMATCH', 'SMOKE_PERSONAL_API_FAILED',
      'SMOKE_PERSONAL_STATE_MISMATCH', 'SMOKE_PERSONAL_KEY_MISMATCH', 'SMOKE_PERSONAL_POLICY_MISMATCH',
      'SMOKE_PERSONAL_REQUEST_MISMATCH', 'SMOKE_PERSONAL_RELAY_MISMATCH', 'SMOKE_PERSONAL_LOG_MISMATCH',
      'SMOKE_PERSONAL_USAGE_MISMATCH', 'SMOKE_PERSONAL_UPSTREAM_MISMATCH', 'SMOKE_PERSONAL_WRITER_MISMATCH',
      'SMOKE_PERSONAL_SCREENSHOT_REJECTED', 'SMOKE_PERSONAL_FRONTEND_EVIDENCE'])
    const safeStages = new Set(['launch', 'browser-close', 'build-visible', 'setup',
      'setup-session', 'setup-open', 'setup-database', 'setup-credentials', 'setup-mode', 'setup-review', 'setup-submit', 'setup-response', 'login', 'login-open', 'login-response', 'login-keys', 'document-backoff', 'writer-check', 'fixture-config', 'fixture-config-refresh', 'policy-view', 'policy-refresh', 'key-create',
      'key-create-open', 'key-create-ready', 'key-create-profile', 'key-create-cap', 'key-create-quota',
      'key-create-submit', 'key-create-payload', 'key-create-response', 'key-create-readback', 'key-selection', 'key-selection-model', 'workbench-open', 'workbench-key-selection', 'workbench-key-row', 'workbench-key-heading', 'workbench-playground-open', 'key-handoff-readback', 'playground-send', 'ledger-check', 'usage-view', 'usage-open', 'usage-filter', 'usage-list', 'usage-list-visible', 'usage-details-open', 'usage-details-request', 'usage-details-key', 'usage-details-input', 'usage-details-output', 'usage-details-return', 'policy-user-filter', 'policy-confirm', 'playground-response', 'playground-complete', 'playground-rejection', 'strict-key-filter', 'strict-budget', 'reload-check', 'model-scope-boundary', 'model-scope-catalog', 'model-scope-open', 'model-scope-restrict-mode', 'model-scope-restrict-search', 'model-scope-restrict-candidate', 'model-scope-restrict-save', 'model-scope-restore-mode', 'model-scope-restore-save', 'model-scope-restore-command', 'model-scope-restore-write-response', 'model-scope-restore-readback-response', 'model-scope-restore-close', 'model-scope-restore-final-read', 'model-scope-restore-invariant', 'screenshot'])
    const diagnostics = safeFrontendDiagnostics(error?.diagnostics)
    console.error(JSON.stringify({ command: 'docker:smoke', passed: false,
      code: safeCodes.has(error?.message) ? error.message : 'SMOKE_UNEXPECTED_FAILURE',
      ...(safeStages.has(error?.stage) || frontendStages.has(error?.stage) ? { stage: error.stage } : {}),
      ...(Number.isInteger(error?.httpStatus) && error.httpStatus >= 100 && error.httpStatus <= 599 ? { httpStatus: error.httpStatus } : {}),
      ...(Number.isSafeInteger(error?.retryAfter) && error.retryAfter >= 0 ? { retryAfter: error.retryAfter } : {}),
      ...(diagnostics ? { diagnostics } : {}) }))
    process.exitCode = 1
  }
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) await main()
