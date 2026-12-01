import ky, { HTTPError } from 'ky'
import assert from 'node:assert/strict'
import { EventEmitter, once } from 'node:events'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import ts from 'typescript'

const accessKey = 'fixture-access'
const refreshKey = 'fixture-refresh'
const expired = 40101
const tokenKeys = { ACCESS_TOKEN_KEY: accessKey, REFRESH_TOKEN_KEY: refreshKey }
const portal = 'https://crater-fixture.invalid'

function loadModule(path, imports, globals) {
  const source = readFileSync(new URL(`../src/${path}`, import.meta.url), 'utf8')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  })
  const module = { exports: {} }
  new Function(
    'require',
    'module',
    'exports',
    'localStorage',
    'sessionStorage',
    'window',
    'globalThis',
    outputText
  )(
    (name) => {
      if (!(name in imports)) throw new Error('Unexpected test dependency: ' + name)
      return imports[name]
    },
    module,
    module.exports,
    globals.localStorage,
    globals.sessionStorage,
    globals.window,
    { fetch: globals.fetch }
  )
  return module.exports
}

async function createFixture({ legacy = false } = {}) {
  const stored = new Map()
  const events = new EventEmitter()
  const requests = []
  const windowEvents = new EventTarget()
  const window = {
    addEventListener: windowEvents.addEventListener.bind(windowEvents),
    removeEventListener: windowEvents.removeEventListener.bind(windowEvents),
    dispatchEvent: windowEvents.dispatchEvent.bind(windowEvents),
    location: {
      href: portal + '/portal',
      pathname: '/portal',
      reloads: 0,
      reload() {
        this.reloads++
      },
      assign(path) {
        this.href = path
        this.pathname = path
      },
    },
  }
  const localStorage = {
    getItem: (key) => stored.get(key) ?? null,
    setItem: (key, value) => stored.set(key, value),
    removeItem: (key) => stored.delete(key),
  }
  const fetch = async (request) =>
    new Promise((resolve) => {
      // Ky still creates requests and invokes the production hooks; only network I/O is replaced.
      const { origin, pathname } = new URL(request.url)
      assert.equal(origin, portal)
      // Consume the request body as fetch would, allowing Ky to cancel the unused clone.
      const body = request.text()
      requests.push({
        pathname,
        method: request.method,
        authorization: request.headers.get('Authorization'),
        readBody: async () => JSON.parse(await body),
        respond: (data, status = 200) => resolve(Response.json(data, { status })),
      })
      events.emit('request')
    })

  const sessionStorage = { setItem() {} }
  const globals = { localStorage, sessionStorage, window, fetch }
  let lock = Promise.resolve()
  const withAuthStorageLock = (update) => {
    events.emit('auth-write-queued')
    const result = lock.then(update)
    lock = result.catch(() => {})
    return result
  }
  const sessionImports = {
    '@/utils/store': tokenKeys,
    './auth-storage-lock': { withAuthStorageLock },
  }
  const session = loadModule('services/auth-session.ts', sessionImports, globals)
  const fixtureKy = (input, options) => ky(input, { fetch, ...options })
  fixtureKy.create = (options) => ky.create({ fetch, ...options })
  const codes = loadModule('services/error_code.ts', {}, globals)
  const sessionClient = loadModule(
    'services/session-client.ts',
    { ky: { default: fixtureKy, HTTPError }, './error_code.ts': codes },
    globals
  )
  const client = loadModule(
    'services/client.ts',
    {
      jotai: { getDefaultStore: () => ({ get: () => portal }) },
      ky: { default: fixtureKy, HTTPError },
      sonner: { toast: { error() {} } },
      '@/utils/loglevel': { logger: { error() {} } },
      '@/utils/store': tokenKeys,
      '@/utils/store/config': { configAPIBaseAtom: {} },
      '@/utils/toast': { showErrorToast() {} },
      './auth-errors': { getAuthErrorMessage: () => 'Authentication failed' },
      './auth-session': session,
      './session-client': sessionClient,
      './error_code': codes,
      './error_code_legacy': {},
    },
    globals
  )
  const auth = loadModule(
    'services/api/auth.ts',
    {
      '@/services/client': client,
      '@/services/auth-session': session,
      '../error_code': { OK: 0 },
    },
    globals
  )

  if (legacy) {
    localStorage.setItem(accessKey, 'A-access')
    localStorage.setItem(refreshKey, 'A-refresh')
  } else {
    await session.replaceAuthSession('A-access', 'A-refresh')
  }
  return {
    client: client.apiClient,
    auth,
    session,
    otherTab: loadModule('services/auth-session.ts', sessionImports, globals),
    localStorage,
    window,
    requests,
    holdAuthWrites() {
      let release
      const hold = new Promise((resolve) => {
        release = resolve
      })
      lock = lock.then(() => hold)
      return { release, nextWriter: once(events, 'auth-write-queued') }
    },
    async next(pathname) {
      for (;;) {
        const request = requests.find((entry) => entry.pathname === pathname && !entry.taken)
        if (request) {
          request.taken = true
          return request
        }
        await once(events, 'request')
      }
    },
    async respond(pathname, data, status) {
      const request = await this.next(pathname)
      request.respond(data, status)
      return request
    },
  }
}

