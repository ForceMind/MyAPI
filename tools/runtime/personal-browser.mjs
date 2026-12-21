// Real browser -> isolated MyAPI -> bounded loopback provider acceptance.
// Never fulfill application routes, inject authentication, reveal a Key, record
// browser traces/storage, or serialize external errors/response bodies.
import { randomBytes } from 'node:crypto'
import { lstatSync, readFileSync, realpathSync } from 'node:fs'
import path from 'node:path'

const model = 'smoke-model'
const quota = 1000
const usage = 15
const stages = new Set(['launch', 'setup', 'setup-session', 'setup-open', 'setup-database',
  'setup-credentials', 'setup-mode', 'setup-review', 'setup-submit', 'setup-response', 'login', 'login-open', 'login-response', 'login-keys', 'document-backoff', 'writer-check', 'fixture-config', 'fixture-config-refresh', 'policy-view', 'policy-refresh',
  'key-create', 'key-create-open', 'key-create-ready', 'key-create-profile', 'key-create-cap',
  'key-create-quota', 'key-create-submit', 'key-create-payload', 'key-create-response', 'key-create-readback', 'key-selection', 'playground-send', 'ledger-check', 'usage-view', 'policy-confirm',
  'workbench-open', 'workbench-key-selection', 'workbench-key-row', 'workbench-key-heading', 'workbench-playground-open', 'key-handoff-readback',
  'key-selection-model', 'playground-response', 'playground-complete', 'playground-rejection',
  'usage-open', 'usage-filter', 'usage-list', 'usage-list-visible', 'usage-details-open', 'usage-details-request', 'usage-details-key', 'usage-details-input', 'usage-details-output', 'usage-details-return',
  'policy-user-filter', 'strict-key-filter',
  'strict-budget', 'reload-check', 'model-scope-boundary', 'model-scope-catalog', 'model-scope-open',
  'model-scope-restrict-mode', 'model-scope-restrict-search', 'model-scope-restrict-candidate', 'model-scope-restrict-save',
  'model-scope-restore-mode', 'model-scope-restore-save', 'model-scope-restore-command',
  'model-scope-restore-write-response', 'model-scope-restore-readback-response', 'model-scope-restore-close',
  'model-scope-restore-final-read', 'model-scope-restore-invariant', 'build-visible', 'screenshot', 'browser-close'])
const codes = new Set(['SCOPE_REJECTED', 'AUTH_UNAVAILABLE', 'BROWSER_FAILED', 'BROWSER_CLOSE_FAILED', 'SETUP_FAILED',
  'HTTP_FAILED', 'LOGIN_FAILED', 'RUNTIME_ERROR', 'BUILD_MISMATCH', 'API_FAILED', 'STATE_MISMATCH',
  'KEY_MISMATCH', 'POLICY_MISMATCH', 'REQUEST_MISMATCH', 'RELAY_MISMATCH', 'LOG_MISMATCH',
  'USAGE_MISMATCH', 'UPSTREAM_MISMATCH', 'WRITER_MISMATCH', 'SCREENSHOT_REJECTED', 'TIMEOUT'])
const diagnosticCategories = new Set(['asset', 'auth', 'log', 'bootstrap', 'key-list', 'key-detail'])
const browserErrorClasses = new Set(['Error', 'TypeError', 'RangeError', 'ReferenceError', 'SyntaxError', 'ChunkLoadError', 'ImportError', 'other'])
const ledgerEvidenceKinds = new Set(['invalid-shape', 'not-ready', 'split-read', 'unexpected-count', 'field-mismatch'])
const rejectionSteps = new Set(['body-read', 'body-unavailable', 'body-parse', 'invalid-json', 'protocol', 'assistant', 'alert', 'description', 'layout', 'terminal'])

function diagnosticCategory(request, origin) {
  const url = new URL(request.url())
  if (url.origin !== origin) return undefined
  if (['/api/user/login', '/api/user/auth/refresh', '/api/user/logout', '/api/user/self'].includes(url.pathname)) return 'auth'
  if (/^\/api\/token(?:\/search)?\/?$/.test(url.pathname)) return 'key-list'
  if (/^\/api\/token\/\d+\/?$/.test(url.pathname)) return 'key-detail'
  if (url.pathname === '/api/log' || url.pathname.startsWith('/api/log/')) return 'log'
  if (['/api/status', '/api/setup'].includes(url.pathname)) return 'bootstrap'
  if (['script', 'stylesheet', 'font', 'image'].includes(request.resourceType?.())) return 'asset'
  return undefined
}

function browserErrorClass(name, message) {
  // Classify in memory only. Neither the text, error object, nor console JS
  // handles/location may cross the diagnostic boundary.
  const text = typeof message === 'string' ? message.slice(0, 4096) : ''
  if (name === 'ChunkLoadError' || /\bChunkLoadError\b|\bLoading (?:CSS )?chunk [\s\S]*? failed\b/i.test(text)) return 'ChunkLoadError'
  if (/\bFailed to fetch dynamically imported module\b|\bImporting a module script failed\b|\berror loading dynamically imported module\b/i.test(text)) return 'ImportError'
  if (browserErrorClasses.has(name)) return name
  return text.match(/\b(TypeError|RangeError|ReferenceError|SyntaxError|Error):/)?.[1] || 'other'
}

function requireThat(condition, code) {
  if (!condition) throw new Error(`SMOKE_PERSONAL_${code}`)
}

// Bound individual operations, never a whole business flow that could continue
// after a race loses. A timeout aborts owned fetches and actively closes contexts;
// withBrowser then attempts bounded browser shutdown before returning failure.
async function bounded(scope, operation, timeout = 20_000) {
  requireThat(!scope.abort.signal.aborted, 'TIMEOUT')
  let timer
  try {
    return await Promise.race([
      operation(),
      new Promise((_, reject) => {
        timer = setTimeout(() => reject(new Error('SMOKE_PERSONAL_TIMEOUT')), timeout)
      }),
    ])
  } catch (error) {
    if (error?.message === 'SMOKE_PERSONAL_TIMEOUT' || error?.name === 'TimeoutError') {
      scope.abort.abort()
      for (const context of scope.contexts) {
        // Do not let an unresponsive context delay the browser-close fallback.
        try { Promise.resolve(context.close()).catch(() => {}) } catch {}
      }
      throw new Error('SMOKE_PERSONAL_TIMEOUT')
    }
    throw error
  } finally {
    clearTimeout(timer)
  }
}

function validateOptions(options, withUpstream) {
  const { baseUrl, edition, sha, isolated, username, password, writer = 'legacy', artifactDir } = options
  let target
  let upstream
  try {
    target = new URL(baseUrl)
    if (withUpstream) upstream = new URL(options.upstreamBaseUrl)
  } catch { throw new Error('SMOKE_PERSONAL_SCOPE_REJECTED') }
  requireThat(isolated === true && target.protocol === 'http:' && target.hostname === '127.0.0.1' &&
    target.port && !target.username && !target.password && target.pathname === '/' && !target.search && !target.hash &&
    ['full', 'lan'].includes(edition) && /^[a-f0-9]{40}$/.test(sha || '') &&
    ['legacy', 'authoritative'].includes(writer), 'SCOPE_REJECTED')
  if (withUpstream) requireThat(upstream.origin === 'http://127.0.0.1:19090' && !upstream.username &&
    !upstream.password && upstream.pathname === '/' && !upstream.search && !upstream.hash, 'SCOPE_REJECTED')
  requireThat(typeof username === 'string' && username.length > 0 && typeof password === 'string' && password.length >= 8, 'AUTH_UNAVAILABLE')
  requireThat(options.advancedModelScope === undefined || typeof options.advancedModelScope === 'boolean', 'SCOPE_REJECTED')
  if (artifactDir !== undefined) {
    try {
      requireThat(path.isAbsolute(artifactDir) && lstatSync(artifactDir).isDirectory() &&
        !lstatSync(artifactDir).isSymbolicLink() && realpathSync(artifactDir) === path.resolve(artifactDir), 'SCREENSHOT_REJECTED')
    } catch { throw new Error('SMOKE_PERSONAL_SCREENSHOT_REJECTED') }
  }
  return { origin: target.origin, upstream: upstream?.origin, writer }
}

