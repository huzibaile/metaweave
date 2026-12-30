// 唯一的 HTTP 访问层：统一注入 Bearer Token、解析后端错误、处理 401。
// 令牌仅存在于内存（Pinia auth store），不写 localStorage/sessionStorage。

import type { LoginResponse } from './types'

const API_BASE = '/api/v1'

export class ApiError extends Error {
  status: number
  code: string

  constructor(status: number, code: string, message: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
  }
}

interface AuthProvider {
  getToken: () => string
  onUnauthorized: () => void
}

let authProvider: AuthProvider = {
  getToken: () => '',
  onUnauthorized: () => {},
}

export function setApiAuth(provider: AuthProvider): void {
  authProvider = provider
}

export type QueryValue = string | number | boolean | undefined | null

export function queryString(params?: Record<string, QueryValue>): string {
  if (!params) return ''
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || value === '') continue
    search.set(key, String(value))
  }
  const text = search.toString()
  return text ? `?${text}` : ''
}

interface RequestOptions {
  method?: string
  query?: Record<string, QueryValue>
  body?: unknown
  formData?: FormData
  idempotencyKey?: string
  /** 运维只读接口（AI 任务/评测）使用的令牌；与登录 Bearer 令牌分开、不持久化。 */
  opsToken?: string
}

export async function apiRequest<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const { method = 'GET', query, body, formData, idempotencyKey, opsToken } = options
  const headers: Record<string, string> = { Accept: 'application/json' }
  const token = authProvider.getToken()
  if (token) headers.Authorization = `Bearer ${token}`
  if (idempotencyKey) headers['Idempotency-Key'] = idempotencyKey
  if (opsToken) headers['X-Operations-Token'] = opsToken
  let payload: BodyInit | undefined
  if (formData) {
    payload = formData
  } else if (body !== undefined) {
    headers['Content-Type'] = 'application/json'
    payload = JSON.stringify(body)
  }

  let response: Response
  try {
    response = await fetch(`${API_BASE}${path}${queryString(query)}`, {
      method,
      headers,
      body: payload,
    })
  } catch {
    throw new ApiError(0, 'network_error', '无法连接服务，请稍后重试。')
  }

  if (response.status === 401) {
    authProvider.onUnauthorized()
    throw new ApiError(401, 'unauthorized', '登录已失效，请重新登录。')
  }
  if (!response.ok) {
    let code = 'error'
    let message = ''
    try {
      const parsed = (await response.json()) as { code?: string; message?: string }
      code = parsed.code ?? code
      message = parsed.message ?? ''
    } catch {
      // 非 JSON 错误体：使用状态码兜底
    }
    throw new ApiError(response.status, code, message || `请求失败（HTTP ${response.status}）`)
  }
  if (response.status === 204) return undefined as T
  const text = await response.text()
  if (!text) return undefined as T
  return JSON.parse(text) as T
}

/**
 * 越权统一提示文案（T-001，R2 裁决）：HTTP 403 且 code=forbidden 时前端固定展示该字符串，
 * 不含句末句号，一个字不能多也不能少。
 */
export const FORBIDDEN_MESSAGE = '当前账号无权执行此操作，请联系管理员授权'

/** 稳定、可展示给用户的错误文案；403 不透露资源是否存在。 */
export function friendlyError(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.status === 401) return '登录已失效，请重新登录。'
    if (error.status === 403) return FORBIDDEN_MESSAGE
    if (error.status === 404) return '资源不存在，或当前账号无权访问。'
    if (error.status === 409) return '数据已被其他操作更新，请刷新后重试。'
    if (error.status === 413) return '文件超过大小上限。'
    if (error.status === 415) return '不支持的文件类型。'
    if (error.status === 0) return '无法连接服务，请稍后重试。'
    return error.message || '操作失败，请稍后重试。'
  }
  if (error instanceof Error && error.message) return error.message
  return '操作失败，请稍后重试。'
}

export function isForbidden(error: unknown): boolean {
  return error instanceof ApiError && error.status === 403
}

export function isUnauthorized(error: unknown): boolean {
  return error instanceof ApiError && error.status === 401
}

