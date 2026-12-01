import { ACCESS_TOKEN_KEY, REFRESH_TOKEN_KEY } from '@/utils/store'

import { withAuthStorageLock } from './auth-storage-lock'

// Only an opaque generation marker may leave the authentication layer.
export type AuthSession = object

interface AuthTokens {
  readonly accessToken: string | null
  readonly refreshToken: string | null
}

interface StoredSession extends AuthTokens {
  generation: string
}

const sessionKey = 'crater-auth-session'
let current: (AuthTokens & { id: AuthSession; generation: string | null }) | undefined
let documentOwner: AuthSession | undefined
let reloadDocument: (() => void) | undefined

function parseSession(raw: string): StoredSession {
  try {
    const value: unknown = JSON.parse(raw)
    if (
      value &&
      typeof value === 'object' &&
      'generation' in value &&
      typeof value.generation === 'string' &&
      value.generation &&
      'accessToken' in value &&
      'refreshToken' in value &&
      ((typeof value.accessToken === 'string' && typeof value.refreshToken === 'string') ||
        (value.accessToken === null && value.refreshToken === null))
    )
      return {
        generation: value.generation,
        accessToken: value.accessToken,
        refreshToken: value.refreshToken,
      }
  } catch {
    // A malformed record must never fall back to potentially stale legacy tokens.
  }
  return { generation: 'invalid', accessToken: null, refreshToken: null }
}

function readSession() {
  const raw = localStorage.getItem(sessionKey)
  const saved: StoredSession | null = raw === null ? null : parseSession(raw)
  const generation = saved?.generation ?? null
  // Before migration only the legacy refresh token is used, to obtain a pair
  // from one server response. Never assemble credentials from two old keys.
  const accessToken = saved?.accessToken ?? null
  const refreshToken = saved ? saved.refreshToken : localStorage.getItem(REFRESH_TOKEN_KEY)
  if (
    !current ||
    current.generation !== generation ||
    current.accessToken !== accessToken ||
    current.refreshToken !== refreshToken
  ) {
    const id = current && generation && current.generation === generation ? current.id : {}
    current = { id, generation, accessToken, refreshToken }
  }
  return current
}

function saveSession(tokens: AuthTokens, generation: string) {
  // Retire the old two-key representation before publishing new credentials.
  // A signed-out record also prevents an older tab from reviving that representation.
  localStorage.removeItem(ACCESS_TOKEN_KEY)
  localStorage.removeItem(REFRESH_TOKEN_KEY)
  localStorage.setItem(sessionKey, JSON.stringify({ ...tokens, generation }))
  return readSession()
}

function newGeneration() {
  return crypto.getRandomValues(new Uint32Array(4)).join('-')
}

// A new document restores the user, queue, cache and pending UI together. The old
// document remains bound to its owner until navigation actually completes.
export function observeAuthDocument() {
  documentOwner ??= getAuthSession()
  let reloading = false
  const checkOwner = () => {
    if (!reloading && getAuthSession() !== documentOwner) {
      reloading = true
      window.location.reload()
    }
  }
  const onStorage = (event: StorageEvent) => {
    if (
      event.storageArea === localStorage &&
      (event.key === null ||
        event.key === sessionKey ||
        event.key === ACCESS_TOKEN_KEY ||
        event.key === REFRESH_TOKEN_KEY)
    ) {
      checkOwner()
    }
  }
  reloadDocument = checkOwner
  window.addEventListener('storage', onStorage)
  window.addEventListener('pageshow', checkOwner)
  checkOwner()
  return () => {
    window.removeEventListener('storage', onStorage)
    window.removeEventListener('pageshow', checkOwner)
    reloadDocument = undefined
  }
}

export function getAuthSession(): AuthSession {
  return readSession().id
}

export function getLegacyRefreshToken() {
  const active = readSession()
  return active.generation === null ? active.refreshToken : null
}

export function getAuthTokens() {
  const active = readSession()
  if (documentOwner && active.id !== documentOwner)
    throw new DOMException('Authentication session changed', 'AbortError')
  return {
    accessToken: active.accessToken,
    refreshToken: active.refreshToken,
    generation: active.id,
  }
}

export function requireAuthSession(session: AuthSession): AuthTokens {
  const active = readSession()
  if (active.id !== session) {
    throw new DOMException('Authentication session changed', 'AbortError')
  }
  return active
}

export async function replaceAuthSession(
  accessToken: string,
  refreshToken: string,
  owner = getAuthSession(),
  stillRequested?: () => boolean
) {
  const changed = await withAuthStorageLock(() => {
    if (stillRequested && !stillRequested()) return false
    const previous = requireAuthSession(owner)
    if (documentOwner) requireAuthSession(documentOwner)
    const next = saveSession({ accessToken, refreshToken }, newGeneration())
    // Only an anonymous page may finish its own login handshake in place.
    if (documentOwner && !previous.accessToken) documentOwner = next.id
    return true
  })
  if (changed) reloadDocument?.()
  return changed
}

export async function clearAuthSession(owner = getAuthSession(), expectedAccess?: string | null) {
  const cleared = await withAuthStorageLock(() => {
    const active = requireAuthSession(owner)
    if (!active.accessToken && !active.refreshToken) return false
    if (expectedAccess !== undefined && expectedAccess !== active.accessToken) return false
    if (documentOwner) requireAuthSession(documentOwner)
    saveSession({ accessToken: null, refreshToken: null }, newGeneration())
    return true
  })
  if (cleared) reloadDocument?.()
  return cleared
}

export async function rotateAuthSession(
  owner: AuthSession,
  originalRefresh: string,
  accessToken: string,
  refreshToken: string
) {
  await withAuthStorageLock(() => {
    requireAuthSession(owner)
    if (documentOwner) requireAuthSession(documentOwner)
    const active = readSession()
    // A peer may have renewed this generation already.
    if (active.refreshToken !== originalRefresh) return
    // Legacy pairs had no atomic ownership record. Start a new document after
    // their first renewal, before any action can replay with migrated credentials.
    saveSession({ accessToken, refreshToken }, active.generation ?? newGeneration())
  })
  reloadDocument?.()
}