async function withBrowser(options, withUpstream, run) {
  const scope = validateOptions(options, withUpstream)
  scope.abort = new AbortController()
  scope.contexts = new Set()
  scope.backoffSeconds = 0
  let stage = 'launch'
  const progress = (event, code, httpStatus, retryAfter, diagnostic = {}) => {
    const record = { command: 'personal:browser', phase: withUpstream ? 'journey' : 'setup', event,
      stage, sha: options.sha, writer: scope.writer, ...(code ? { code } : {}),
      ...(Number.isInteger(httpStatus) && httpStatus >= 100 && httpStatus <= 599 ? { httpStatus } : {}),
      ...(Number.isSafeInteger(retryAfter) && retryAfter >= 0 ? { retryAfter } : {}),
      ...(diagnosticCategories.has(diagnostic.category) ? { category: diagnostic.category } : {}),
      ...(browserErrorClasses.has(diagnostic.errorClass) ? { errorClass: diagnostic.errorClass } : {}),
      ...(ledgerEvidenceKinds.has(diagnostic.ledgerEvidence) ? { ledgerEvidence: diagnostic.ledgerEvidence } : {}),
      ...(rejectionSteps.has(diagnostic.rejectionStep) ? { rejectionStep: diagnostic.rejectionStep } : {}),
      ...(Number.isSafeInteger(diagnostic.bodyCharacters) && diagnostic.bodyCharacters >= 0 && diagnostic.bodyCharacters <= 128 * 1024 ? { bodyCharacters: diagnostic.bodyCharacters } : {}),
      ...(Number.isSafeInteger(diagnostic.total) && diagnostic.total >= 0 && diagnostic.total <= 10000 ? { total: diagnostic.total } : {}),
      ...(Number.isSafeInteger(diagnostic.rowCount) && diagnostic.rowCount >= 0 && diagnostic.rowCount <= 100 ? { rowCount: diagnostic.rowCount } : {}),
      ...(Number.isSafeInteger(diagnostic.attempt) && diagnostic.attempt >= 0 && diagnostic.attempt < 50 ? { attempt: diagnostic.attempt } : {}),
      ...(Number.isSafeInteger(diagnostic.mismatchMask) && diagnostic.mismatchMask >= 0 && diagnostic.mismatchMask <= 1023 ? { mismatchMask: diagnostic.mismatchMask } : {}),
      ...(diagnostic.count === 16 ? { count: 16 } : {}) }
    // Emit only fixed classifications/numeric metadata, never raw diagnostics.
    try {
      if (typeof options.onProgress === 'function') Promise.resolve(options.onProgress(record)).catch(() => {})
      else console.error(JSON.stringify(record))
    } catch {} // A diagnostic sink must not prevent cleanup or replace a safe error.
  }
  Object.defineProperty(scope, 'stage', {
    get: () => stage,
    set(value) { stage = stages.has(value) ? value : 'launch'; progress('stage') },
  })
  scope.documentResponse = (httpStatus, retryAfter) => progress('document-response', undefined, httpStatus, retryAfter)
  scope.diagnostic = (event, detail) => progress(event, undefined, detail.httpStatus, detail.retryAfter, detail)
  let browser
  let failed = false
  scope.stage = 'launch'
  try {
    const module = typeof options.playwrightModule === 'string'
      ? await import(options.playwrightModule) : options.playwrightModule
    requireThat(typeof module?.chromium?.launch === 'function', 'BROWSER_FAILED')
    browser = await module.chromium.launch({ headless: true })
    return await run(browser, scope)
  } catch (error) {
    failed = true
    const suffix = String(error?.message || '').replace(/^SMOKE_PERSONAL_/, '')
    // Only a fixed Playwright action and failure class may leave the runner.
    const action = /^(locator\.(?:click|waitFor|fill|check|selectOption)|page\.(?:waitForURL|waitForResponse)):/.exec(suffix)?.[1]
    if (action) {
      const failure = suffix.includes('strict mode violation') ? 'ambiguous'
        : suffix.includes('intercepts pointer events') ? 'occluded'
        : suffix.includes('not visible') ? 'hidden'
        : error.name === 'TimeoutError' ? 'timeout' : 'other'
      progress(`diagnostic-${action}-${failure}`)
    }
    // No cause/stack from browser, HTTP client or assertion libraries may escape.
    const safeError = new Error(`SMOKE_PERSONAL_${codes.has(suffix) ? suffix : 'BROWSER_FAILED'}`)
    safeError.stage = stages.has(scope.stage) ? scope.stage : 'launch'
    if (suffix === 'HTTP_FAILED') {
      if (Number.isInteger(error.httpStatus) && error.httpStatus >= 100 && error.httpStatus <= 599) safeError.httpStatus = error.httpStatus
      if (Number.isSafeInteger(error.retryAfter) && error.retryAfter >= 0) safeError.retryAfter = error.retryAfter
    }
    throw safeError
  } finally {
    if (browser) {
      scope.abort.abort()
      scope.stage = 'browser-close'
      let timer
      try {
        await Promise.race([
          browser.close(),
          new Promise((_, reject) => { timer = setTimeout(() => reject(new Error('cleanup deadline')), 10_000) }),
        ])
      } catch {
        // The close request is already active. Report immediately; process
        // cleanup remains unconfirmed and the isolated CI runner is the fallback.
        progress('cleanup-failed', 'SMOKE_PERSONAL_BROWSER_CLOSE_FAILED')
        // Preserve an earlier safe failure, but never return success when the
        // ephemeral browser (and its authentication state) could not be closed.
        if (!failed) {
          const safeError = new Error('SMOKE_PERSONAL_BROWSER_CLOSE_FAILED')
          safeError.stage = 'browser-close'
          throw safeError
        }
      } finally {
        clearTimeout(timer)
      }
    }
  }
}

async function newSession(browser, origin, language = 'en', width = 1280, scope = {}) {
  const context = await bounded(scope, () => browser.newContext({ locale: language === 'zh' ? 'zh-CN' : 'en-US',
    viewport: { width, height: 900 }, serviceWorkers: 'block' }))
  scope.contexts.add(context)
  // Set the ordinary language preference and observe actual rejected fetches.
  // No API/auth state, Key selection, response replacement or relay replay.
  await bounded(scope, () => context.addInitScript(({ origin, language }) => {
    if (location.origin === origin) localStorage.setItem('i18nextLng', language === 'zh' ? 'zhCN' : language)
    if (location.origin !== origin) return
    const nativeFetch = window.fetch.bind(window)
    const rejected = new Map()
    window.__MYAPI_SMOKE_REJECTIONS__ = rejected
    window.fetch = async (...args) => {
      const response = await nativeFetch(...args)
      const target = new URL(response.url)
      if (target.origin !== origin || target.pathname !== '/pg/chat/completions' || response.status < 400) return response
      const requestId = response.headers.get('x-myapi-request-id') || response.headers.get('x-oneapi-request-id')
      if (!/^[A-Za-z0-9._:-]{1,160}$/.test(requestId || '')) return response
      // The SSE client may abort on rejection before CDP can retain its body.
      // Read a clone of this same real response first; return the original
      // response object unchanged. Successful streaming responses are untouched.
      try {
        const text = await response.clone().text()
        if (text.length <= 128 * 1024) {
          if (rejected.size >= 8) rejected.delete(rejected.keys().next().value)
          rejected.set(requestId, { requestId, status: response.status, text })
        }
      } catch {} // Missing raw evidence remains a failure, never a UI substitute.
      return response
    }

  }, { origin, language }))
  await bounded(scope, () => context.route('**/*', (route) => {
    let allowed = false
    try { allowed = new URL(route.request().url()).origin === origin } catch {}
    return allowed ? route.continue() : route.abort()
  }))
  const page = await bounded(scope, () => context.newPage())
  page.setDefaultTimeout(20_000)
  const translations = JSON.parse(readFileSync(new URL(`../../web/src/i18n/locales/${language}.json`, import.meta.url), 'utf8')).translation
  const session = { context, page, scope, language, width, origin, errors: 0, requests: 0, reveals: 0,
    modelScopeWrites: 0, secrets: [],
    label: (key) => translations[key] || key }
  const diagnostics = new Set()
  let diagnosticLimit = false
  const diagnose = (event, detail) => {
    const signature = JSON.stringify([event, detail])
    if (diagnostics.has(signature)) return
    if (diagnostics.size === 16) {
      if (!diagnosticLimit) {
        diagnosticLimit = true
        scope.diagnostic('diagnostic-limit', { count: 16 })
      }
      return
    }
    diagnostics.add(signature)
    scope.diagnostic(event, detail)
  }
  // Install before the first navigation, including lazy route assets. All
  // callbacks are best-effort observers: no body reads, retries or UI changes.
  page.on('response', response => {
    try {
      const category = diagnosticCategory(response.request(), origin)
      const httpStatus = response.status()
      if (!category || !Number.isInteger(httpStatus) || httpStatus < 400 || httpStatus > 599) return
      const raw = response.headers()['retry-after']
      const retryAfter = typeof raw === 'string' && /^\d+$/.test(raw) ? Number(raw) : undefined
      diagnose('diagnostic-response', { category, httpStatus,
        ...(Number.isSafeInteger(retryAfter) && retryAfter >= 0 ? { retryAfter } : {}) })
    } catch {} // Diagnostics must never replace the original business failure.
  })
  page.on('pageerror', error => {
    session.errors += 1 // Preserve the existing runtime-error acceptance check.
    try { diagnose('diagnostic-pageerror', { errorClass: browserErrorClass(error?.name, error?.message) }) } catch {}
  })
  page.on('console', message => {
    try {
      if (message.type() === 'error') diagnose('diagnostic-console', { errorClass: browserErrorClass(undefined, message.text()) })
    } catch {}
  })
  page.on('request', (request) => {
    const url = new URL(request.url())
    const pathname = url.pathname
    if (pathname === '/pg/chat/completions' && request.method() === 'POST') session.requests += 1
    if (/^\/api\/token\/\d+\/key$/.test(pathname)) session.reveals += 1
    if (/^\/api\/token\/\d+\/model-limits$/.test(pathname) && request.method() === 'PUT') session.modelScopeWrites += 1
  })
  page.on('requestfailed', request => {
    try {
      const category = diagnosticCategory(request, origin)
      if (category) diagnose('diagnostic-requestfailed', { category })
    } catch {}
  })
  return session
}

async function open(session, pathname, { forceLoad = false } = {}) {
  const target = session.origin + pathname
  // Reusing a page already at this exact URL avoids needless cache-disabled
  // document reloads. The final persistence check explicitly forces a load.
  if (!forceLoad && session.page.url() === target) return
  // Below 1024px the console uses the mobile composition and its short tab labels.
  const mobile = session.width < 1024
  const navigationLabels = mobile
    ? { '/dashboard/overview': 'Overview', '/keys': 'Keys', '/usage-logs/common': 'Requests_section' }
    : { '/dashboard/overview': 'Overview', '/keys': 'API Keys_nav', '/usage-logs/common': 'Requests_nav' }
  if (!forceLoad && session.user && Object.hasOwn(navigationLabels, pathname)) {
    const { page, label } = session
    const navigation = page.getByRole('navigation', {
      name: label(mobile ? 'Mobile console navigation' : 'Personal console navigation'), exact: true,
    })
    await navigation.waitFor({ state: 'visible' })
    await navigation.getByRole('link', { name: label(navigationLabels[pathname]), exact: true })
      .and(page.locator(`a[href="${pathname}"]`)).click()
    await page.waitForURL(url => url.origin === session.origin && url.pathname === pathname)
    return
  }
  for (let attempt = 0; attempt < 2; attempt++) {
    const response = await session.page.goto(target, { waitUntil: 'domcontentloaded', timeout: 30_000 })
    const httpStatus = response?.status()
    if (httpStatus === 200) return
    const rawRetryAfter = response?.headers()['retry-after']
    // Our server's rate limiter returns integer delta-seconds. Do not guess a
    // missing/invalid value, follow arbitrary dates, or retain raw header text.
    const retryAfter = typeof rawRetryAfter === 'string' && /^\d+$/.test(rawRetryAfter)
      ? Number(rawRetryAfter) : undefined
    session.scope.documentResponse(httpStatus, retryAfter)
    if (attempt === 0 && httpStatus === 429 && response.request().method() === 'GET' &&
      Number.isSafeInteger(retryAfter) && retryAfter >= 0 &&
      retryAfter <= 180 - session.scope.backoffSeconds) {
      session.scope.backoffSeconds += retryAfter
      const previousStage = session.scope.stage
      session.scope.stage = 'document-backoff'
      await new Promise(resolve => setTimeout(resolve, retryAfter * 1000))
      session.scope.stage = previousStage
      continue
    }
    const error = new Error('SMOKE_PERSONAL_HTTP_FAILED')
    error.httpStatus = httpStatus
    error.retryAfter = retryAfter
    throw error
  }
}