/** 登录页使用：用户名/口令登录（DEF-053），成功后返回绑定会话的令牌。 */
export async function passwordLogin(username: string, password: string): Promise<LoginResponse> {
  let response: Response
  try {
    response = await fetch(`${API_BASE}/auth/login`, {
      method: 'POST',
      headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
      body: JSON.stringify({ username, password }),
    })
  } catch {
    throw new ApiError(0, 'network_error', '无法连接服务，请稍后重试。')
  }
  if (!response.ok) {
    let code = 'error'
    let message = ''
    try {
      const parsed = (await response.json()) as { code?: string; message?: string }
      code = parsed.code ?? code
      message = parsed.message ?? ''
    } catch {
      // 非 JSON 错误体：使用状态码兜底
    }
    throw new ApiError(response.status, code, message || `登录失败（HTTP ${response.status}）`)
  }
  return (await response.json()) as LoginResponse
}

/** 退出登录：吊销当前服务端会话（jti）。失败不阻塞本地退出。 */
export async function logoutSession(): Promise<void> {
  try {
    await fetch(`${API_BASE}/auth/logout`, {
      method: 'POST',
      headers: { Accept: 'application/json', Authorization: `Bearer ${authProvider.getToken()}` },
    })
  } catch {
    // 本地会话仍然清空；服务端会话由 TTL 兜底过期
  }
}

/** 登录页使用：直接验证一枚候选令牌，不改动当前会话，也不触发 401 跳转。 */
export async function verifyToken(token: string): Promise<{ principalId: string; kind: string }> {
  let response: Response
  try {
    response = await fetch(`${API_BASE}/me`, {
      headers: { Accept: 'application/json', Authorization: `Bearer ${token}` },
    })
  } catch {
    throw new ApiError(0, 'network_error', '无法连接服务，请稍后重试。')
  }
  if (response.status === 401) {
    throw new ApiError(401, 'unauthorized', '令牌无效或已过期，请重新获取。')
  }
  if (!response.ok) {
    let message = ''
    try {
      const parsed = (await response.json()) as { message?: string }
      message = parsed.message ?? ''
    } catch {
      // ignore
    }
    throw new ApiError(response.status, 'error', message || `验证令牌失败（HTTP ${response.status}）`)
  }
  return (await response.json()) as { principalId: string; kind: string }
}

/** 通过带认证的 fetch 获取 Blob（不触发下载）。用于“复制为新文档”等需要内容字节的场景。 */
export async function fetchAuthorizedBlob(apiPath: string): Promise<Blob> {
  let response: Response
  try {
    response = await fetch(`${API_BASE}${apiPath}`, {
      headers: { Authorization: `Bearer ${authProvider.getToken()}` },
    })
  } catch {
    throw new ApiError(0, 'network_error', '无法连接服务，请稍后重试。')
  }
  if (response.status === 401) {
    authProvider.onUnauthorized()
    throw new ApiError(401, 'unauthorized', '登录已失效，请重新登录。')
  }
  if (!response.ok) {
    throw new ApiError(response.status, 'error', `读取文件失败（HTTP ${response.status}）`)
  }
  return await response.blob()
}

function filenameFromDisposition(header: string | null): string | null {
  if (!header) return null
  const star = /filename\*=UTF-8''([^;]+)/i.exec(header)
  if (star) {
    try {
      return decodeURIComponent(star[1])
    } catch {
      return star[1]
    }
  }
  const plain = /filename="?([^";]+)"?/i.exec(header)
  return plain ? plain[1] : null
}

/** 通过带认证的 fetch 获取 Blob 并触发浏览器下载；不暴露存储路径。 */
export async function downloadFile(apiPath: string, fallbackName: string): Promise<void> {
  let response: Response
  try {
    response = await fetch(`${API_BASE}${apiPath}`, {
      headers: { Authorization: `Bearer ${authProvider.getToken()}` },
    })
  } catch {
    throw new ApiError(0, 'network_error', '无法连接服务，请稍后重试。')
  }
  if (response.status === 401) {
    authProvider.onUnauthorized()
    throw new ApiError(401, 'unauthorized', '登录已失效，请重新登录。')
  }
  if (!response.ok) {
    throw new ApiError(response.status, 'error', `下载失败（HTTP ${response.status}）`)
  }
  const blob = await response.blob()
  const name = filenameFromDisposition(response.headers.get('Content-Disposition')) ?? fallbackName
  const url = URL.createObjectURL(blob)
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = name
  document.body.appendChild(anchor)
  anchor.click()
  anchor.remove()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