const expiredResponse = { code: expired }
const tokens = (scope) => ({ accessToken: scope + '-access', refreshToken: scope + '-refresh' })
const switchResponse = (queue) => ({ code: 0, data: { ...tokens(queue), context: { queue } } })
const settled = (request) => request.catch((error) => error)
const verify = (description, fn) => test(description, { timeout: 5000 }, fn)

verify('late expiry of a write without an AbortSignal cannot use the new account', async () => {
  const f = await createFixture()
  const original = settled(f.client.post('fixture-write'))
  const sent = await f.next('/api/fixture-write')
  assert.equal(sent.authorization, 'Bearer A-access')

  const applied = []
  const switching = f.auth.apiQueueSwitch('B', (context) => applied.push(context.queue))
  await f.respond('/api/v1/auth/switch', switchResponse('B'))
  await switching
  sent.respond(expiredResponse, 401)

  assert.equal((await original).name, 'AbortError')
  assert.deepEqual(applied, ['B'])
  assert.equal(f.requests.length, 2)
  assert.equal(JSON.parse(f.localStorage.getItem('crater-auth-session')).accessToken, 'B-access')
  assert.equal(f.window.location.href, portal + '/portal')
})

verify(
  'two concurrent expired requests share one refresh and replay with the rotated token',
  async () => {
    const f = await createFixture()
    const results = [f.client.get('one').json(), f.client.get('two').json()]
    await f.respond('/api/one', expiredResponse, 401)
    await f.respond('/api/two', expiredResponse, 401)
    const refresh = await f.next('/api/auth/refresh')
    assert.deepEqual(await refresh.readBody(), { refreshToken: 'A-refresh' })
    refresh.respond({ data: tokens('A-renewed') })

    for (const path of ['/api/one', '/api/two']) {
      const replay = await f.respond(path, { ok: true })
      assert.equal(replay.authorization, 'Bearer A-renewed-access')
    }
    assert.deepEqual(await Promise.all(results), [{ ok: true }, { ok: true }])
    assert.equal(f.requests.filter((r) => r.pathname === '/api/auth/refresh').length, 1)
    assert.equal(
      JSON.parse(f.localStorage.getItem('crater-auth-session')).refreshToken,
      'A-renewed-refresh'
    )
  }
)

verify('a late expiry in the same session reuses an already rotated token', async () => {
  const f = await createFixture()
  const first = f.client.get('first')
  const late = f.client.get('late')
  const lateRequest = await f.next('/api/late')
  const session = f.session.getAuthSession()
  assert.deepEqual(Object.keys(session), [])
  await f.respond('/api/first', expiredResponse, 401)
  await f.respond('/api/auth/refresh', { data: tokens('A-renewed') })
  await f.respond('/api/first', { ok: true })
  await first

  lateRequest.respond(expiredResponse, 401)
  const replay = await f.respond('/api/late', { ok: true })
  assert.equal(replay.authorization, 'Bearer A-renewed-access')
  await late
  assert.equal(f.session.getAuthSession(), session)
  assert.equal(f.requests.filter((r) => r.pathname === '/api/auth/refresh').length, 1)
})