function responseFor(session, pathname, method) {
  return session.page.waitForResponse((response) => {
    const url = new URL(response.url())
    return url.origin === session.origin && url.pathname === pathname && response.request().method() === method
  })
}

async function responseSuccess(session, response, code) {
  const payload = await bounded(session.scope, () => response.json())
  requireThat(response.status() >= 200 && response.status() < 300 && payload?.success === true, code)
  return payload.data
}

async function searchTableRow(session, pathname, placeholder, keyword, endpoint, code) {
  await open(session, pathname)
  const received = session.page.waitForResponse(response => {
    const url = new URL(response.url())
    return url.origin === session.origin && url.pathname === endpoint && response.request().method() === 'GET' &&
      url.searchParams.get('keyword') === keyword
  })
  received.catch(() => {})
  // These existing table inputs commit through a 500ms UI debounce. Observe
  // its actual URL and result rather than sleeping or injecting router state.
  const tableScope = pathname === '/keys' ? session.page.getByRole('main') : session.page
  await tableScope.getByPlaceholder(session.label(placeholder), { exact: true }).fill(keyword)
  await session.page.waitForURL(url => url.origin === session.origin && url.pathname === pathname &&
    url.searchParams.get('filter') === keyword)
  const data = await responseSuccess(session, await received, code)
  requireThat(data?.total === 1 && Array.isArray(data.items) && data.items.length === 1, code)
  return data.items[0]
}

async function refreshReadback(session, pathname, button, code, parameters = {}) {
  // Policy Refresh is disabled during its initial query. Let that read settle
  // before observing the request caused by this explicit user action.
  await button.click({ trial: true })
  const matches = (request) => {
    const url = new URL(request.url())
    return url.origin === session.origin && url.pathname === pathname && request.method() === 'GET' &&
      Object.entries(parameters).every(([name, value]) => url.searchParams.get(name) === value)
  }
  // Correlate the newly requested read with its response. A cached dialog or a
  // previously in-flight read must not satisfy the explicit Refresh action.
  const requested = session.page.waitForRequest(matches)
  const received = session.page.waitForResponse(response => matches(response.request()) &&
    requested.then(request => response.request() === request))
  const [, response] = await Promise.all([requested, received, button.click()])
  return responseSuccess(session, response, code)
}

async function login(session, username, password, expectedRole, sha) {
  session.scope.stage = 'login-open'
  await open(session, '/sign-in')
  session.scope.stage = 'login'
  await session.page.locator('form input[name="username"]').fill(username)
  await session.page.locator('form input[name="password"][type="password"]').fill(password)
  const received = responseFor(session, '/api/user/login', 'POST')
  await session.page.locator('form button[type="submit"]').click()
  session.scope.stage = 'login-response'
  const bundle = await responseSuccess(session, await received, 'LOGIN_FAILED')
  requireThat(typeof bundle?.access_token === 'string' && bundle.access_token &&
    Number.isSafeInteger(bundle.user?.id) && bundle.user.id > 0 && bundle.user.role === expectedRole, 'LOGIN_FAILED')
  session.user = bundle.user
  session.token = bundle.access_token
  session.secrets.push(password, bundle.access_token)
  session.username = username
  await session.page.waitForURL((url) => url.pathname !== '/sign-in')
  session.scope.stage = 'login-keys'
  await open(session, '/keys')
  await session.page.getByRole('heading', { name: session.label('API Keys'), exact: true }).waitFor()
  const metadata = await bounded(session.scope, () => session.page.evaluate(() => ({
    global: window.__APP_BUILD__?.rev,
    html: document.documentElement.getAttribute('data-build-rev'),
    meta: document.querySelector('meta[name="build-id"]')?.getAttribute('content'),
  })))
  const version = readFileSync(new URL('../../VERSION', import.meta.url), 'utf8').trim()
  requireThat(typeof metadata.global === 'string' && metadata.global.length <= 160 && /^[0-9A-Za-z._-]+$/.test(metadata.global) &&
    metadata.global.startsWith(`rv.${version}.${sha}.`) &&
    metadata.global === metadata.html && metadata.global === metadata.meta, 'BUILD_MISMATCH')
  // Record only the public proof established by this real session. The
  // credential and access token remain in process memory and never enter the
  // journey report.
  session.frontend = {
    role: expectedRole === 100 ? 'Root' : 'owner',
    revision: metadata.global,
    form_verified: true,
    metadata_verified: true,
  }
}

async function capture(session, options, name, screenshots, target) {
  if (!options.artifactDir) return
  const previousStage = session.scope.stage
  session.scope.stage = 'screenshot'
  requireThat(/^[a-z0-9-]+$/.test(name) && !['/sign-in', '/setup'].includes(new URL(session.page.url()).pathname), 'SCREENSHOT_REJECTED')
  const safe = await bounded(session.scope, () => session.page.evaluate((secrets) => {
    const visible = document.body.innerText
    const values = [...document.querySelectorAll('input, textarea')].map((input) => input.value).join('\n')
    return secrets.every((secret) => !visible.includes(secret) && !values.includes(secret))
  }, session.secrets))
  requireThat(safe && session.reveals === 0, 'SCREENSHOT_REJECTED')
  const filename = `${name}-${session.language}-${session.width}.png`
  // Finish finite CSS transitions before capturing the final UI. Waiting for
  // text alone can capture a transparent dialog in its 100ms entrance motion.
  const captureOptions = { path: path.join(options.artifactDir, filename), animations: 'disabled',
    mask: [session.page.locator('input'), session.page.getByText(/sk-[A-Za-z0-9*._-]+/),
      session.page.getByText(session.username, { exact: true })] }
  if (!target) captureOptions.fullPage = true
  await (target || session.page).screenshot(captureOptions)
  screenshots.push(filename)
  session.scope.stage = previousStage
}

async function policyView(session, api, expectedNoBalance, expectedRevision) {
  session.scope.stage = expectedRevision === undefined ? 'policy-view' : 'policy-refresh'
  await open(session, '/keys')
  await session.page.getByRole('heading', { name: session.label('API Keys'), exact: true }).waitFor()
  // This policy is deliberately absent from the personal UI. Inspect genuine
  // owner-scoped readback; only the existing Root /users flow may change it.
  const policy = await api(session, `/api/user/${session.user.id}/usage-policy`)
  requireThat(policy?.user_id === session.user.id && policy.no_balance === expectedNoBalance &&
    policy.legacy_remaining_quota === 0 && Number.isSafeInteger(policy.revision) && policy.revision >= 0 &&
    (expectedRevision === undefined || policy.revision === expectedRevision), 'POLICY_MISMATCH')
  for (const key of ['My usage policy', 'Top Up', 'Recharge', 'Redeem']) {
    requireThat(await session.page.getByRole('button', { name: session.label(key), exact: true }).count() === 0,
      'POLICY_MISMATCH')
  }
}

async function closeDialog(session, dialog) {
  // A response can arrive before the UI mutation releases its close lock.
  await dialog.locator('[data-slot="dialog-close"]').waitFor({ state: 'visible' })
  await session.page.keyboard.press('Escape')
  await dialog.waitFor({ state: 'hidden' })
}

async function createKey(session, api, name, limit) {
  session.scope.stage = 'key-create-open'
  const { page, label } = session
  await open(session, '/keys')
  await page.getByRole('button', { name: label('Create API Key'), exact: true }).click()
  const dialog = page.getByRole('dialog', { name: label('Create API Key'), exact: true })
  session.scope.stage = 'key-create-ready'
  await dialog.locator('form[aria-busy="false"]').waitFor()
  await dialog.getByRole('textbox', { name: label('Name'), exact: true }).fill(name)
  session.scope.stage = 'key-create-profile'
  // The creation form intentionally starts with group='', which inherits the
  // user's route. Choose the fixture's explicit profile through the real UI.
  const profile = dialog.getByRole('combobox')
  await profile.click()
  await page.getByRole('option').filter({ hasText: `${label('Standard access')} (default)` }).click()
  await profile.getByText(`${label('Standard access')} (default)`, { exact: true }).waitFor()
  session.scope.stage = 'key-create-cap'
  const cap = dialog.getByRole('switch', { name: label('No ordinary quota cap'), exact: true })
  requireThat(await cap.getAttribute('aria-checked') === 'true', 'KEY_MISMATCH')
  await cap.click()
  await cap.and(page.locator('[aria-checked="false"]')).waitFor()
  requireThat(await cap.getAttribute('aria-checked') === 'false', 'KEY_MISMATCH')
  session.scope.stage = 'key-create-quota'
  await dialog.getByRole('spinbutton', { name: label('Key quota (internal units)'), exact: true }).fill(String(limit))
  await dialog.getByText(label('Internal quota is a price-converted allowance, not a count of actual input and output tokens.'), { exact: true }).waitFor()
  session.scope.stage = 'key-create-submit'
  const pending = responseFor(session, '/api/token/', 'POST')
  await dialog.getByRole('button', { name: label('Save changes'), exact: true }).click()
  const response = await pending
  session.scope.stage = 'key-create-payload'
  const sent = response.request().postDataJSON()
  requireThat(sent?.name === name && sent.remain_quota === limit && sent.unlimited_quota === false && sent.group === 'default', 'KEY_MISMATCH')
  session.scope.stage = 'key-create-response'
  await responseSuccess(session, response, 'KEY_MISMATCH')
  await dialog.waitFor({ state: 'hidden' })
  session.scope.stage = 'key-create-readback'
  const data = await api(session, `/api/token/search?keyword=${encodeURIComponent(name)}&p=1&page_size=10`)
  const keys = data.items?.filter((item) => item.name === name)
  requireThat(keys?.length === 1 && Number.isSafeInteger(keys[0].id) && keys[0].id > 0 &&
    keys[0].user_id === session.user.id && keys[0].remain_quota === limit && keys[0].used_quota === 0 &&
    keys[0].unlimited_quota === false && keys[0].group === 'default', 'KEY_MISMATCH')
  // Never resolve /key or retain the masked/full key property in driver state.
  return { id: keys[0].id, name, limit }
}

