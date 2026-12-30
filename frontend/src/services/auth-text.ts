import i18next from 'i18next'

const fallback = {
  timeout: '请求超时，请稍后重试',
  passwordUnavailable: '请切换登录方式或联系管理员',
  methodDisabled: '请切换登录方式',
  ssoRegistrationDisabled: '未找到关联账号，当前平台未开放自动注册',
  ssoRegistrationDenied: '当前账号暂无平台访问权限',
  registrationDisabled: '暂未开放注册，请联系管理员',
  noProject: '暂无可用项目，请联系管理员',
  initializationFailed: '账号初始化失败，请联系管理员',
  identityConflict: '登录身份冲突，请联系管理员核对用户名和学工号',
  identityInvalid: '账号信息异常，请联系管理员',
  platformUsernameInvalid:
    '平台用户名不合规，请联系管理员。用户名须为 2–20 位，以小写字母开头，只能包含小写字母、数字和短横线，不能以短横线结尾。',
  sessionInvalid: '登录已失效，请重新登录',
  credentialsInvalid: '账号或密码错误',
  accountMissing: '未找到该账号，请检查输入',
  registrationRequired: '请先注册或使用统一身份登录',
  locked: '账号已锁定，请联系管理员',
  pending: '账号未激活，请联系管理员',
  pendingApproval: '账号已创建，等待管理员审核',
  disabled: '账号已停用，请联系管理员',
  banned: '账号已封禁，请联系管理员',
  alreadyRegistered: '该账号已注册，请直接登录',
  usePassword: '请使用账号和密码登录',
  invalidInput: '输入有误，请检查后重试',
  verificationFailed: '账号验证失败，请重试',
  operationUnavailable: '此操作不可用，请联系管理员',
  accountExists: '账号已存在，请直接登录',
  rateLimited: '操作过于频繁，请稍后重试',
  serviceUnavailable: '服务暂不可用，请稍后重试',
  network: '网络异常，请检查网络连接',
  failed: '操作失败，请稍后重试',
  resetPassword: '请联系管理员重置密码',
  loginServiceUnavailable: '登录服务暂不可用，请稍后重试',
  loginDisabled: '暂未开放登录，请联系管理员',
  usernameRequired: '用户名不能为空',
  usernameTooLong: '用户名最多 20 个字符',
  storageUnavailable: '请允许浏览器保存本站数据后重试。如无法退出登录，请在浏览器中清除本站数据。',
  usernameFormat: '只能包含小写字母和数字，中划线可作为连接符',
  passwordTooLong: '密码过长，请缩短后重试',
} as const

export function authText(key: keyof typeof fallback): string {
  return i18next.t(`authFeedback.${key}`, { defaultValue: fallback[key] }) || fallback[key]
}
