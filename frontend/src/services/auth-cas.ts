// CAS returns to this tab. The ticket is exchanged once and never saved in storage.
const flowKey = 'cas-login'
const maxAge = 10 * 60 * 1000

export function beginCAS(
  storage: Storage,
  sso: { serviceURL: string; loginURL: string },
  redirect?: string
) {
  const state = crypto.randomUUID().replace(/-/g, '')
  // CAS compares the service string with the one used for ticket validation.
  // Preserve the configured URL verbatim, including host case and explicit ports.
  const service = `${sso.serviceURL}?state=${state}`
  const loginURL = new URL(sso.loginURL)
  loginURL.searchParams.set('service', service)
  storage.setItem(flowKey, JSON.stringify({ state, redirect, time: Date.now() }))
  return loginURL.toString()
}

export function consumeCAS(storage: Storage, state?: string) {
  const saved = storage.getItem(flowKey)
  storage.removeItem(flowKey)
  if (!saved || !state) return
  try {
    const flow = JSON.parse(saved)
    const age = Date.now() - flow.time
    if (flow.state !== state || !Number.isFinite(age) || age < 0 || age > maxAge) return
    const path = flow.redirect
    return { redirect: typeof path === 'string' && /^\/(?![/\\])/.test(path) ? path : '/portal' }
  } catch {
    return
  }
}
