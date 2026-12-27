/**
 * Copyright 2025 RAIDS Lab
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
import { createFileRoute, redirect } from '@tanstack/react-router'
import { HelpCircle, ShieldCheck } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from '@/components/ui/tooltip'

import DocsButton from '@/components/button/docs-button'
import CraterIcon from '@/components/icon/crater-icon'
import CraterText from '@/components/icon/crater-text'
import NotFound from '@/components/placeholder/not-found'

import { AuthMode } from '@/services/api/auth'
import { authText } from '@/services/auth-text'
import { queryAuthMode } from '@/services/query/auth'

import { useTheme } from '@/utils/theme'

import { LoginForm } from './-components/login-form'
import { SignupForm } from './-components/signup-form'

export const Route = createFileRoute('/auth/')({
  validateSearch: (
    search
  ): { redirect?: string; token?: string; state?: string; ticket?: string } => ({
    redirect: (search.redirect as string) || undefined,
    ticket: typeof search.ticket === 'string' ? search.ticket : undefined,
    state: typeof search.state === 'string' ? search.state : undefined,
    token: (search.token as string) || undefined,
  }),
  beforeLoad: ({ context, search }) => {
    // Redirect if already authenticated
    if (context.auth.isAuthenticated && !!search.redirect) {
      throw redirect({ to: search.redirect })
    }
  },
  loader: async ({ context: { queryClient } }) => {
    return queryClient
      .ensureQueryData(queryAuthMode)
      .then((res) => {
        // ensureQueryData returns the raw result from queryFn (IResponse<IAuthModeResponse>)
        // We need to manually access .data here
        return {
          modeUnavailable: false,
          sso: res.data?.sso,
          enableLdap: res.data?.enableLdap ?? false,
          ldapAlias: res.data?.ldapAlias,
          ldapHelp: res.data?.ldapHelp,
          enableNormalLogin: res.data?.enableNormalLogin ?? false,
          enableNormalRegister: res.data?.enableNormalRegister ?? false,
        }
      })
      .catch(() => {
        return {
          modeUnavailable: true,
          sso: undefined,
          enableLdap: false,
          ldapAlias: undefined,
          ldapHelp: undefined,
          enableNormalLogin: false,
          enableNormalRegister: false,
        }
      })
  },
  component: LoginPage,
  notFoundComponent: () => <NotFound />,
})

function LoginPage() {
  const { t } = useTranslation()
  const [sessionHint] = useState(() => sessionStorage.getItem('auth-session-hint'))
  useEffect(() => {
    sessionStorage.removeItem('auth-session-hint')
  }, [])
  const currentYear = new Date().getFullYear()
  const searchParams = Route.useSearch()
  const { auth } = Route.useRouteContext()
  const [showSignup, setShowSignup] = useState(false)
  const [showRegisterDialog, setShowRegisterDialog] = useState(false)
  const [registerDialogType, setRegisterDialogType] = useState<'ldap' | 'normal_disabled'>('ldap')
  const { theme, setTheme } = useTheme()
  const {
    modeUnavailable,
    sso,
    enableLdap,
    ldapAlias,
    ldapHelp,
    enableNormalLogin,
    enableNormalRegister,
  } = Route.useLoaderData()

  // Ensure selectedMode is one of enabled modes, preferring LDAP as default if enabled
  const [selectedMode, setSelectedMode] = useState<AuthMode>(() => {
    if (enableLdap) return AuthMode.LDAP
    return AuthMode.NORMAL
  })

  // Calculate if we should show mode switcher
  const ssoOnly = !!sso && !enableLdap && !enableNormalLogin
  const showSwitcher = enableLdap && enableNormalLogin

  // Handle mode switching
  const handleModeChange = (newMode: string) => {
    const mode = newMode as AuthMode
    setSelectedMode(mode)
    setShowSignup(false)
  }

  // Handle registration button click
  const handleRegisterClick = () => {
    if (selectedMode === AuthMode.LDAP) {
      setRegisterDialogType('ldap')
      setShowRegisterDialog(true)
    } else {
      if (enableNormalRegister) {
        setShowSignup(true)
      } else {
        setRegisterDialogType('normal_disabled')
        setShowRegisterDialog(true)
      }
    }
  }

  // Handle forgot password button click
  const handleForgotPasswordClick = () => {
    toast.info(authText('resetPassword'))
  }

  // 返回登录表单
  const handleBackToLogin = () => {
    setShowSignup(false)
  }

  return (
    <div className="h-screen w-full lg:grid lg:grid-cols-2">
      {/* 左侧部分 */}
      <div className="bg-primary hidden lg:block dark:bg-slate-800/70">
        <div className="relative h-full w-full">
          {/* 顶部Logo */}
          <div
            className="absolute top-10 left-10 z-20 flex items-center text-lg font-medium"
            title="Switch signup and login"
          >
            <button
              className="flex h-14 w-full flex-row items-center justify-center text-white"
              onClick={() => setTheme(theme === 'dark' ? 'light' : 'dark')}
            >
              <CraterIcon className="mr-1.5 h-8 w-8" />
              <CraterText className="h-4" />
            </button>
          </div>
          {/* 底部版权信息 */}
          <div className="absolute bottom-10 left-10 z-20">
            <blockquote className="space-y-2">
              <footer className="text-sm text-white/80">
                {t('about.copyright', { year: currentYear })}
              </footer>
            </blockquote>
          </div>
          {/* 中间文字内容 */}
          <div className="relative flex h-full items-center justify-center">
            <div className="z-10 px-6 py-8 text-left text-white lg:px-16 lg:py-12">
              <h1 className="mb-4 text-5xl leading-tight font-semibold">
                <span className="dark:text-primary">欢迎体验</span>
                <br />
                异构云资源混合调度
                <br />
                与智能运维平台
              </h1>
              <DocsButton
                variant="ghost"
                className="dark:bg-primary dark:text-primary-foreground dark:hover:bg-primary/85 dark:hover:text-primary-foreground bg-white text-black hover:bg-slate-200 hover:text-black"
                title={t('docsButton.platformDocs', { defaultValue: '平台文档' })}
                url=""
              />
            </div>
          </div>
        </div>
      </div>
      {/* 右侧表单部分 */}
      <div className="flex items-center justify-center py-12">
        {modeUnavailable || (!enableLdap && !enableNormalLogin && !sso && !showSignup) ? (
          <div className="space-y-3 text-center" role="alert">
            <p>
              {modeUnavailable ? authText('loginServiceUnavailable') : authText('loginDisabled')}
            </p>
            <button className="underline" onClick={() => window.location.reload()}>
              重新加载
            </button>
          </div>
        ) : showSignup && selectedMode === AuthMode.NORMAL ? (
          <div className="mx-auto w-full max-w-[350px] space-y-6 px-4 sm:px-0">
            <div className="space-y-2 text-center">
              <h1 className="text-3xl font-bold">用户注册</h1>
              <p className="text-muted-foreground text-sm">注册您在 Crater 平台的账号</p>
            </div>
            <SignupForm onSuccess={handleBackToLogin} />
            <div className="text-muted-foreground text-center text-sm">
              已有账号？
              <button onClick={handleBackToLogin} className="underline">
                立即登录
              </button>
            </div>
          </div>
        ) : (
          <div className="mx-auto w-full max-w-[350px] space-y-6 px-4 sm:px-0">
            <div className="space-y-2 text-center">
              <h1 className="text-3xl font-bold">用户登录</h1>
              {ssoOnly ? (
                <div aria-hidden="true" className="flex items-center justify-center py-8">
                  <div className="bg-background text-primary border-border grid size-14 place-items-center rounded-2xl border shadow-sm dark:text-white">
                    <CraterIcon className="size-9" />
                  </div>
                  <div className="border-primary/45 w-7 border-t border-dashed" />
                  <span className="bg-primary ring-primary/15 size-1.5 rounded-full ring-4" />
                  <div className="border-primary/45 w-7 border-t border-dashed" />
                  <div className="bg-primary/10 border-primary/20 text-primary grid size-14 place-items-center rounded-2xl border dark:text-sky-400">
                    <ShieldCheck className="size-8" strokeWidth={1.7} />
                  </div>
                </div>
              ) : (
                <p className="text-muted-foreground flex items-center justify-center gap-1.5 text-sm">
                  {selectedMode === AuthMode.LDAP ? (
                    <>
                      已接入 {ldapAlias || '统一身份'} 统一身份认证
                      <TooltipProvider>
                        <Tooltip>
                          <TooltipTrigger asChild>
                            <HelpCircle className="text-muted-foreground/60 h-3.5 w-3.5 cursor-help" />
                          </TooltipTrigger>
                          <TooltipContent side="top" align="center" className="max-w-64">
                            <p>{ldapHelp || '请使用统一身份账号登录'}</p>
                          </TooltipContent>
                        </Tooltip>
                      </TooltipProvider>
                    </>
                  ) : (
                    '请输入您的账号和密码'
                  )}
                </p>
              )}
            </div>

            {showSwitcher && (
              <Tabs value={selectedMode} onValueChange={handleModeChange} className="w-full">
                <TabsList className="grid w-full grid-cols-2">
                  <TabsTrigger value={AuthMode.LDAP} className="flex items-center gap-1.5">
                    {ldapAlias || '统一身份'} 登录
                    <Tooltip>
                      <TooltipTrigger asChild>
                        <span className="inline-flex shrink-0 cursor-help">
                          <HelpCircle className="text-muted-foreground/60 h-3.5 w-3.5" />
                        </span>
                      </TooltipTrigger>
                      <TooltipContent side="top" align="center" className="max-w-64">
                        <p>{ldapHelp || '请使用统一身份账号登录'}</p>
                      </TooltipContent>
                    </Tooltip>
                  </TabsTrigger>
                  <TabsTrigger value={AuthMode.NORMAL}>普通登录</TabsTrigger>
                </TabsList>
              </Tabs>
            )}

            {sessionHint && (
              <p role="alert" className="text-destructive text-sm">
                {sessionHint}
              </p>
            )}
            <LoginForm
              key={selectedMode}
              sso={sso}
              ssoOnly={ssoOnly}
              searchParams={searchParams}
              login={auth.login}
              authMode={selectedMode}
              ldapAlias={ldapAlias}
              onForgotPasswordClick={handleForgotPasswordClick}
            />
            {(enableLdap || enableNormalLogin) && (
              <div className="text-muted-foreground text-center text-sm">
                还没有账号？
                <button onClick={handleRegisterClick} className="underline">
                  立即注册
                </button>
              </div>
            )}
          </div>
        )}
      </div>

      {/* Registration guide dialog */}
      <AlertDialog open={showRegisterDialog} onOpenChange={setShowRegisterDialog}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {registerDialogType === 'ldap'
                ? `${ldapAlias || '统一身份'} 账号登录说明`
                : '注册功能已禁用'}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {registerDialogType === 'ldap'
                ? `平台已接入 ${ldapAlias || '统一身份'} 统一身份认证。如果您拥有 ${ldapAlias || '统一身份'} 账号，可以直接在登录页面使用该账号及密码登录，系统将自动为您创建平台账户，无需进行额外的注册操作。`
                : '当前平台已禁用普通用户自主注册功能。请联系系统管理员协助为您创建账号，或者申请打开注册功能。'}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogAction onClick={() => setShowRegisterDialog(false)}>
              知道了
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
