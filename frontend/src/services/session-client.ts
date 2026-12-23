import ky, { HTTPError, type NormalizedOptions } from 'ky'

import {
  ERROR_ACCOUNT_DISABLED,
  ERROR_ACCOUNT_NOT_ACTIVATED,
  ERROR_TOKEN_EXPIRED,
  ERROR_TOKEN_INVALID,
  ERROR_USER_BANNED,
  ERROR_USER_PENDING_APPROVAL,
} from './error_code.ts'

const terminalCodes = new Set<number>([
  ERROR_TOKEN_EXPIRED,
  ERROR_TOKEN_INVALID,
  ERROR_ACCOUNT_NOT_ACTIVATED,
  ERROR_ACCOUNT_DISABLED,
  ERROR_USER_BANNED,
  ERROR_USER_PENDING_APPROVAL,
])

interface SessionOptions {
  prefixUrl: string
  getCredentials: () => {
    accessToken: string | null
    refreshToken: string | null
    generation?: object
  }
  saveTokens: (
    access: string,
    refresh: string,
    generation?: object,
    originalRefresh?: string
  ) => void | Promise<void>
  onInvalid: (
    error: HTTPError,
    owner?: object,
    expectedAccess?: string | null
  ) => void | Promise<void>
  fetch?: typeof fetch
  timeout?: number
}