async function preparePlayground(session, key) {
  const { page, label } = session
  session.scope.stage = 'workbench-open'
  await open(session, '/dashboard/overview')
  requireThat(new URL(page.url()).pathname === '/dashboard/overview', 'REQUEST_MISMATCH')
  session.scope.stage = 'workbench-key-selection'
  await open(session, '/keys')
  const keyPage = page.locator('[data-testid="key-page"]')
  session.scope.stage = 'workbench-key-row'
  await page.locator(`[data-inspect-id="${key.id}"]`).first().click()
  session.scope.stage = 'workbench-key-heading'
  await keyPage.getByRole('heading', { level: 1, name: key.name, exact: true }).waitFor()
  requireThat(new URL(page.url()).pathname === `/keys/${key.id}`, 'REQUEST_MISMATCH')

  session.scope.stage = 'workbench-playground-open'
  const handoffRead = page.waitForResponse((response) => {
    const url = new URL(response.url())
    return url.origin === session.origin && url.pathname === '/pg/keys' && response.request().method() === 'GET' &&
      url.searchParams.get('p') === '1' && url.searchParams.get('page_size') === '100'
  })
  handoffRead.catch(() => {})
  const beforeRequests = session.requests
  await keyPage.getByRole('button', { name: label('Open Playground'), exact: true }).click()
  await page.waitForURL(url => url.origin === session.origin && url.pathname === '/playground')
  session.scope.stage = 'key-handoff-readback'
  const available = await responseSuccess(session, await handoffRead, 'REQUEST_MISMATCH')
  const handedOffKeys = Array.isArray(available?.items) ? available.items.filter(item => item.id === key.id) : []
  const handedOffKey = handedOffKeys[0]
  requireThat(handedOffKeys.length === 1 && handedOffKey?.status === 1 &&
    (handedOffKey.expired_time === -1 || handedOffKey.expired_time > Date.now() / 1000) &&
    (handedOffKey.unlimited_quota === true || handedOffKey.remain_quota > 0) &&
    session.requests === beforeRequests, 'REQUEST_MISMATCH')

  session.scope.stage = 'key-selection'
  const selected = page.getByRole('combobox', { name: label('API key'), exact: true })
  await selected.waitFor()
  // A native select's options need not have a visible box while it is closed.
  // Wait for the exact selected option to exist, then verify the visible control.
  try { await selected.locator(`option[value="${key.id}"]:checked`).waitFor({ state: 'attached' }) } catch {
    throw new Error('SMOKE_PERSONAL_REQUEST_MISMATCH')
  }
  requireThat(await selected.inputValue() === String(key.id), 'REQUEST_MISMATCH')
  await page.getByText(`${key.name} · default`, { exact: true }).and(page.locator('p')).waitFor()
  await page.getByRole('textbox', { name: label('Message'), exact: true }).fill('synthetic personal browser request')
  session.scope.stage = 'key-selection-model'
  // The same Key's models can legitimately remain in the fresh query cache.
  // Choose the real visible option; do not require a redundant models GET or
  // rely on the model-selection effect. This trigger also works at 320px.
  await page.locator('form button[role="combobox"]').click()
  const modelOption = page.getByRole('option', { name: model, exact: true })
  try { await modelOption.waitFor({ state: 'visible' }) } catch { throw new Error('SMOKE_PERSONAL_REQUEST_MISMATCH') }
  requireThat(await modelOption.count() === 1, 'REQUEST_MISMATCH')
  await modelOption.click()
  await page.getByRole('button', { name: label('Parameters'), exact: true }).click()
  const enabledName = label('Enable {{parameter}}').replace('{{parameter}}', label('Max Tokens'))
  const maxTokensEnabled = page.getByRole('switch', { name: enabledName, exact: true })
  if (await maxTokensEnabled.getAttribute('aria-checked') === 'false') await maxTokensEnabled.click()
  await maxTokensEnabled.and(page.locator('[aria-checked="true"]')).waitFor()
  requireThat(await maxTokensEnabled.getAttribute('aria-checked') === 'true', 'REQUEST_MISMATCH')
  await page.getByRole('spinbutton', { name: label('Max Tokens'), exact: true }).fill('8')
  await page.keyboard.press('Escape')
  await page.getByRole('spinbutton', { name: label('Max Tokens'), exact: true }).waitFor({ state: 'hidden' })
  await page.getByRole('button', { name: label('Send'), exact: true }).click({ trial: true })
}

async function sendPlayground(session, key, expectedCode) {
  session.scope.stage = 'playground-send'
  const assistants = session.page.locator('.is-assistant')
  const beforeAssistants = await bounded(session.scope, () => assistants.count())
  const pending = responseFor(session, '/pg/chat/completions', 'POST')
  const beforeRequests = session.requests
  await session.page.getByRole('button', { name: session.label('Send'), exact: true }).click()
  session.scope.stage = 'playground-response'
  const response = await pending
  const request = response.request()
  const sent = request.postDataJSON()
  requireThat(sent?.model === model && sent.max_tokens === 8 && sent.stream === true &&
    request.headers()['x-myapi-key-id'] === String(key.id), 'REQUEST_MISMATCH')
  const headers = response.headers()
  const requestId = headers['x-myapi-request-id'] || headers['x-oneapi-request-id']
  requireThat(typeof requestId === 'string' && /^[A-Za-z0-9._:-]{1,160}$/.test(requestId), 'REQUEST_MISMATCH')
  // The response can arrive before React attaches its new placeholder. Anchor
  // the current turn by its append index, never by the previous last message.
  const currentAssistant = assistants.nth(beforeAssistants)
  let terminal
  if (expectedCode) {
    session.scope.stage = 'playground-rejection'
    requireThat(response.status() === (expectedCode === 'token_budget_unsupported_request' ? 400 : 403), 'RELAY_MISMATCH')
    session.scope.diagnostic('rejection-evidence', { rejectionStep: 'body-read', httpStatus: response.status() })
    // The observer finishes before the application's error handler sees the
    // response. Waiting for the actual alert synchronizes that observation.
    await currentAssistant.waitFor({ state: 'attached' })
    await currentAssistant.getByRole('alert').filter({ hasText: session.label('Error') }).waitFor({ state: 'visible' })
    const captured = await bounded(session.scope, () => session.page.evaluate(id => {
      const entries = globalThis.__MYAPI_SMOKE_REJECTIONS__
      const entry = entries?.get(id) || null
      entries?.delete(id)
      return entry
    }, requestId))
    if (captured) requireThat(captured.requestId === requestId && captured.status === response.status() && typeof captured.text === 'string', 'RELAY_MISMATCH')
    let text
    try { text = captured ? captured.text : await bounded(session.scope, () => response.text()) } catch (error) {
      session.scope.diagnostic('rejection-evidence', { rejectionStep: 'body-unavailable', httpStatus: response.status(),
        errorClass: browserErrorClass(error?.name, error?.message) })
      throw error
    }
    requireThat(text.length <= 128 * 1024, 'RELAY_MISMATCH')
    session.scope.diagnostic('rejection-evidence', { rejectionStep: 'body-parse', bodyCharacters: text.length })
    let payload
    try { payload = JSON.parse(text) } catch {
      session.scope.diagnostic('rejection-evidence', { rejectionStep: 'invalid-json', bodyCharacters: text.length })
      throw new Error('SMOKE_PERSONAL_RELAY_MISMATCH')
    }
    session.scope.diagnostic('rejection-evidence', { rejectionStep: 'protocol' })
    requireThat(payload?.error?.code === expectedCode && typeof payload.error.message === 'string' &&
      payload.error.message.length > 0 && payload.error.message.length <= 16 * 1024, 'RELAY_MISMATCH')
    const displayError = expectedCode === 'token_budget_unsupported_request'
      ? session.label("This request does not meet the selected key's strict budget requirements. Use a compatible API client or choose another key.")
      : payload.error.message
    const presentedError = `${session.label('Request error occurred')}: ${displayError}`
    session.scope.diagnostic('rejection-evidence', { rejectionStep: 'assistant' })
    await currentAssistant.waitFor({ state: 'attached' })
    const alert = currentAssistant.getByRole('alert').filter({ hasText: session.label('Error') })
    session.scope.diagnostic('rejection-evidence', { rejectionStep: 'alert' })
    await alert.waitFor({ state: 'visible' })
    const description = alert.getByText(presentedError, { exact: true })
    session.scope.diagnostic('rejection-evidence', { rejectionStep: 'description' })
    await description.waitFor({ state: 'visible' })
    session.scope.diagnostic('rejection-evidence', { rejectionStep: 'layout' })
    const fits = await bounded(session.scope, () => description.evaluate((element, expected) => {
      const card = element.closest('[role="alert"]')
      if (!card || element.textContent !== expected) return false
      const elementRect = element.getBoundingClientRect()
      const cardRect = card.getBoundingClientRect()
      const viewportWidth = document.documentElement.clientWidth
      const tolerance = 1
      const range = document.createRange()
      range.selectNodeContents(element)
      const textRects = [...range.getClientRects()].filter(rect => rect.width > 0 && rect.height > 0)
      return viewportWidth > 0 && elementRect.width > 0 && elementRect.height > 0 && cardRect.width > 0 &&
        cardRect.left >= -tolerance && cardRect.right <= viewportWidth + tolerance &&
        elementRect.left >= cardRect.left - tolerance && elementRect.right <= cardRect.right + tolerance &&
        elementRect.left >= -tolerance && elementRect.right <= viewportWidth + tolerance &&
        textRects.length > 0 && textRects.every(rect => rect.left >= elementRect.left - tolerance &&
          rect.right <= elementRect.right + tolerance && rect.left >= -tolerance && rect.right <= viewportWidth + tolerance)
    }, presentedError))
    requireThat(fits === true, 'RELAY_MISMATCH')
    session.scope.diagnostic('rejection-evidence', { rejectionStep: 'terminal' })
    terminal = alert
  } else {
    session.scope.stage = 'playground-complete'
    requireThat(response.status() === 200, 'RELAY_MISMATCH')
    // The actual frontend closes its SSE source after DONE. Network body/finished
    // is not its completion contract. Require the newly added assistant's full
    // text, normal terminal controls and no current-message error instead.
    await currentAssistant.waitFor({ state: 'attached' })
    const answer = currentAssistant.getByText('synthetic fixed response', { exact: true })
    await answer.waitFor()
    await session.page.getByRole('button', { name: session.label('Stop'), exact: true }).waitFor({ state: 'hidden' })
    await session.page.getByRole('button', { name: session.label('Send'), exact: true }).waitFor({ state: 'visible' })
    requireThat(await bounded(session.scope, () => currentAssistant.getByRole('alert').count()) === 0, 'RELAY_MISMATCH')
    terminal = answer
  }
  requireThat(await bounded(session.scope, () => assistants.count()) === beforeAssistants + 1, 'REQUEST_MISMATCH')
  await bounded(session.scope, () => terminal.scrollIntoViewIfNeeded())
  // This read happens after the actual UI reaches a terminal state; no relay
  // replay is used to wait for asynchronous accounting.
  requireThat(session.requests === beforeRequests + 1, 'REQUEST_MISMATCH')
  return requestId
}