verify('refreshes are isolated and a late A refresh cannot overwrite B', async () => {
  const f = await createFixture()
  const old = settled(f.client.get('A-list'))
  const waiter = settled(f.client.get('A-other'))
  await f.respond('/api/A-list', expiredResponse, 401)
  const aRefresh = await f.next('/api/auth/refresh')
  await f.respond('/api/A-other', expiredResponse, 401)

  await f.session.replaceAuthSession('B-access', 'B-refresh')
  const current = f.client.get('B-list')
  await f.respond('/api/B-list', expiredResponse, 401)
  const bRefresh = await f.next('/api/auth/refresh')
  assert.deepEqual(await bRefresh.readBody(), { refreshToken: 'B-refresh' })
  bRefresh.respond({ data: tokens('B-renewed') })
  const bReplay = await f.respond('/api/B-list', { ok: true })
  assert.equal(bReplay.authorization, 'Bearer B-renewed-access')
  await current

  aRefresh.respond({ data: tokens('A-renewed') })
  assert.equal((await old).name, 'AbortError')
  assert.equal((await waiter).name, 'AbortError')
  assert.equal(
    JSON.parse(f.localStorage.getItem('crater-auth-session')).accessToken,
    'B-renewed-access'
  )
  assert.equal(f.requests.filter((r) => r.pathname.startsWith('/api/A-')).length, 2)
  assert.equal(f.window.location.href, portal + '/portal')
})

for (const stale of [false, true]) {
  verify(
    stale ? 'stale refresh failure cannot redirect B' : 'active refresh failure redirects to login',
    async () => {
      const f = await createFixture()
      const result = settled(f.client.get('protected'))
      await f.respond('/api/protected', expiredResponse, 401)
      const refresh = await f.next('/api/auth/refresh')
      if (stale) await f.session.replaceAuthSession('B-access', 'B-refresh')
      refresh.respond({ code: 40100 }, 401)
      const error = await result
      if (stale) {
        assert.equal(error.name, 'AbortError')
        assert.equal(f.window.location.href, portal + '/portal')
      } else {
        assert.equal(error.response.status, 401)
        assert.equal(f.window.location.href, '/auth')
      }
    }
  )
}

verify('a replay that also returns expiry is not replayed again', async () => {
  const f = await createFixture()
  const result = settled(f.client.delete('write-once'))
  await f.respond('/api/write-once', expiredResponse, 401)
  await f.respond('/api/auth/refresh', { data: tokens('A-renewed') })
  const replay = await f.respond('/api/write-once', expiredResponse, 401)
  assert.equal(replay.method, 'DELETE')
  assert.equal((await result).response.status, 401)
  assert.equal(f.requests.length, 3)
})

verify('a replay response from A cannot report an auth error into B after switching', async () => {
  const f = await createFixture()
  const result = settled(f.client.delete('pending-replay'))
  await f.respond('/api/pending-replay', expiredResponse, 401)
  await f.respond('/api/auth/refresh', { data: tokens('A-renewed') })
  const replay = await f.next('/api/pending-replay')
  assert.equal(replay.authorization, 'Bearer A-renewed-access')
  await f.session.replaceAuthSession('B-access', 'B-refresh')
  replay.respond(expiredResponse, 401)
  assert.equal((await result).name, 'AbortError')
  assert.equal(JSON.parse(f.localStorage.getItem('crater-auth-session')).accessToken, 'B-access')
  assert.equal(f.window.location.href, portal + '/portal')
})

for (const relogin of [false, true]) {
  verify(
    relogin
      ? 'pending switch cannot overwrite a new login with identical token strings'
      : 'pending switch cannot restore a logged-out session',
    async () => {
      const f = await createFixture()
      const switching = f.auth.apiQueueSwitch('B', () => assert.fail('stale switch applied'))
      const request = await f.next('/api/v1/auth/switch')
      await f.session.clearAuthSession()
      if (relogin) await f.session.replaceAuthSession('A-access', 'A-refresh')
      request.respond(switchResponse('B'))
      await switching
      assert.equal(
        JSON.parse(f.localStorage.getItem('crater-auth-session')).accessToken,
        relogin ? 'A-access' : null
      )
      assert.equal(
        JSON.parse(f.localStorage.getItem('crater-auth-session')).refreshToken,
        relogin ? 'A-refresh' : null
      )
    }
  )
}