// One refresh serves concurrent expired requests. Each original request is replayed
// at most once; transport failures leave the stored session available for retry.
export function createSessionClient(settings: SessionOptions) {
  const basic = ky.create({
    prefixUrl: settings.prefixUrl,
    retry: 0,
    timeout: settings.timeout ?? 10000,
    ...(settings.fetch ? { fetch: settings.fetch } : {}),
  })
  // Other APIs reuse UserBanned for job-only restrictions. Those do not revoke
  // platform login; only the session check/refresh can establish a platform ban.
  const rejectsSession = (code: number | undefined, request: Request) =>
    terminalCodes.has(code ?? 0) &&
    (code !== ERROR_USER_BANNED || /\/auth\/check$/.test(new URL(request.url).pathname))
  interface Session {
    access: string | null
    refresh: string | null
    generation: object | undefined
    refreshing?: Promise<string>
  }
  let session: Session | undefined
  const currentSession = () => {
    const { accessToken: access, refreshToken: refresh, generation } = settings.getCredentials()
    if (
      !session ||
      session.generation !== generation ||
      (!generation && (session.access !== access || session.refresh !== refresh))
    )
      session = { access, refresh, generation }
    else {
      session.access = access
      session.refresh = refresh
    }
    return session
  }
  const isCurrent = (owner: Session) => {
    if (currentSession() === owner) return true
    if (owner.generation) throw new DOMException('Authentication session changed', 'AbortError')
    return false
  }
  const requestSessions = new WeakMap<NormalizedOptions, Session>()
  const notify = (error: HTTPError, data: unknown, owner: Session) => {
    Object.assign(error, { data })
    return settings.onInvalid(error, owner.generation, owner.access)
  }
  const refresh = (request: Request, options: NormalizedOptions, owner: Session) => {
    if (!owner.refreshing) {
      owner.refreshing = (async () => {
        const original = owner.refresh
        if (!original) {
          const error = new HTTPError(
            new Response(JSON.stringify({ code: ERROR_TOKEN_INVALID }), { status: 401 }),
            request,
            options
          )
          await notify(error, { code: ERROR_TOKEN_INVALID }, owner)
          throw error
        }
        try {
          const response = await basic
            .post('auth/refresh', { json: { refreshToken: original } })
            .json<{ data: { accessToken: string; refreshToken: string } }>()
          if (!response.data?.accessToken || !response.data.refreshToken)
            throw new Error('Incomplete session response')
          // A logout or a newer login while refreshing must not restore the old session.
          if (!isCurrent(owner)) throw new Error('Session changed during renewal')
          await settings.saveTokens(
            response.data.accessToken,
            response.data.refreshToken,
            owner.generation,
            original
          )
          const saved = settings.getCredentials()
          if (owner.generation && saved.generation !== owner.generation)
            throw new DOMException('Authentication session changed', 'AbortError')
          owner.access = saved.accessToken
          owner.refresh = saved.refreshToken
          if (!owner.access) throw new DOMException('Authentication session changed', 'AbortError')
          return owner.access
        } catch (error) {
          const stillCurrent = isCurrent(owner)
          if (error instanceof HTTPError && stillCurrent) {
            const data = await error.response
              .clone()
              .json()
              .catch(() => undefined)
            if (
              isCurrent(owner) &&
              original === settings.getCredentials().refreshToken &&
              (error.response.status === 401 || terminalCodes.has(data?.code))
            )
              await notify(error, data, owner)
          }
          throw error
        }
      })().finally(() => {
        owner.refreshing = undefined
      })
    }
    return owner.refreshing
  }
  const client = basic.extend({
    hooks: {
      beforeRequest: [
        (request, options) => {
          const owner = currentSession()
          requestSessions.set(options, owner)
          const token = owner.access
          if (token) request.headers.set('Authorization', `Bearer ${token}`)
        },
      ],
      afterResponse: [
        async (request, options, response) => {
          const owner = requestSessions.get(options)
          // Ky passes a clone to afterResponse. Drop this branch immediately and
          // let Ky return the original, or an unbounded stream queues a second copy.
          if (response.ok) {
            void response.body?.cancel().catch(() => {})
            if (owner?.generation) isCurrent(owner)
            return
          }
          if (owner?.generation) isCurrent(owner)
          if (/\/auth\/(login|signup|mode|refresh)$/.test(new URL(request.url).pathname))
            return response
          const data = await response
            .clone()
            .json()
            .catch(() => undefined)
          const sentToken = request.headers.get('Authorization')
          // Only this client's renewal may keep a request in the same session.
          // Login, logout, account switches and external token changes end it.
          if (!owner || !isCurrent(owner)) return response
          if (response.status === 401 && data?.code === ERROR_TOKEN_EXPIRED) {
            request.signal.throwIfAborted()
            // A late response using the previous access token can reuse an already renewed one.
            const current = settings.getCredentials().accessToken
            const token =
              current && sentToken !== `Bearer ${current}`
                ? current
                : await refresh(request, options, owner)
            if (!isCurrent(owner)) return response
            request.signal.throwIfAborted()
            request.headers.set('Authorization', `Bearer ${token}`)
            const retried = await basic(request, {
              ...options,
              prefixUrl: undefined,
              hooks: {
                beforeRequest: [
                  (replay) => {
                    if (owner.generation) isCurrent(owner)
                    replay.signal.throwIfAborted()
                  },
                ],
              },
              headers: request.headers,
              throwHttpErrors: false,
            }).finally(() => {
              if (owner.generation) isCurrent(owner)
            })
            if (!retried.ok) {
              const failure = await retried
                .clone()
                .json()
                .catch(() => undefined)
              if (
                isCurrent(owner) &&
                rejectsSession(failure?.code, request) &&
                owner.access === token
              )
                await notify(new HTTPError(retried, request, options), failure, owner)
            }
            return retried
          }
          if (
            rejectsSession(data?.code, request) &&
            sentToken === `Bearer ${settings.getCredentials().accessToken}`
          )
            await notify(new HTTPError(response, request, options), data, owner)
          return response
        },
      ],
    },
  })
  return Object.assign(client, {
    // WebSockets and progress-aware XHRs cannot use the normal response hooks.
    // Validate through those hooks first, then start with the same session's token.
    async withAccessToken<T>(start: (token: string) => T, options?: { signal?: AbortSignal }) {
      const owner = currentSession()
      const response = await client.get('auth/check', options).json<{ data: unknown }>()
      options?.signal?.throwIfAborted()
      if (!isCurrent(owner)) throw new Error('Session changed before starting request')
      if (!response.data || !owner.access) throw new Error('No authenticated session available')
      return start(owner.access)
    },
  })
}