async function snapshot(api, session, key) {
  const user = await api(session, '/api/user/self')
  const token = await api(session, `/api/token/${key.id}`)
  requireThat(user.id === session.user.id && user.role === session.user.role && token.id === key.id &&
    token.user_id === user.id && token.unlimited_quota === false && user.quota === 0, 'STATE_MISMATCH')
  return { user, token }
}

function modelScopeInvariant(snapshot) {
  const userFields = ['id', 'role', 'quota', 'used_quota', 'request_count', 'self_use_no_balance']
  const tokenFields = ['id', 'user_id', 'status', 'name', 'created_time', 'accessed_time', 'expired_time',
    'remain_quota', 'quota_version', 'unlimited_quota', 'allow_ips', 'used_quota', 'group', 'access_profile_id',
    'cross_group_retry', 'auto_groups']
  return {
    user: userFields.map(field => [field, snapshot.user?.[field]]),
    token: tokenFields.map(field => [field, snapshot.token?.[field]]),
  }
}

function sameInvariant(left, right) {
  return JSON.stringify(modelScopeInvariant(left)) === JSON.stringify(modelScopeInvariant(right))
}

async function exerciseAdvancedModelScope(api, root, owner, key, before, options, screenshots, control) {
  const endpoint = `/api/token/${key.id}/model-limits`
  owner.scope.stage = 'model-scope-boundary'
  const initial = await api(owner, endpoint)
  requireThat(initial?.token_id === key.id && initial.token_name === key.name &&
    initial.model_limits_enabled === false && Array.isArray(initial.models) && initial.models.length === 0 &&
    typeof initial.revision === 'string' && /^[a-f0-9]{64}$/.test(initial.revision), 'KEY_MISMATCH')
  const rootRead = await api(root, endpoint, 'GET', undefined, true)
  const rootWrite = await api(root, endpoint, 'PUT', {
    expected_revision: initial.revision, model_limits_enabled: true, models: [model],
  }, true)
  requireThat(rootRead.status === 404 && rootRead.payload?.success === false &&
    rootWrite.status === 404 && rootWrite.payload?.success === false, 'KEY_MISMATCH')
  owner.scope.stage = 'model-scope-catalog'
  requireThat(before.token.group === 'default', 'KEY_MISMATCH')
  const catalog = await api(owner, `/api/user/models?group=${encodeURIComponent(before.token.group)}`)
  requireThat(Array.isArray(catalog) && catalog.includes(model), 'KEY_MISMATCH')

  const openDialog = async () => {
    owner.scope.stage = 'model-scope-open'
    // reload-check already loaded this exact filtered URL. Reuse it so opening
    // the dialog does not spend another critical-limit auth bootstrap request.
    await open(owner, `/keys?filter=${encodeURIComponent(key.name)}`)
    await owner.page.locator(`[data-inspect-id="${key.id}"]`).first().click()
    const keyPage = owner.page.locator('[data-testid="key-page"]')
    await keyPage.getByRole('heading', { level: 1, name: key.name, exact: true }).waitFor()
    requireThat(new URL(owner.page.url()).pathname === `/keys/${key.id}`, 'KEY_MISMATCH')
    await keyPage.getByRole('tab', { name: owner.label('Scope and shares'), exact: true }).click()
    const read = responseFor(owner, endpoint, 'GET')
    await keyPage.getByRole('button', { name: owner.label('Model scope'), exact: true }).last().click()
    const dialog = owner.page.getByRole('dialog', { name: owner.label('Model scope'), exact: true })
    await dialog.waitFor({ state: 'visible' })
    const scope = await responseSuccess(owner, await read, 'KEY_MISMATCH')
    return { dialog, scope }
  }
  const save = async (dialog, expected, stagePrefix) => {
    const written = responseFor(owner, endpoint, 'PUT')
    const readback = responseFor(owner, endpoint, 'GET')
    await dialog.getByRole('button', { name: owner.label('Save model scope'), exact: true }).click()
    const writeResponse = await written
    if (stagePrefix) owner.scope.stage = `${stagePrefix}-command`
    const command = writeResponse.request().postDataJSON()
    requireThat(Object.keys(command || {}).sort().join(',') === 'expected_revision,model_limits_enabled,models' &&
      typeof command.expected_revision === 'string' && /^[a-f0-9]{64}$/.test(command.expected_revision) &&
      command.model_limits_enabled === expected.enabled && Array.isArray(command.models) &&
      JSON.stringify(command.models) === JSON.stringify(expected.models), 'KEY_MISMATCH')
    if (stagePrefix) owner.scope.stage = `${stagePrefix}-write-response`
    owner.scope.diagnostic('model-scope-response', { httpStatus: writeResponse.status() })
    const writeView = await responseSuccess(owner, writeResponse, 'KEY_MISMATCH')
    const readResponse = await readback
    if (stagePrefix) owner.scope.stage = `${stagePrefix}-readback-response`
    owner.scope.diagnostic('model-scope-response', { httpStatus: readResponse.status() })
    const readView = await responseSuccess(owner, readResponse, 'KEY_MISMATCH')
    for (const view of [writeView, readView]) {
      requireThat(view?.token_id === key.id && view.token_name === key.name &&
        view.model_limits_enabled === expected.enabled && Array.isArray(view.models) &&
        JSON.stringify(view.models) === JSON.stringify(expected.models) &&
        typeof view.revision === 'string' && /^[a-f0-9]{64}$/.test(view.revision), 'KEY_MISMATCH')
    }
    if (stagePrefix) owner.scope.stage = `${stagePrefix}-close`
    await dialog.waitFor({ state: 'hidden' })
    return readView
  }

  const upstreamBefore = await control()
  const writesBefore = owner.modelScopeWrites
  let activeDialog
  try {
    const first = await openDialog()
    activeDialog = first.dialog
    requireThat(first.scope.model_limits_enabled === false && first.scope.models.length === 0, 'KEY_MISMATCH')
    owner.scope.stage = 'model-scope-restrict-mode'
    const restricted = first.dialog.getByRole('radio', {
      name: owner.label('Only selected models'),
      exact: false,
    })
    await restricted.click()
    requireThat(await restricted.isChecked(), 'KEY_MISMATCH')
    owner.scope.stage = 'model-scope-restrict-search'
    await first.dialog.getByPlaceholder(owner.label('Search current model catalog')).fill(model)
    owner.scope.stage = 'model-scope-restrict-candidate'
    const suggestions = first.dialog.locator(`[aria-label=${JSON.stringify(owner.label('Current model catalog suggestions'))}]`)
    await suggestions.waitFor({ state: 'visible' })
    const candidate = suggestions.getByRole('button').filter({ hasText: model })
    await candidate.waitFor({ state: 'visible' })
    requireThat(await candidate.count() === 1, 'KEY_MISMATCH')
    await candidate.click()
    const saved = first.dialog.getByRole('button', {
      name: owner.label('Saved model IDs ({{count}})').replace('{{count}}', '1'),
      exact: true,
    })
    await saved.click()
    const removeName = owner.label('Remove {{model}}').replace('{{model}}', model)
    await first.dialog.getByRole('button', { name: removeName, exact: true }).waitFor({ state: 'visible' })
    owner.scope.stage = 'model-scope-restrict-save'
    await save(first.dialog, { enabled: true, models: [model] })
    activeDialog = undefined

    const second = await openDialog()
    activeDialog = second.dialog
    requireThat(second.scope.model_limits_enabled === true && JSON.stringify(second.scope.models) === JSON.stringify([model]), 'KEY_MISMATCH')
    await capture(owner, options, 'model-scope-restricted', screenshots, second.dialog)
    owner.scope.stage = 'model-scope-restore-mode'
    const unlimited = second.dialog.getByRole('radio', {
      name: owner.label('No additional model limit'),
      exact: false,
    })
    await unlimited.click()
    requireThat(await unlimited.isChecked(), 'KEY_MISMATCH')
    await second.dialog.getByRole('button', { name: owner.label('Clear retained model list'), exact: true }).click()
    owner.scope.stage = 'model-scope-restore-save'
    await save(second.dialog, { enabled: false, models: [] }, 'model-scope-restore')
    activeDialog = undefined

    owner.scope.stage = 'model-scope-restore-final-read'
    const restored = await api(owner, endpoint)
    requireThat(restored?.token_id === key.id && restored.token_name === key.name &&
      restored.model_limits_enabled === false && Array.isArray(restored.models) && restored.models.length === 0,
    'KEY_MISMATCH')
    const after = await snapshot(api, owner, key)
    const writes = owner.modelScopeWrites - writesBefore
    owner.scope.stage = 'model-scope-restore-invariant'
    requireThat(writes === 2 && sameInvariant(before, after) && await control() === upstreamBefore, 'STATE_MISMATCH')
    // Catalog selection proves the stored policy only. No relay request is sent
    // here, so the report makes no claim that the selected model is available.
    return { writes, catalogMatched: true, ownerBoundary404: true, metadataPreserved: true, additionalUpstreamRequests: 0 }
  } catch (error) {
    const failedStage = owner.scope.stage
    try {
      if (activeDialog && await activeDialog.isVisible()) {
        await capture(owner, options, 'model-scope-failed', screenshots, activeDialog)
      }
    } catch {
      // Failed/unsafe evidence must not replace the original failure.
    } finally {
      owner.scope.stage = failedStage
    }
    throw error
  }
}

