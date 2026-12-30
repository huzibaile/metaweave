import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from './api'
import { ApiError, FORBIDDEN_MESSAGE, friendlyError, isForbidden, setApiAuth } from './client'

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

describe('API 错误规范化（T-001：403 forbidden 统一识别）', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    setApiAuth({ getToken: () => '', onUnauthorized: () => {} })
  })

  it('FORBIDDEN_MESSAGE 为 R2 裁决的精确文案，不含句末句号', () => {
    expect(FORBIDDEN_MESSAGE).toBe('当前账号无权执行此操作，请联系管理员授权')
    expect(FORBIDDEN_MESSAGE.endsWith('。')).toBe(false)
    expect(FORBIDDEN_MESSAGE.endsWith('！')).toBe(false)
    expect(FORBIDDEN_MESSAGE.endsWith('.')).toBe(false)
  })

  it('friendlyError 对 HTTP 403 返回精确裁决文案', () => {
    expect(friendlyError(new ApiError(403, 'forbidden', 'access denied by policy'))).toBe(
      '当前账号无权执行此操作，请联系管理员授权',
    )
    expect(friendlyError(new ApiError(403, 'forbidden', 'access denied by policy'))).toBe(
      FORBIDDEN_MESSAGE,
    )
  })

  it('isForbidden 仅识别 HTTP 403，不误判 401/500/网络错误', () => {
    expect(isForbidden(new ApiError(403, 'forbidden', 'x'))).toBe(true)
    expect(isForbidden(new ApiError(401, 'unauthorized', 'x'))).toBe(false)
    expect(isForbidden(new ApiError(404, 'not_found', 'x'))).toBe(false)
    expect(isForbidden(new ApiError(500, 'internal_error', 'x'))).toBe(false)
    expect(isForbidden(new ApiError(0, 'network_error', 'x'))).toBe(false)
    expect(isForbidden(new Error('x'))).toBe(false)
    expect(isForbidden('forbidden')).toBe(false)
  })

  it('apiRequest 把后端 403 {code:forbidden} 解析为 ApiError，友好文案即精确裁决文案', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      jsonResponse({ code: 'forbidden', message: 'access denied by policy' }, 403),
    )

    const caught = await api.listSchemas().then(
      () => null,
      (error: unknown) => error,
    )

    expect(caught).toBeInstanceOf(ApiError)
    const apiError = caught as ApiError
    expect(apiError.status).toBe(403)
    expect(apiError.code).toBe('forbidden')
    expect(isForbidden(apiError)).toBe(true)
    expect(friendlyError(apiError)).toBe('当前账号无权执行此操作，请联系管理员授权')
  })

  it('500 与网络异常落入通用报错文案，与 403 文案明显区分', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      jsonResponse({ code: 'internal_error', message: '服务暂时异常' }, 500),
    )
    const serverError = await api.listSchemas().then(
      () => null,
      (error: unknown) => error,
    )
    expect(isForbidden(serverError)).toBe(false)
    expect(friendlyError(serverError)).toBe('服务暂时异常')
    expect(friendlyError(serverError)).not.toBe(FORBIDDEN_MESSAGE)

    vi.spyOn(globalThis, 'fetch').mockRejectedValue(new TypeError('failed to fetch'))
    const networkError = await api.listSchemas().then(
      () => null,
      (error: unknown) => error,
    )
    expect(isForbidden(networkError)).toBe(false)
    expect(friendlyError(networkError)).toBe('无法连接服务，请稍后重试。')
    expect(friendlyError(networkError)).not.toBe(FORBIDDEN_MESSAGE)
  })
})