for (const olderFirst of [true, false]) {
  verify(
    `only the newest switch applies when the older result returns ${olderFirst ? 'first' : 'last'}`,
    async () => {
      const f = await createFixture()
      const applied = []
      const apply = (context) => applied.push(context.queue)
      const earlier = f.auth.apiQueueSwitch('B', apply)
      const earlierRequest = await f.next('/api/v1/auth/switch')
      const latest = f.auth.apiQueueSwitch('C', apply)
      const latestRequest = await f.next('/api/v1/auth/switch')
      if (olderFirst) {
        earlierRequest.respond(switchResponse('B'))
        await earlier
        assert.deepEqual(applied, [])
        assert.equal(
          JSON.parse(f.localStorage.getItem('crater-auth-session')).accessToken,
          'A-access'
        )
      }
      latestRequest.respond(switchResponse('C'))
      await latest
      if (!olderFirst) {
        earlierRequest.respond(switchResponse('B'))
        await earlier
      }
      assert.deepEqual(applied, ['C'])
      assert.equal(
        JSON.parse(f.localStorage.getItem('crater-auth-session')).accessToken,
        'C-access'
      )
    }
  )
}

verify('a failed current switch leaves credentials and context untouched', async () => {
  const f = await createFixture()
  const result = assert.rejects(
    f.auth.apiQueueSwitch('B', () => assert.fail('failed switch applied')),
    /switch denied/
  )
  await f.respond('/api/v1/auth/switch', { code: 987, msg: 'switch denied' })
  await result
  assert.equal(JSON.parse(f.localStorage.getItem('crater-auth-session')).accessToken, 'A-access')
  assert.equal(JSON.parse(f.localStorage.getItem('crater-auth-session')).refreshToken, 'A-refresh')
})

verify('a default-account switch can commit after a same-session token rotation', async () => {
  const f = await createFixture()
  const applied = []
  const switching = f.auth.apiQueueSwitch('default', (context) => applied.push(context.queue))
  const request = await f.next('/api/v1/auth/switch')
  assert.deepEqual(await request.readBody(), { queue: 'default' })
  const expiredRequest = f.client.get('protected')
  await f.respond('/api/protected', expiredResponse, 401)
  await f.respond('/api/auth/refresh', { data: tokens('A-renewed') })
  await f.respond('/api/protected', { ok: true })
  await expiredRequest

  request.respond(switchResponse('default'))
  await switching
  assert.deepEqual(applied, ['default'])
  assert.equal(
    JSON.parse(f.localStorage.getItem('crater-auth-session')).accessToken,
    'default-access'
  )
})

verify(
  'a verified document never adopts a replacement session before storage events arrive',
  async () => {
    const f = await createFixture()
    const stop = f.session.observeAuthDocument()
    const initial = f.client.get('session-status')
    await f.respond('/api/session-status', { ok: true })
    await initial
    await f.otherTab.replaceAuthSession('B-access', 'B-refresh')
    await assert.rejects(f.client.get('session-status'), { name: 'AbortError' })
    await f.otherTab.replaceAuthSession('A-access', 'A-refresh')
    await assert.rejects(f.client.get('session-status'), { name: 'AbortError' })
    assert.equal(f.requests.length, 1)
    f.window.dispatchEvent(new Event('pageshow'))
    assert.equal(f.window.location.reloads, 1)
    stop()
  }
)

verify('a local account change retires the old document before navigation completes', async () => {
  const f = await createFixture()
  f.session.observeAuthDocument()
  const switching = f.auth.apiQueueSwitch('second', () => {})
  await f.respond('/api/v1/auth/switch', switchResponse('second'))
  await switching
  assert.equal(f.window.location.reloads, 1)
  await assert.rejects(f.client.get('session-status'), { name: 'AbortError' })
  assert.equal(f.requests.length, 1)
})

verify('a document keeps its owner during its own credential renewal', async () => {
  const f = await createFixture()
  f.session.observeAuthDocument()
  const request = f.client.get('session-status')
  await f.respond('/api/session-status', expiredResponse, 401)
  await f.respond('/api/auth/refresh', { data: tokens('A-renewed') })
  const retry = await f.respond('/api/session-status', { ok: true })
  assert.equal(retry.authorization, 'Bearer A-renewed-access')
  await request
  assert.equal(f.window.location.reloads, 0)
})