async function verifyUsage(api, session, key, before, requestId, consumed) {
  session.scope.stage = 'ledger-check'
  let logs
  const deadline = Date.now() + 10_000
  for (let attempt = 0; attempt < 50; attempt++) {
    const remaining = deadline - Date.now()
    requireThat(remaining > 0, 'LOG_MISMATCH')
    logs = await api(session, `/api/log/self?type=2&request_id=${encodeURIComponent(requestId)}&p=1&page_size=100`, 'GET', undefined, false, remaining)
    if (!logs || !Array.isArray(logs.items) || !Number.isSafeInteger(logs.total) || logs.total < 0) {
      session.scope.diagnostic('ledger-evidence', { category: 'log', ledgerEvidence: 'invalid-shape', attempt })
      throw new Error('SMOKE_PERSONAL_LOG_MISMATCH')
    }
    if (consumed && logs.items.length === 1) {
      const log = logs.items[0]
      let other = null
      try { other = JSON.parse(log?.other || '{}') } catch { /* Invalid metadata cannot establish the billing source. */ }
      // Fixed mask bits, in order: request, owner, Key ID, Key name, model,
      // charge, input Tokens, output Tokens, billing source, owner redaction.
      // Only this mask and bounded counts may enter diagnostics, never values.
      const matches = [log?.request_id === requestId, log?.user_id === session.user.id, log?.token_id === key.id,
        log?.token_name === key.name, log?.model_name === model, log?.quota === usage,
        log?.prompt_tokens === 10, log?.completion_tokens === 5, other?.billing_source === 'self_use',
        session.user.role === 100 || Boolean(other && !Object.hasOwn(other, 'admin_info'))]
      const mismatchMask = matches.reduce((mask, matches, index) => matches ? mask : mask | (1 << index), 0)
      if (mismatchMask !== 0) {
        session.scope.diagnostic('ledger-evidence', { category: 'log', ledgerEvidence: 'field-mismatch',
          attempt, total: logs.total, rowCount: 1, mismatchMask })
        throw new Error('SMOKE_PERSONAL_LOG_MISMATCH')
      }
    }
    const splitRead = consumed && logs.total === 0 && logs.items.length === 1
    if (splitRead) {
      // GetUserLogs runs Count then Find without a shared read transaction.
      // A concurrent insertion can make only the count stale. Reread only the
      // exact matching row above; the final count must still become 1/1.
      session.scope.diagnostic('ledger-evidence', { category: 'log', ledgerEvidence: 'split-read',
        attempt, total: 0, rowCount: 1, mismatchMask: 0 })
    } else if (!consumed || logs.total !== 0 || logs.items.length !== 0) break
    else if (attempt === 0) session.scope.diagnostic('ledger-evidence', { category: 'log', ledgerEvidence: 'not-ready',
      attempt, total: 0, rowCount: 0 })
    requireThat(attempt < 49, 'LOG_MISMATCH')
    await new Promise((resolve) => setTimeout(resolve, Math.min(100, Math.max(0, deadline - Date.now()))))
  }
  if (logs.total !== (consumed ? 1 : 0) || logs.items.length !== (consumed ? 1 : 0)) {
    session.scope.diagnostic('ledger-evidence', { category: 'log', ledgerEvidence: 'unexpected-count',
      total: logs.total, rowCount: logs.items.length })
    throw new Error('SMOKE_PERSONAL_LOG_MISMATCH')
  }
  const after = await snapshot(api, session, key)
  const delta = consumed ? usage : 0
  requireThat(after.user.quota === 0 && after.user.self_use_no_balance === before.user.self_use_no_balance &&
    after.user.used_quota === before.user.used_quota + delta &&
    after.user.request_count === before.user.request_count + (consumed ? 1 : 0) &&
    after.token.remain_quota === before.token.remain_quota - delta &&
    after.token.used_quota === before.token.used_quota + delta, 'USAGE_MISMATCH')
  return after
}

async function showPersistedUsage(session, key, requestId, options, screenshots) {
  session.scope.stage = 'usage-open'
  try {
    await open(session, '/usage-logs/common')
    session.scope.stage = 'usage-filter'
    const main = session.page.getByRole('main')
    await main.getByRole('heading', { name: session.label('Call records'), exact: true }).waitFor()
    if (session.user.role >= 10) await main.getByRole('tab', { name: session.label('Only Mine'), exact: true }).click()
    await main.getByRole('combobox', { name: session.label('Rows per page'), exact: true }).selectOption('20')
    // Include persisted requests even if the session crosses local midnight.
    await main.getByRole('button', { name: new RegExp('^' + session.label('Date Range') + ':') }).click()
    await session.page.getByRole('button', { name: session.label('Clear range'), exact: true }).click()
    await session.page.getByRole('button', { name: session.label('Apply range'), exact: true }).click()
    let filters = main
    if (session.width < 768) {
      await main.getByRole('button', { name: new RegExp('^' + session.label('Filter')) }).click()
      filters = session.page.getByRole('dialog', { name: session.label('Filter'), exact: true })
    } else await main.getByRole('button', { name: session.label('Expand'), exact: true }).click()
    await filters.getByPlaceholder(session.label('Token Name'), { exact: true }).fill(key.name)
    const received = session.page.waitForResponse(response => {
      const url = new URL(response.url())
      return url.origin === session.origin && url.pathname === '/api/log/self' && response.request().method() === 'GET' &&
        url.searchParams.get('token_name') === key.name && url.searchParams.get('page_size') === '20'
    })
    received.catch(() => {})
    await filters.getByRole('button', { name: session.label('Search'), exact: true }).click()
    session.scope.stage = 'usage-list'
    const data = await responseSuccess(session, await received, 'LOG_MISMATCH')
    requireThat(Number.isSafeInteger(data?.total) && Array.isArray(data.items) && data.total >= data.items.length &&
      data.items.every(item => item.user_id === session.user.id && item.token_name === key.name), 'LOG_MISMATCH')
    const matches = data.items.filter(item => item.request_id === requestId)
    requireThat(matches.length === 1, 'LOG_MISMATCH')
    const log = matches[0]
    requireThat(log.request_id === requestId && log.user_id === session.user.id && log.token_id === key.id &&
      log.token_name === key.name && log.model_name === model && log.type === 2 &&
      log.prompt_tokens === 10 && log.completion_tokens === 5, 'LOG_MISMATCH')
    session.scope.stage = 'usage-list-visible'
    // The Details control is a link to the request page for a relayed
    // request with an ID (design direction 3), a button otherwise.
    const row = main.getByText(requestId, { exact: true }).locator(
      `xpath=ancestor::*[.//*[@title=${JSON.stringify(session.label('Click to view full details'))}]][1]`)
    const details = row.getByTitle(session.label('Click to view full details'), { exact: true })
    await row.getByText(key.name, { exact: true }).filter({ visible: true }).waitFor()
    await row.getByText(model, { exact: true }).filter({ visible: true }).waitFor()
    session.scope.stage = 'usage-details-open'
    await details.waitFor({ state: 'visible' })
    requireThat(await details.count() === 1, 'LOG_MISMATCH')
    await details.click()
    const detail = session.page.locator('[data-testid="request-page"]')
    session.scope.stage = 'usage-details-request'
    await detail.getByText(requestId, { exact: true }).waitFor()
    session.scope.stage = 'usage-details-key'
    await detail.getByText(`${key.name} (#${key.id})`, { exact: true }).waitFor()
    session.scope.stage = 'usage-details-input'
    await detail.getByRole('tab', { name: session.label('Diagnosis'), exact: true }).click()
    await detail.getByText(session.label('Input Tokens'), { exact: true }).locator('..').getByText('10', { exact: true }).waitFor()
    session.scope.stage = 'usage-details-output'
    await detail.getByText(session.label('Output Tokens'), { exact: true }).locator('..').getByText('5', { exact: true }).waitFor()
    session.scope.stage = 'usage-details-return'
  } catch (error) {
    const failedStage = session.scope.stage
    try {
      if (new URL(session.page.url()).pathname === '/usage-logs/common') {
        await capture(session, options, 'usage-failed', screenshots)
      }
    } catch {} // Failed/unsafe diagnostics must never replace the original error.
    session.scope.stage = failedStage
    throw error
  }
}

