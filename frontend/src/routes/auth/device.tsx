import { useMutation } from '@tanstack/react-query'
import { createFileRoute, redirect } from '@tanstack/react-router'
import { Check, KeyRound, Minus, MonitorSmartphone, XCircle } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import { UserAvatar } from '@/components/user/user-avatar'

import { apiV1Post } from '@/services/client'

export const Route = createFileRoute('/auth/device')({
  validateSearch: (search): { code?: string } => ({
    code: typeof search.code === 'string' ? search.code : undefined,
  }),
  beforeLoad: ({ context, location }) => {
    if (!context.auth.isAuthenticated)
      throw redirect({ to: '/auth', search: { redirect: location.href } })
  },
  component: DeviceAuthorization,
})

function DeviceAuthorization() {
  const { code } = Route.useSearch()
  const userCode = code?.toUpperCase().replace('-', '') ?? ''
  return <DeviceRequest key={userCode} userCode={userCode} />
}

function DeviceRequest({ userCode }: { userCode: string }) {
  const { t } = useTranslation()
  const { auth } = Route.useRouteContext()
  const username = auth.user?.name
  const nickname = auth.user?.nickname?.trim()
  const valid = /^[A-HJ-NP-Z2-9]{8}$/.test(userCode)
  const decision = useMutation({
    mutationFn: (approve: boolean) => apiV1Post('auth/device/decision', { userCode, approve }),
    retry: false,
    networkMode: 'always',
  })
  const showCode = valid && !!username
  const Status = showCode ? MonitorSmartphone : XCircle
  const title = !decision.isSuccess
    ? 'device.title'
    : decision.variables
      ? 'device.done'
      : 'device.denied'
  const actions = showCode && (
    <>
      <p className="text-muted-foreground mt-5 text-sm leading-6 whitespace-pre-line max-[360px]:text-balance">
        {t('device.warning')}
      </p>
      {decision.isError && (
        <p className="text-destructive mt-3 text-sm" role="alert">
          {t('device.error')}
        </p>
      )}
      <div className="mt-7 grid grid-cols-2 gap-3">
        <Button
          variant="outline"
          disabled={decision.isPending}
          onClick={() => decision.mutate(false)}
        >
          {t('device.reject')}
        </Button>
        <Button disabled={decision.isPending} onClick={() => decision.mutate(true)}>
          {t('device.approve')}
        </Button>
      </div>
    </>
  )
  return (
    <main className="bg-muted/40 flex min-h-svh items-center justify-center p-4">
      <div className="w-full max-w-md">
        <section className="bg-card rounded-xl border p-6 shadow-sm sm:p-8">
          <header className="flex items-center gap-4">
            <div className="bg-primary/10 text-primary grid size-12 shrink-0 place-items-center rounded-xl dark:text-sky-400">
              <Status aria-hidden className="size-6" />
            </div>
            <h1
              aria-live="polite"
              className="grid text-xl leading-7 font-semibold max-[360px]:text-lg"
            >
              {/* Reserve the tallest translated title so the two panels stay aligned. */}
              {(['device.title', 'device.done', 'device.denied'] as const).map((key) => (
                <span
                  key={key}
                  className="col-start-1 row-start-1"
                  style={{ visibility: title === key ? 'visible' : 'hidden' }}
                >
                  {t(key)}
                </span>
              ))}
            </h1>
          </header>
          {username && (
            <div className="mt-6 flex items-center gap-3 rounded-lg border px-4 py-3.5">
              <UserAvatar user={auth.user ?? undefined} size={40} className="size-10 shrink-0" />
              <div className="min-w-0 space-y-0.5 wrap-anywhere">
                <h2 className="text-lg leading-6 font-semibold">
                  <bdi>{nickname && nickname !== username ? nickname : `@${username}`}</bdi>
                </h2>
                {nickname && nickname !== username && (
                  <p className="text-muted-foreground text-sm" dir="ltr">
                    @{username}
                  </p>
                )}
              </div>
            </div>
          )}
          {!showCode ? (
            <p role="alert" className="mt-6 text-sm leading-6">
              {t('device.invalidLink')}
            </p>
          ) : (
            <>
              <div
                aria-hidden="true"
                className="bg-card relative mx-auto -my-2 grid size-8 place-items-center rounded-full border"
              >
                {!decision.isSuccess ? (
                  <KeyRound className="text-primary size-4 dark:text-sky-400" />
                ) : decision.variables ? (
                  <Check
                    className="size-6 rounded-full bg-emerald-600 p-1 text-white dark:bg-emerald-500"
                    strokeWidth={3}
                  />
                ) : (
                  <Minus
                    className="size-6 rounded-full bg-slate-500 p-1 text-white"
                    strokeWidth={3}
                  />
                )}
              </div>
              <dl className="bg-muted/60 space-y-2 rounded-lg border py-5 text-center">
                <dt className="text-muted-foreground text-sm">{t('device.code')}</dt>
                <dd className="font-mono text-2xl font-semibold tracking-[0.1em] select-all sm:text-3xl">
                  {userCode.slice(0, 4)}-{userCode.slice(4)}
                </dd>
              </dl>
            </>
          )}
          {!decision.isSuccess && actions}
        </section>
        {/* Keep the original centering height while the card closes below the code. */}
        {decision.isSuccess && (
          <div
            aria-hidden="true"
            className="invisible flow-root border-x border-transparent px-6 sm:px-8"
          >
            {actions}
          </div>
        )}
      </div>
    </main>
  )
}