verify('concurrent same-session renewals publish one complete pair to both documents', async () => {
  const f = await createFixture()
  f.session.observeAuthDocument()
  const left = f.session.getAuthSession()
  const right = f.otherTab.getAuthSession()
  await Promise.all([
    f.session.rotateAuthSession(left, 'A-refresh', 'first-access', 'first-refresh'),
    f.otherTab.rotateAuthSession(right, 'A-refresh', 'second-access', 'second-refresh'),
  ])
  for (const tab of [f.session, f.otherTab]) {
    assert.equal(tab.getAuthTokens().accessToken, 'first-access')
    assert.equal(tab.getAuthTokens().refreshToken, 'first-refresh')
  }
  assert.equal(f.session.getAuthSession(), left)
  assert.equal(f.otherTab.getAuthSession(), right)
  f.window.dispatchEvent(new Event('pageshow'))
  assert.equal(f.window.location.reloads, 0)
})

verify(
  'queued renewals and logout notifications cannot overwrite a replacement owner',
  async () => {
    const f = await createFixture()
    const old = f.session.getAuthSession()
    const [replacement, refresh, clear] = await Promise.allSettled([
      f.otherTab.replaceAuthSession('B-access', 'B-refresh'),
      f.session.rotateAuthSession(old, 'A-refresh', 'renewed', 'renewed-refresh'),
      f.session.clearAuthSession(old, 'A-access'),
    ])
    assert.equal(replacement.status, 'fulfilled')
    assert.equal(refresh.reason.name, 'AbortError')
    assert.equal(clear.reason.name, 'AbortError')
    assert.equal(f.otherTab.getAuthTokens().accessToken, 'B-access')
    await f.otherTab.clearAuthSession()
    f.localStorage.setItem(accessKey, 'obsolete-access')
    f.localStorage.setItem(refreshKey, 'obsolete-refresh')
    assert.equal(f.otherTab.getAuthTokens().accessToken, null)
    assert.equal(f.otherTab.getAuthTokens().refreshToken, null)
  }
)

verify(
  'legacy startup exchanges only its refresh credential, then rechecks the new document',
  async () => {
    const f = await createFixture({ legacy: true })
    f.session.observeAuthDocument()
    const first = settled(f.auth.restoreAuthSession())
    const doubleMount = settled(f.auth.restoreAuthSession())
    const renewal = await f.next('/api/auth/refresh')
    assert.equal(renewal.authorization, null)
    assert.deepEqual(await renewal.readBody(), { refreshToken: 'A-refresh' })
    renewal.respond({ data: tokens('renewed') })
    assert.equal((await first).name, 'AbortError')
    assert.equal((await doubleMount).name, 'AbortError')
    assert.equal(f.requests.length, 1)
    assert.equal(f.window.location.reloads, 1)
    assert.equal(f.localStorage.getItem(accessKey), null)
    assert.equal(f.localStorage.getItem(refreshKey), null)
    assert.equal(f.otherTab.getAuthTokens().accessToken, 'renewed-access')
  }
)

verify('a corrupt current record fails closed without reading legacy credentials', async () => {
  const f = await createFixture({ legacy: true })
  for (const raw of ['null', '{', '{}', '{"generation":"partial","accessToken":"existing"}']) {
    f.localStorage.setItem('crater-auth-session', raw)
    assert.equal(f.session.getAuthTokens().accessToken, null)
    assert.equal(f.session.getAuthTokens().refreshToken, null)
  }
})

verify(
  'a newer queue selection supersedes an older response waiting for the storage transaction',
  async () => {
    const f = await createFixture()
    const held = f.holdAuthWrites()
    const applied = []
    const apply = (context) => applied.push(context.queue)
    const earlier = f.auth.apiQueueSwitch('earlier', apply)
    await f.respond('/api/v1/auth/switch', switchResponse('earlier'))
    await held.nextWriter
    const later = f.auth.apiQueueSwitch('later', apply)
    await f.respond('/api/v1/auth/switch', switchResponse('later'))
    held.release()
    await Promise.all([earlier, later])
    assert.deepEqual(applied, ['later'])
    assert.equal(f.session.getAuthTokens().accessToken, 'later-access')
  }
)