export async function browserSetup(options = {}) {
  return withBrowser(options, false, async (browser, scope) => {
    const { origin } = scope
    scope.stage = 'setup-session'
    const session = await newSession(browser, origin, 'en', 1280, scope)
    const { page, label } = session
    scope.stage = 'setup-open'
    await open(session, '/setup')
    scope.stage = 'setup-database'
    await page.getByRole('heading', { name: label('Database check'), exact: true }).waitFor()
    await page.getByRole('button', { name: label('Next'), exact: true }).click()
    scope.stage = 'setup-credentials'
    await page.getByRole('heading', { name: label('Administrator account'), exact: true }).waitFor()
    await page.locator('input[name="username"]').fill(options.username)
    await page.locator('input[name="password"]').fill(options.password)
    await page.locator('input[name="confirmPassword"]').fill(options.password)
    await page.getByRole('button', { name: label('Next'), exact: true }).click()
    scope.stage = 'setup-mode'
    await page.getByRole('heading', { name: label('Usage mode'), exact: true }).waitFor()
    // Base UI assigns the public usage-mode-* id to its clipped hidden input.
    // Its visible radio span has a generated id and inherits the label text.
    const mode = page.getByRole('radio', { name: options.edition === 'lan' ? /Personal use/ : /External operations/ })
    await mode.click()
    requireThat(await mode.getAttribute('aria-checked') === 'true', 'SETUP_FAILED')
    await page.getByRole('button', { name: label('Next'), exact: true }).click()
    scope.stage = 'setup-review'
    await page.getByRole('heading', { name: label('Review & initialize'), exact: true }).waitFor()
    const response = responseFor(session, '/api/setup', 'POST')
    scope.stage = 'setup-submit'
    await page.getByRole('button', { name: label('Initialize system'), exact: true }).click()
    scope.stage = 'setup-response'
    await responseSuccess(session, await response, 'SETUP_FAILED')
    requireThat(session.errors === 0, 'RUNTIME_ERROR')
    return { name: 'real initial setup wizard', ok: true, sha: options.sha }
  })
}

