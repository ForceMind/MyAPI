import assert from 'node:assert/strict'

const root = 'monitorroot'
const admin = 'monitoradmin'
const member = 'monitoruser'
const credentials = JSON.parse(await Bun.stdin.text())
const mode = process.argv[2]
const origin = 'http://127.0.0.1:3000'
const path = '/api/performance/live_monitor'

async function request(path, { token, body } = {}) {
  const headers = new Headers()
  if (token) headers.set('Authorization', `Bearer ${token}`)
  if (body) headers.set('Content-Type', 'application/json')
  const response = await fetch(origin + path, {
    method: body ? 'POST' : 'GET',
    headers,
    body: body ? JSON.stringify(body) : undefined,
    redirect: 'error',
    signal: AbortSignal.timeout(8000),
  })
  return { status: response.status, headers: response.headers, body: await response.json() }
}

function successful(result, label) {
  assert.equal(result.status, 200, label)
  assert.equal(result.body.success, true, label)
  return result.body.data
}

async function login(username, password, role) {
  const data = successful(await request('/api/user/login', { body: { username, password } }), 'Fixture login')
  const token = data?.access_token
  assert.ok(typeof token === 'string' && token.length > 0, 'Fixture access token missing')
  const self = successful(await request('/api/user/self', { token }), 'Fixture identity')
  assert.equal(self.role, role, 'Fixture role differs')
  return token
}

if (mode === 'setup') {
  const setup = successful(await request('/api/setup'), 'Fixture setup status')
  assert.equal(setup.status, false)
  assert.equal(setup.root_init, false)
  assert.equal(setup.database_type, 'sqlite')
  successful(await request('/api/setup', { body: {
    username: root, password: credentials.root, confirmPassword: credentials.root,
    SelfUseModeEnabled: false, DemoSiteEnabled: false,
  } }), 'Initialize the isolated fixture')
  const token = await login(root, credentials.root, 100)
  for (const user of [
    { username: admin, password: credentials.admin, role: 10 },
    { username: member, password: credentials.member, role: 1 },
  ]) {
    successful(await request('/api/user/', { token, body: {
      ...user, display_name: user.username,
    } }), 'Create the fixture account')
  }
  console.log(JSON.stringify({ initialized: true }))
} else {
  assert.equal(mode, 'verify')
  const anonymous = await request(path)
  assert.ok([401, 403].includes(anonymous.status), 'Anonymous monitoring request was not rejected')
  const memberToken = await login(member, credentials.member, 1)
  const forbidden = await request(path, { token: memberToken })
  assert.equal(forbidden.status, 403)
  assert.equal(forbidden.body.code, 'AUTH_INSUFFICIENT_PRIVILEGE')
  const adminToken = await login(admin, credentials.admin, 10)
  const adminForbidden = await request(path, { token: adminToken })
  assert.equal(adminForbidden.status, 403)
  assert.equal(adminForbidden.body.code, 'AUTH_INSUFFICIENT_PRIVILEGE')
  const rootToken = await login(root, credentials.root, 100)
  const sampled = await request(path, { token: rootToken })
  const data = successful(sampled, 'Root monitoring request')
  assert.equal(sampled.headers.get('cache-control'), 'no-store')
  assert.equal(data.scope, 'container')
  assert.equal(data.host, null)
  assert.equal(data.upstream, null)
  assert.ok(Number.isSafeInteger(data.sampled_at) && data.sampled_at > 0)
  assert.ok(Number.isSafeInteger(data.process?.pid) && data.process.pid > 0)
  assert.equal(data.process?.name, 'MyAPI')
  assert.ok(Number.isSafeInteger(data.inbound) && data.inbound >= 1)
  console.log(JSON.stringify({
    root_http_status: sampled.status,
    anonymous_http_status: anonymous.status,
    ordinary_user_http_status: forbidden.status,
    admin_http_status: adminForbidden.status,
    cache_control: sampled.headers.get('cache-control'),
    scope: data.scope,
    host_unavailable: data.host === null,
    upstream_unknown: data.upstream === null,
    inbound_http_connections_observed: true,
  }))
}
