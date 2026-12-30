// Copyright 2026 The Crater Project Team, RAIDS-Lab
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import ts from 'typescript'

const source = readFileSync(new URL('../src/routes/admin/route.tsx', import.meta.url), 'utf8')
const { outputText } = ts.transpileModule(source, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX },
})

function adminGuard() {
  let route
  const runtime = {
    '@tanstack/react-router': {
      createFileRoute: () => (options) => {
        route = options
        return options
      },
      redirect: (options) => ({ isRedirect: true, ...options }),
    },
    '@/services/api/auth': {
      Role: { Guest: 1, User: 2, Admin: 3 },
    },
  }
  const inert = new Proxy({}, { get: (_, key) => key })
  new Function('exports', 'require', outputText)({}, (name) => runtime[name] ?? inert)
  assert.ok(route, 'the admin route should register its configuration')

  return (auth, href = '/admin/users') => {
    try {
      route.beforeLoad({ context: { auth }, location: { href } })
      return { redirected: false }
    } catch (error) {
      if (!error?.isRedirect) throw error
      return { redirected: true, ...error }
    }
  }
}

test('unauthenticated visitors still enter login with their destination', () => {
  const href = '/admin/users?tab=all'
  assert.deepEqual(adminGuard()({ isAuthenticated: false }, href), {
    redirected: true,
    isRedirect: true,
    to: '/auth',
    search: { redirect: href, token: '' },
  })
})

test('authenticated non-admins go to the portal instead of the login page', () => {
  const result = adminGuard()({
    isAuthenticated: true,
    context: { rolePlatform: 2 },
  })
  assert.equal(result.redirected, true)
  assert.equal(result.to, '/portal')
  assert.equal(result.replace, true)
})

test('an authenticated session without a role is treated as non-admin', () => {
  const result = adminGuard()({ isAuthenticated: true })
  assert.equal(result.redirected, true)
  assert.equal(result.to, '/portal')
})

test('administrators can continue to the admin layout', () => {
  assert.deepEqual(
    adminGuard()({
      isAuthenticated: true,
      context: { rolePlatform: 3 },
    }),
    { redirected: false }
  )
})
