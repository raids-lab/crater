import { HTTPError } from 'ky'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'

import { beginCAS, consumeCAS } from '../src/services/auth-cas.ts'
import { usernameSchema } from '../src/services/auth-username.ts'

test('login and signup usernames retain the platform naming restrictions', () => {
  for (const username of ['ab', 'fengjq29', 'alice-01', 'a'.repeat(20)]) {
    assert.equal(usernameSchema.safeParse(username).success, true, username)
  }
  for (const username of [
    '',
    'a',
    'Alice',
    'alice_01',
    'alice.01',
    '1alice',
    '-alice',
    'alice-',
    'a'.repeat(21),
  ]) {
    assert.equal(usernameSchema.safeParse(username).success, false, username)
  }
})

function loginHarness(check, loginError) {
  const storage = new Map()
  const state = new Map()
  const response = {
    code: 0,
    msg: '',
    data: { accessToken: 'access', refreshToken: 'refresh', user: {}, context: {} },
  }
  const store = {
    ACCESS_TOKEN_KEY: 'access',
    REFRESH_TOKEN_KEY: 'refresh',
    atomUserInfo: 'user',
    atomUserContext: 'context',
    atomBackendVersion: 'version',
    globalLastView: 'lastView',
    useResetStore: () => ({ resetAll() {} }),
  }
  const localStorage = {
    getItem: (key) => storage.get(key) ?? null,
    setItem: (key, value) => storage.set(key, value),
    removeItem: (key) => storage.delete(key),
  }
  const sessionSource = readFileSync(
    new URL('../src/services/auth-session.ts', import.meta.url),
    'utf8'
  )
  const authSession = {}
  runInNewContext(
    ts.transpileModule(sessionSource, {
      compilerOptions: { module: ts.ModuleKind.CommonJS },
    }).outputText,
    {
      exports: authSession,
      require: (name) =>
        name === './auth-storage-lock' ? { withAuthStorageLock: async (fn) => fn() } : store,
      localStorage,
      DOMException,
      crypto,
    }
  )
  const modules = {
    '@tanstack/react-query': { useQueryClient: () => ({ clear() {} }) },
    jotai: {
      useAtom: (key) => [state.get(key), (value) => state.set(key, value)],
      useSetAtom: (key) => (value) => state.set(key, value),
    },
    react: {
      createContext: () => ({ Provider: 'Provider' }),
      useEffect() {},
      useState: () => [false, (value) => state.set('authenticated', value)],
    },
    'react/jsx-runtime': { jsx: (_, props) => props },
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    sonner: { toast: { success() {}, error() {} } },
    '@/components/placeholder/loading-spinner': {},
    '@/services/api/auth': {
      apiLogin: async () => {
        if (loginError) throw loginError
        return response
      },
      apiCheckToken: async () => {
        assert.equal(authSession.getAuthTokens().accessToken, 'access')
        assert.equal(authSession.getAuthTokens().refreshToken, 'refresh')
        return check()
      },
    },
    '@/services/auth-errors': {},
    '@/services/auth-session': authSession,
    '@/utils/loglevel': {},
    '@/utils/store': store,
  }
  const source = readFileSync(new URL('../src/hooks/use-auth.tsx', import.meta.url), 'utf8')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX },
  })
  const exports = {}
  runInNewContext(outputText, {
    exports,
    require: (name) => {
      assert.ok(name in modules, `Unexpected dependency: ${name}`)
      return modules[name]
    },
    localStorage,
  })
  return {
    ...exports.AuthProvider({ children: null }).value,
    storage,
    state,
    getTokens: authSession.getAuthTokens,
  }
}

test('pending approval never stores credentials or starts an authenticated session', async () => {
  const request = new Request('https://example.invalid/api/auth/login')
  const error = new HTTPError(new Response('', { status: 403 }), request, {})
  error.data = { code: 40308, msg: 'Account created. Awaiting administrator approval.' }
  const h = loginHarness(
    () => assert.fail('pending account performed an authenticated check'),
    error
  )
  await assert.rejects(h.login({ auth: 'ldap' }), (result) => result === error)
  assert.equal(h.getTokens().accessToken, null)
  assert.equal(h.getTokens().refreshToken, null)
  assert.equal(h.isAuthenticated, false)
  assert.equal(h.state.get('user'), undefined)
  assert.equal(h.state.get('context'), undefined)
})