export async function probePersonalBrowserJourney(options = {}) {
  return withBrowser(options, true, async (browser, scope) => {
    const { origin, upstream, writer } = scope
    const screenshots = []
    const checks = []
    const fetchImpl = options.fetchImpl || globalThis.fetch
    const api = async (session, pathname, method = 'GET', body, allowFailure = false, timeout = 10_000) => bounded(scope, async () => {
      requireThat(pathname.startsWith('/api/') && !pathname.includes('://'), 'SCOPE_REJECTED')
      const response = await fetchImpl(origin + pathname, { method, redirect: 'error', signal: scope.abort.signal,
        headers: { Authorization: `Bearer ${session.token}`, 'Content-Type': 'application/json', Origin: origin },
        ...(body === undefined ? {} : { body: JSON.stringify(body) }) })
      const payload = await response.json()
      if (allowFailure) return { status: response.status, payload }
      requireThat(response.status >= 200 && response.status < 300 && payload?.success === true, 'API_FAILED')
      return payload.data
    }, timeout)
    const control = async () => bounded(scope, async () => {
      const response = await fetchImpl(upstream + '/__smoke__/control', { redirect: 'error', signal: scope.abort.signal })
      const value = await response.json()
      requireThat(response.status === 200 && Number.isSafeInteger(value.count) && value.count >= 0 &&
        value.request_ok === true, 'UPSTREAM_MISMATCH')
      return value.count
    }, 10_000)
    const root = await newSession(browser, origin, 'en', 1280, scope)
    await login(root, options.username, options.password, 100, options.sha)
    scope.stage = 'writer-check'
    const writerState = await api(root, '/api/quota-writer/status')
    requireThat(writerState.state?.mode === writer, 'WRITER_MISMATCH')
    scope.stage = 'fixture-config'
    const status = await api(root, '/api/status')
    requireThat(status.user_funding_mode === 'disabled' && status.enable_batch_update === false, 'STATE_MISMATCH')
    await api(root, '/api/option/', 'PUT', { key: 'general_setting.quota_display_type', value: 'TOKENS' })
    // The out-of-browser fixture PUT does not update this mounted client's
    // system-config store. Reload once before relying on internal-unit labels.
    scope.stage = 'fixture-config-refresh'
    await open(root, '/keys', { forceLoad: true })
    const rootPolicy = await api(root, `/api/user/${root.user.id}/usage-policy`)
    requireThat(rootPolicy.no_balance === true && rootPolicy.legacy_remaining_quota === 0, 'POLICY_MISMATCH')
    await policyView(root, api, true)
    const rootKey = await createKey(root, api, 'browser-root-finite', quota)
    await capture(root, options, 'fresh-key-list', screenshots)
    const rootBefore = await snapshot(api, root, rootKey)
    const startCount = await control()
    await preparePlayground(root, rootKey)
    await capture(root, options, 'fresh-selected-key', screenshots)
    const rootRequest = await sendPlayground(root, rootKey)
    await verifyUsage(api, root, rootKey, rootBefore, rootRequest, true)
    requireThat(await control() === startCount + 1, 'UPSTREAM_MISMATCH')
    await capture(root, options, 'fresh-success', screenshots)
    await showPersistedUsage(root, rootKey, rootRequest, options, screenshots)
    await capture(root, options, 'fresh-persisted-log', screenshots)
    await root.page.goBack()
    await root.page.locator('[data-testid="request-page"]').waitFor({ state: 'hidden' })
    checks.push({ name: 'real English desktop fresh Root selected-Key streaming request and persisted usage', ok: true, quota: usage, requests: 1 })

    // An ordinary pre-existing-style user starts with the existing stored-wallet
    // policy. A true role-1 login, not Root impersonation, drives its entire UI.
    scope.stage = 'fixture-config'
    const ownerName = 'browserowner'
    const ownerPassword = randomBytes(9).toString('hex')
    await api(root, '/api/user/', 'POST', { username: ownerName, password: ownerPassword, display_name: 'Browser Owner', role: 1 })
    const owners = (await api(root, `/api/user/search?keyword=${ownerName}&p=1&page_size=10`)).items?.filter((user) => user.username === ownerName)
    requireThat(owners?.length === 1 && owners[0].role === 1 && Number.isSafeInteger(owners[0].id), 'STATE_MISMATCH')
    const owner = await newSession(browser, origin, 'zh', 320, scope)
    await login(owner, ownerName, ownerPassword, 1, options.sha)
    requireThat(owner.user.id === owners[0].id && owner.user.id !== root.user.id, 'STATE_MISMATCH')
    const oldPolicy = await api(owner, `/api/user/${owner.user.id}/usage-policy`)
    requireThat(oldPolicy.no_balance === false && oldPolicy.legacy_remaining_quota === 0 && oldPolicy.revision === 0, 'POLICY_MISMATCH')
    await policyView(owner, api, false)
    await capture(owner, options, 'existing-policy-before', screenshots)
    const forbidden = await api(owner, `/api/user/${owner.user.id}/usage-policy`, 'PUT', {
      id: randomBytes(32).toString('hex'), expected_revision: oldPolicy.revision, no_balance: true, confirmed: true,
    }, true)
    requireThat(forbidden.status === 403 && forbidden.payload?.success === false, 'POLICY_MISMATCH')
    const crossWrite = await api(owner, `/api/user/${root.user.id}/usage-policy`, 'PUT', {
      id: randomBytes(32).toString('hex'), expected_revision: rootPolicy.revision, no_balance: false, confirmed: true,
    }, true)
    requireThat(crossWrite.status === 403 && crossWrite.payload?.success === false, 'POLICY_MISMATCH')
    const crossOwner = await api(owner, `/api/user/${root.user.id}/usage-policy`, 'GET', undefined, true)
    requireThat(crossOwner.status === 404 || crossOwner.status === 403 ||
      crossOwner.status === 200 && crossOwner.payload?.success === false, 'POLICY_MISMATCH')
    const unchangedPolicy = await api(owner, `/api/user/${owner.user.id}/usage-policy`)
    requireThat(unchangedPolicy.no_balance === false && unchangedPolicy.revision === oldPolicy.revision, 'POLICY_MISMATCH')
    const ownerKey = await createKey(owner, api, 'browser-owner-finite', quota)
    await capture(owner, options, 'existing-key-list', screenshots)
    const ownerBefore = await snapshot(api, owner, ownerKey)
    await preparePlayground(owner, ownerKey)
    await capture(owner, options, 'existing-selected-key', screenshots)
    const deniedRequest = await sendPlayground(owner, ownerKey, 'insufficient_user_quota')
    await verifyUsage(api, owner, ownerKey, ownerBefore, deniedRequest, false)
    requireThat(await control() === startCount + 1, 'UPSTREAM_MISMATCH')
    await capture(owner, options, 'existing-wallet-rejection', screenshots)

    // Root reviews this specific ordinary user, confirms, and submits through
    // the real policy dialog. API readback checks the audited revision change.
    scope.stage = 'policy-user-filter'
    const selectedUser = await searchTableRow(root, '/users', 'Filter by username, name or email...',
      ownerName, '/api/user/search', 'POLICY_MISMATCH')
    requireThat(selectedUser.id === owner.user.id && selectedUser.role === 1 && selectedUser.username === ownerName, 'POLICY_MISMATCH')
    const row = root.page.getByRole('row').filter({ hasText: ownerName })
    await row.waitFor()
    requireThat(await row.count() === 1, 'POLICY_MISMATCH')
    scope.stage = 'policy-confirm'
    await row.getByRole('button', { name: root.label('Open menu'), exact: true }).click()
    await root.page.getByRole('menuitem', { name: root.label('User usage policy'), exact: true }).click()
    const choice = root.page.getByRole('dialog', { name: root.label('User usage policy'), exact: true })
    await choice.getByRole('checkbox', { name: root.label('Use Key limits without a user wallet'), exact: true }).check()
    await choice.getByRole('checkbox', { name: root.label('I confirm all running instances support this policy and I understand the supported request paths.'), exact: true }).check()
    const saved = responseFor(root, `/api/user/${owner.user.id}/usage-policy`, 'PUT')
    await choice.getByRole('button', { name: root.label('Save'), exact: true }).click()
    const choiceResponse = await saved
    const choiceCommand = choiceResponse.request().postDataJSON()
    requireThat(typeof choiceCommand?.id === 'string' && /^[a-f0-9]{64}$/.test(choiceCommand.id) &&
      choiceCommand.expected_revision === oldPolicy.revision && choiceCommand.no_balance === true &&
      choiceCommand.confirmed === true, 'POLICY_MISMATCH')
    const confirmed = await responseSuccess(root, choiceResponse, 'POLICY_MISMATCH')
    requireThat(confirmed.user_id === owner.user.id && confirmed.no_balance === true &&
      confirmed.revision === oldPolicy.revision + 1 && confirmed.legacy_remaining_quota === 0, 'POLICY_MISMATCH')
    await closeDialog(root, choice)
    const afterChoice = await api(owner, `/api/user/${owner.user.id}/usage-policy`)
    requireThat(afterChoice.no_balance === true && afterChoice.revision === confirmed.revision && afterChoice.legacy_remaining_quota === 0, 'POLICY_MISMATCH')
    await policyView(owner, api, true, confirmed.revision)
    await capture(owner, options, 'existing-policy-after', screenshots)
    const ownerEnabled = await snapshot(api, owner, ownerKey)
    requireThat(ownerEnabled.user.quota === ownerBefore.user.quota && ownerEnabled.user.used_quota === ownerBefore.user.used_quota &&
      ownerEnabled.user.request_count === ownerBefore.user.request_count, 'USAGE_MISMATCH')
    await preparePlayground(owner, ownerKey)
    const ownerRequest = await sendPlayground(owner, ownerKey)
    await verifyUsage(api, owner, ownerKey, ownerEnabled, ownerRequest, true)
    requireThat(await control() === startCount + 2, 'UPSTREAM_MISMATCH')
    await capture(owner, options, 'existing-success', screenshots)
    await showPersistedUsage(owner, ownerKey, ownerRequest, options, screenshots)
    await capture(owner, options, 'existing-persisted-log', screenshots)
    await owner.page.goBack()
    await owner.page.locator('[data-testid="request-page"]').waitFor({ state: 'hidden' })
    await owner.page.getByRole('main').getByText(ownerRequest, { exact: true }).waitFor({ state: 'visible' })
    checks.push({ name: 'real Chinese mobile ordinary owner rejects until explicit Root policy choice', ok: true, role: 1, policyChanges: 1, requests: 1, quota: usage })

    const lowKey = await createKey(owner, api, 'browser-owner-low', 1)
    const lowBefore = await snapshot(api, owner, lowKey)
    await preparePlayground(owner, lowKey)
    const lowRequest = await sendPlayground(owner, lowKey,
      writer === 'authoritative' ? 'insufficient_user_quota' : 'pre_consume_token_quota_failed')
    await verifyUsage(api, owner, lowKey, lowBefore, lowRequest, false)
    requireThat(await control() === startCount + 2, 'UPSTREAM_MISMATCH')
    await capture(owner, options, 'finite-quota-rejection', screenshots)
    checks.push({ name: 'finite ordinary internal quota rejection leaves wallet, Key and consume usage unchanged', ok: true, remainingQuota: 1, additionalUpstreamRequests: 0 })

    // Both strict dimensions are deliberately enabled on an unqualified
    // loopback/model/request combination. This does not isolate the host gate
    // or prove native-provider positives, strict settlement, or concurrency.
    const strictKey = await createKey(root, api, 'browser-root-strict-reject', quota)
    scope.stage = 'strict-key-filter'
    const selectedKey = await searchTableRow(root, '/keys', 'Filter by name...',
      strictKey.name, '/api/token/search', 'KEY_MISMATCH')
    requireThat(selectedKey.id === strictKey.id && selectedKey.user_id === root.user.id && selectedKey.name === strictKey.name, 'KEY_MISMATCH')
    const strictRow = root.page.getByRole('row').filter({ has: root.page.getByText(strictKey.name, { exact: true }) })
    await strictRow.waitFor({ state: 'visible' })
    requireThat(await strictRow.count() === 1, 'KEY_MISMATCH')
    scope.stage = 'strict-budget'
    await strictRow.getByRole('button', { name: root.label('Open menu'), exact: true }).click()
    await root.page.getByRole('menuitem', { name: root.label('Usage budgets'), exact: true }).click()
    const budgetDialog = root.page.getByRole('dialog', { name: root.label('API Key usage budgets'), exact: true })
    await budgetDialog.getByRole('checkbox', { name: root.label('Enable strict Token budget'), exact: true }).check()
    await budgetDialog.getByRole('textbox', { name: root.label('Token total limit'), exact: true }).fill('1000')
    await budgetDialog.getByRole('checkbox', { name: root.label('Enable USD fee budget'), exact: true }).check()
    await budgetDialog.getByRole('textbox', { name: root.label('USD total limit'), exact: true }).fill('1')
    await budgetDialog.getByRole('checkbox', { name: root.label('I confirm all running instances support this budget and I understand its request restrictions.'), exact: true }).check()
    const budgetSaved = responseFor(root, `/api/token/${strictKey.id}/budget`, 'PUT')
    await budgetDialog.getByRole('button', { name: root.label('Save'), exact: true }).click()
    await responseSuccess(root, await budgetSaved, 'POLICY_MISMATCH')
    await closeDialog(root, budgetDialog)
    const strictBefore = await snapshot(api, root, strictKey)
    await preparePlayground(root, strictKey)
    const strictRequest = await sendPlayground(root, strictKey, 'token_budget_unsupported_request')
    await verifyUsage(api, root, strictKey, strictBefore, strictRequest, false)
    const budget = await api(root, `/api/token/${strictKey.id}/budget`)
    requireThat(budget.policy?.enabled === true && budget.policy.fee_enabled === true &&
      budget.policy.used === 0 && budget.policy.reserved === 0 && budget.policy.fee_used_usd === '0' &&
      budget.policy.fee_reserved_usd === '0' && budget.policy.pending_request_id === '' && budget.pending === null, 'USAGE_MISMATCH')
    requireThat(await control() === startCount + 2, 'UPSTREAM_MISMATCH')
    await capture(root, options, 'unqualified-strict-rejection', screenshots)
    checks.push({ name: 'unqualified loopback/model/request combination rejects strict Token and USD before dispatch or reservation', ok: true, additionalUpstreamRequests: 0, reserved: 0 })

    // Reload-and-read proves application-backed state, rather than a UI-only
    // result. DB restoration belongs to independent existing restore tests;
    // this personal application journey does not validate restart or recovery.
    scope.stage = 'reload-check'
    await open(owner, `/keys?filter=${ownerKey.name}`, { forceLoad: true })
    await owner.page.getByText(ownerKey.name, { exact: true }).filter({ visible: true }).waitFor()
    const persisted = await snapshot(api, owner, ownerKey)
    requireThat(persisted.token.remain_quota === quota - usage && persisted.token.used_quota === usage &&
      persisted.user.quota === 0 && persisted.user.role === 1 && persisted.user.used_quota === usage && persisted.user.request_count === 1, 'USAGE_MISMATCH')
    if (options.advancedModelScope === true) {
      const result = await exerciseAdvancedModelScope(api, root, owner, ownerKey, persisted, options, screenshots, control)
      checks.push({ name: 'real owner model scope narrows and restores without changing Key metadata or relay usage',
        ok: true, ...result })
    }
    const finalWriter = await api(root, '/api/quota-writer/status')
    requireThat(finalWriter.state?.mode === writer, 'WRITER_MISMATCH')
    requireThat(root.errors === 0 && owner.errors === 0 && root.reveals === 0 && owner.reveals === 0 &&
      root.requests === 2 && owner.requests === 3, 'RUNTIME_ERROR')
    requireThat(root.frontend?.role === 'Root' && owner.frontend?.role === 'owner' &&
      root.frontend.form_verified === true && owner.frontend.form_verified === true &&
      root.frontend.metadata_verified === true && owner.frontend.metadata_verified === true &&
      root.frontend.revision === owner.frontend.revision, 'BUILD_MISMATCH')
    // Capture the application's existing, visible build identifier. Metadata
    // equality above establishes identity but does not prove on-screen display.
    scope.stage = 'build-visible'
    // Stay in the authenticated console. A document load here spends another
    // auth refresh after the required owner reload above.
    const navigation = root.page.getByRole('navigation', { name: root.label('Personal console navigation'), exact: true })
    await navigation.getByRole('button', { name: root.label('Admin_nav'), exact: true }).click()
    await root.page.getByRole('menuitem', { name: root.label('System status'), exact: true }).click()
    await root.page.waitForURL(url => url.origin === root.origin && url.pathname === '/system-info')
    await root.page.locator('[data-testid="runtime-build-revision"]').waitFor({ state: 'visible' })
    const visibleBuild = await bounded(scope, () => root.page.evaluate(() => {
      const element = document.querySelector('[data-testid="runtime-build-revision"]')
      const rect = element?.getBoundingClientRect()
      return { revision: element?.textContent?.trim(), visible: Boolean(rect && rect.width > 0 && rect.height > 0 &&
        rect.left >= 0 && rect.right <= innerWidth && rect.top >= 0 && rect.bottom <= innerHeight &&
        element.scrollWidth <= element.clientWidth) }
    }))
    requireThat(visibleBuild?.visible === true && visibleBuild.revision === root.frontend.revision, 'BUILD_MISMATCH')
    requireThat(root.errors === 0 && owner.errors === 0, 'RUNTIME_ERROR')
    // Other Root cards contain operational metadata and raw API errors. Keep
    // the evidence confined to this existing public build card.
    const buildCard = root.page.locator('[data-slot="card"]:has([data-testid="runtime-build-revision"])')
    await capture(root, options, 'runtime-build', screenshots, buildCard)
    requireThat(root.errors === 0 && owner.errors === 0, 'RUNTIME_ERROR')
    checks.push({ name: 'browser reload preserves finite Key and ordinary-owner counters without relay replay', ok: true, remainingQuota: quota - usage, usedQuota: usage })
    return { passed: true, sha: options.sha, writer, checks, screenshots, frontend: {
      revision: root.frontend.revision,
      roles: [root.frontend.role, owner.frontend.role],
      role_revisions: { Root: root.frontend.revision, owner: owner.frontend.revision },
      form_verified: true,
      metadata_verified: true,
      runtime_errors: root.errors + owner.errors,
    } }
  })
}