test('login obtains metadata from auth/check using the newly saved tokens', async () => {
  let checks = 0
  const metadata = {
    user: { nickname: 'Alice' },
    context: { space: 'home' },
    version: { appVersion: 'test' },
  }
  const h = loginHarness(async () => {
    checks++
    return { data: metadata }
  })
  const result = await h.login({ auth: 'ldap' })
  assert.equal(checks, 1)
  assert.equal(h.state.get('version'), metadata.version)
  assert.equal(h.state.get('context'), metadata.context)
  assert.equal(h.state.get('user').space, 'home')
  assert.equal(h.state.get('authenticated'), true)
  assert.equal(result.data.user, metadata.user)
  assert.equal('version' in result.data, false)
})

test('failed or empty post-login checks do not leave a partial authenticated session', async () => {
  for (const check of [
    async () => {
      throw new TypeError('offline')
    },
    async () => ({ data: undefined }),
  ]) {
    const h = loginHarness(check)
    await assert.rejects(h.login({ auth: 'ldap' }))
    assert.deepEqual([...h.storage.keys()], ['crater-auth-session'])
    assert.equal(JSON.parse(h.storage.get('crater-auth-session')).accessToken, null)
    assert.equal(JSON.parse(h.storage.get('crater-auth-session')).refreshToken, null)
    assert.equal(h.state.get('authenticated'), false)
    assert.equal(h.state.get('version'), undefined)
    assert.equal(h.state.get('user'), undefined)
    assert.equal(h.state.get('context'), undefined)
  }
})

test('post-login check cannot restore a session after logout', async () => {
  let startCheck
  let resolveCheck
  const checking = new Promise((resolve) => {
    startCheck = resolve
  })
  const checkResult = new Promise((resolve) => {
    resolveCheck = resolve
  })
  const h = loginHarness(() => {
    startCheck()
    return checkResult
  })
  const login = h.login({ auth: 'ldap' })
  await checking
  await h.logout()
  resolveCheck({ data: { user: {}, context: { space: 'home' }, version: {} } })
  await assert.rejects(login, { name: 'AbortError' })
  assert.deepEqual([...h.storage.keys()], ['crater-auth-session'])
  assert.equal(JSON.parse(h.storage.get('crater-auth-session')).accessToken, null)
  assert.equal(JSON.parse(h.storage.get('crater-auth-session')).refreshToken, null)
  assert.equal(h.state.get('authenticated'), false)
  assert.equal(h.state.get('context'), undefined)
})

test('CAS binds the service to a single tab flow and only resumes local routes', () => {
  const items = new Map()
  const storage = {
    getItem: (key) => items.get(key),
    setItem: (key, value) => items.set(key, value),
    removeItem: (key) => items.delete(key),
  }
  function start(redirect) {
    const login = new URL(
      beginCAS(
        storage,
        {
          serviceURL: 'https://crater.example/auth/',
          loginURL: 'https://id.example/cas/login',
        },
        redirect
      )
    )
    const service = new URL(login.searchParams.get('service'))
    assert.equal(service.pathname, '/auth/')
    const nonce = service.searchParams.get('state')
    assert.match(nonce, /^[0-9a-f]{32}$/)
    return nonce
  }
  const state = start('/portal/jobs')
  assert.equal(consumeCAS(storage, state).redirect, '/portal/jobs')
  assert.equal(consumeCAS(storage, state), undefined)
  assert.equal(consumeCAS(storage, start('//untrusted.example')).redirect, '/portal')
  const device = '/auth/device?code=ABCD-2345'
  assert.equal(consumeCAS(storage, start(device)).redirect, device)
  const previous = start('/')
  start('/')
  assert.equal(consumeCAS(storage, previous), undefined)
  const expired = start('/')
  items.set('cas-login', JSON.stringify({ state: expired, time: 0 }))
  assert.equal(consumeCAS(storage, expired), undefined)
})
